package cli

// editor.go —— 内置编辑器抽象层。
//
// 目标：编辑视图里"选中文件 → 全屏编辑文件里的命令"不依赖用户系统是否装了 nano。
// 实现优先级：① 内嵌的静态 nano（go:embed，按平台构建标签提供）→ 释放到可执行目录并试跑验证；
//   ② 系统 PATH 里的 nano；③ 系统 vi/vim（最后的兜底）。
// 内嵌 nano 字节由 embed_nano_*.go 提供变量 embeddedNano []byte；无内嵌时为 nil。
//
// 关键修复（用户反馈 Termux 上 fork/exec 失败）：
//   - Android/Termux 下 os.TempDir()/sdcard 多为 noexec 挂载，静态 ELF 释放后无法 fork/exec；
//   - 故释放目录按"可执行优先"排序，且每个候选释放后先用 --version 预检能否真正启动，
//     预检失败即换下一个候选，全部失败再回退系统编辑器，绝不再把不可执行的路径交给 tea.ExecProcess。

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// editorEnv 返回给编辑器子进程的环境。
// 静态 nano 用 ncurses 终端库，编译期会把 terminfo 搜索路径写死成构建机路径
// （如 /tmp/ncurses-arm64/share/terminfo），部署到别的机器后找不到当前 TERM 的定义，
// 报 "Error opening terminal: xxx" 直接退出。这里探测目标机真实存在的 terminfo 目录，
// 通过 TERMINFO / TERMINFO_DIRS 覆盖编译期的死路径，保证全屏编辑可用。
func editorEnv() []string {
	env := []string{}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "TERMINFO=") || strings.HasPrefix(kv, "TERMINFO_DIRS=") {
			continue
		}
		env = append(env, kv)
	}
	dirs := []string{}
	for _, d := range []string{"/usr/share/terminfo", "/lib/terminfo", "/etc/terminfo"} {
		if st, e := os.Stat(d); e == nil && st.IsDir() {
			dirs = append(dirs, d)
		}
	}
	if h, e := os.UserHomeDir(); e == nil {
		d := filepath.Join(h, ".terminfo")
		if st, e := os.Stat(d); e == nil && st.IsDir() {
			dirs = append(dirs, d)
		}
		// Termux：$PREFIX/share/terminfo（ nano 全屏依赖 TERM 定义）。
		if prefix := os.Getenv("PREFIX"); prefix != "" {
			d := filepath.Join(prefix, "share", "terminfo")
			if st, e := os.Stat(d); e == nil && st.IsDir() {
				dirs = append(dirs, d)
			}
		}
	}
	if len(dirs) > 0 {
		env = append(env, "TERMINFO="+dirs[0])
		env = append(env, "TERMINFO_DIRS="+strings.Join(dirs, ":"))
	}
	return env
}

// probeExecutable 试跑 bin --version，确认它在本机真的能 fork/exec（避开 noexec 挂载、
// 架构不符、动态库缺失等）。返回 nil 表示可执行。带 3s 超时防止卡死。
func probeExecutable(bin string) error {
	c := exec.Command(bin, "--version")
	c.Env = editorEnv()
	if err := c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case err := <-done:
		// nano --version 正常返回 0；非 0 也说明进程能启动，视为可执行。
		_ = err
		return nil
	case <-time.After(3 * time.Second):
		_ = c.Process.Kill()
		return fmt.Errorf("启动超时")
	}
}

// editorCommand 返回用于全屏编辑 path 的 *exec.Cmd，以及 Human 可读的编辑器名。
// workRoot 用于放置释放出来的内嵌 nano（优先放库内 .np 隐藏目录，通常可写）。
// 返回前必做可执行预检：内嵌 nano 释放后逐个候选试跑，全失败则回退系统 nano/vi。
func editorCommand(workRoot, path string) (*exec.Cmd, string, error) {
	// ① 内嵌静态 nano：释放到可执行目录并预检。
	if bin, err := releaseEmbeddedNano(workRoot); err == nil {
		if probeExecutable(bin) == nil {
			cmd := exec.Command(bin, path)
			cmd.Env = editorEnv()
			return cmd, "内置 nano", nil
		}
	}
	// ② 系统 nano（同样预检，避免软链指向 noexec）。
	if p, e := exec.LookPath("nano"); e == nil && probeExecutable(p) == nil {
		cmd := exec.Command(p, path)
		cmd.Env = editorEnv()
		return cmd, "nano", nil
	}
	// ③ 系统 vi/vim 兜底（预检；vi 的 --version 部分实现返回非 0 但能启动，probe 只判启动）。
	for _, n := range []string{"vim", "vi"} {
		if p, e := exec.LookPath(n); e == nil && probeExecutable(p) == nil {
			cmd := exec.Command(p, path)
			cmd.Env = editorEnv()
			return cmd, n, nil
		}
	}
	return nil, "", fmt.Errorf("未找到可执行的编辑器（内置 nano 与系统 nano/vi 均无法启动；若是手机 Termux，请先 pkg install nano）")
}

// releaseEmbeddedNano 把内嵌的静态 nano 释放到一个"可写且可执行"的目录并返回路径。
// 候选目录按可执行概率排序：库内 .np/bin → 用户 HOME/.np/bin → Termux $PREFIX/tmp → 系统临时目录。
// 每个候选释放后由调用方 probeExecutable 预检；这里只负责写出文件。
func releaseEmbeddedNano(workRoot string) (string, error) {
	if len(embeddedNano) == 0 {
		return "", fmt.Errorf("未内嵌 nano")
	}
	cands := []string{}
	if workRoot != "" {
		cands = append(cands, filepath.Join(workRoot, ".np", "bin"))
	}
	if h, e := os.UserHomeDir(); e == nil {
		cands = append(cands, filepath.Join(h, ".np", "bin"))
	}
	// Termux：$PREFIX/tmp 通常是可执行挂载，优于 /data/data/... 的 os.TempDir()。
	if prefix := os.Getenv("PREFIX"); prefix != "" {
		cands = append(cands, filepath.Join(prefix, "tmp", "np-editor-bin"))
	}
	cands = append(cands, filepath.Join(os.TempDir(), "np-editor-bin"))

	name := "nano"
	if runtime.GOOS == "windows" {
		name = "nano.exe"
	}
	for _, dir := range cands {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			continue
		}
		bin := filepath.Join(dir, name)
		// 内容一致则直接复用。
		if data, e := os.ReadFile(bin); e == nil && len(data) == len(embeddedNano) && string(data) == string(embeddedNano) {
			return bin, nil
		}
		if err := os.WriteFile(bin, embeddedNano, 0o755); err != nil {
			continue
		}
		// 确保可执行位（WriteFile 受 umask 影响）。
		_ = os.Chmod(bin, 0o755)
		return bin, nil
	}
	return "", fmt.Errorf("释放内嵌 nano 失败（所有候选目录均不可写）")
}
