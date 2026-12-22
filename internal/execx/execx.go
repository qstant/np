// Package execx 负责命令执行：面板内捕获式执行与系统接管式执行。
// 跨平台：Windows 使用 cmd /C，其他平台使用 sh -c。
package execx

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Shell 返回当前平台用于执行命令的 shell 与参数前缀。
func Shell() (string, []string) {
	if runtime.GOOS == "windows" {
		return "cmd", []string{"/C"}
	}
	return "sh", []string{"-c"}
}

// Runner 捕获式执行器：启动子进程并流式读取输出。
type Runner struct {
	cmd      *exec.Cmd
	mu       sync.Mutex
	buf      bytes.Buffer
	onOutput func(line string) // 每读到一行触发（UI 实时刷新）
	done     chan struct{}
	exitCode int
	finished bool
	startAt  time.Time
	canceled bool
}

// StartCapture 启动命令（捕获模式）。onOutput 可为空。
func StartCapture(command string, workDir string, onOutput func(string)) (*Runner, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil, errors.New("命令为空")
	}
	name, prefix := Shell()
	args := append(append([]string{}, prefix...), command)
	c := exec.Command(name, args...)
	if workDir != "" {
		c.Dir = workDir
	}
	c.Env = os.Environ()

	stdout, e := c.StdoutPipe()
	if e != nil {
		return nil, e
	}
	stderr, e := c.StderrPipe()
	if e != nil {
		return nil, e
	}
	if e := c.Start(); e != nil {
		return nil, e
	}
	r := &Runner{
		cmd:      c,
		onOutput: onOutput,
		done:     make(chan struct{}),
		startAt:  time.Now(),
	}
	// 合并 stdout/stderr，逐行回调
	go func() {
		reader := io.MultiReader(stdout, stderr)
		sc := bufio.NewScanner(reader)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			line := sc.Text()
			r.mu.Lock()
			r.buf.WriteString(line)
			r.buf.WriteString("\n")
			r.mu.Unlock()
			if r.onOutput != nil {
				r.onOutput(line)
			}
		}
	}()
	// 等待结束
	go func() {
		_ = c.Wait()
		r.mu.Lock()
		r.finished = true
		if r.cmd.ProcessState != nil {
			r.exitCode = r.cmd.ProcessState.ExitCode()
		}
		r.mu.Unlock()
		close(r.done)
	}()
	return r, nil
}

// Output 返回当前已捕获的全部输出。
func (r *Runner) Output() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.String()
}

// Done 返回结束信号通道。
func (r *Runner) Done() <-chan struct{} { return r.done }

// Finished 是否已结束。
func (r *Runner) Finished() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.finished
}

// ExitCode 退出码（未结束时返回 -1）。
func (r *Runner) ExitCode() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.finished {
		return -1
	}
	return r.exitCode
}

// Elapsed 已耗时。
func (r *Runner) Elapsed() time.Duration { return time.Since(r.startAt) }

// Stop 停止运行中的命令（Ctrl+C / Ctrl+X）。
func (r *Runner) Stop() error {
	r.mu.Lock()
	r.canceled = true
	r.mu.Unlock()
	if r.cmd.Process == nil {
		return nil
	}
	if runtime.GOOS == "windows" {
		return r.cmd.Process.Kill()
	}
	return r.cmd.Process.Signal(os.Interrupt)
}

// Canceled 是否被用户停止。
func (r *Runner) Canceled() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.canceled
}

// HandoffCmd 构造“接管执行”用的命令（让出终端，供 tea.ExecProcess 使用）。
//
// 刀④b 第二批 #11：captureFile 非空且平台支持时，用 script(1) 包一层 pty——
// 输出既留在真实终端（交互命令 top/vim 体验不变），又全量落盘到 captureFile，
// 供面板在命令结束后写执行日志（替代旧"(跳终端执行)"占位符）。
// script -e 透传子命令退出码；不支持的平台（Windows / 无 script）保持原行为。
func HandoffCmd(command string, workDir string, captureFile string) *exec.Cmd {
	if captureFile != "" && runtime.GOOS != "windows" {
		if _, e := exec.LookPath("script"); e == nil {
			args := []string{"-qec", command, captureFile}
			if _, e := os.Stat(captureFile); e == nil {
				// script 对已存在文件会追加；提前清掉保证本次捕获干净。
				_ = os.Remove(captureFile)
			}
			c := exec.Command("script", args...)
			if workDir != "" {
				c.Dir = workDir
			}
			c.Env = os.Environ()
			return c
		}
	}
	name, prefix := Shell()
	args := append(append([]string{}, prefix...), command)
	c := exec.Command(name, args...)
	if workDir != "" {
		c.Dir = workDir
	}
	c.Env = os.Environ()
	return c
}

// ansiRe ANSI 转义序列（含 pty 场景的 CSI/OSC 序列）。
var ansiRe = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]|\x1b\\][^\x07\x1b]*(?:\x07|\x1b\\\\)|\x1b[@-Z\\-_]")

// ReadCapture 读取 script(1) 捕获文件并清洗为纯文本日志内容：
// 去 \r / ANSI 转义 / script 自身的 "Script started/done" 头尾行。
func ReadCapture(file string) string {
	data, e := os.ReadFile(file)
	if e != nil {
		return ""
	}
	s := strings.ReplaceAll(string(data), "\r", "")
	s = ansiRe.ReplaceAllString(s, "")
	lines := strings.Split(s, "\n")
	// 先剪头尾空行，再剪 script 自身的 started/done 头尾行
	// （文件末尾的换行会让 split 产生空元素，顺序不能反）。
	trimBlank := func() {
		for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
			lines = lines[1:]
		}
		for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
			lines = lines[:len(lines)-1]
		}
	}
	trimBlank()
	if len(lines) > 0 && strings.HasPrefix(lines[0], "Script started") {
		lines = lines[1:]
	}
	trimBlank()
	if n := len(lines); n > 0 && strings.HasPrefix(lines[n-1], "Script done") {
		lines = lines[:n-1]
	}
	trimBlank()
	return strings.Join(lines, "\n")
}
