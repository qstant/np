package cli

// handoff.go —— 终端接管执行/打印（源码 shell 集成思路）。
//
// TUI 只负责"搜索+选择"，选中命令（含填参）后退出 TUI，把命令交回终端：
//   - p / pick（只读）：把最终命令打印到终端 stdout（供人看 / 供 shell eval 执行）；
//   - n（执行）：在真实终端原生执行，stdin/stdout/stderr 直接继承终端，
//     命令全过程输出显示在终端；同时用 script(1) 开一层 pty 把全量输出
//     捕获到文件，执行完读回清洗后写入执行日志（Output/Cost/退出码齐全）。
//
// 两种操作体系（斜杠命令 + 快捷键）都汇入同一条 handoff，执行/日志行为完全一致。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"np/internal/execx"
	"np/internal/logging"
)

// Handoff TUI 退出时交给终端的一条命令。
type Handoff struct {
	Label   string
	Cat     string
	Command string // 已填好参数的最终命令
}

// RunHandoff 在 TUI 退出后执行交接：只读模式打印，执行模式在终端原生执行并全量记日志。
func RunHandoff(root string, mode Mode, h *Handoff) {
	if h == nil || strings.TrimSpace(h.Command) == "" {
		return
	}
	cmd := strings.TrimSpace(h.Command)
	logger := logging.New(root + "/logs")
	if mode == ModePrint {
		// 只输出命令本身：既能直接看到，也能被 shell 函数 `$(np pick)` 捕获后 eval。
		// 打印模式只读，不执行、不记执行日志。
		fmt.Println(cmd)
		return
	}

	// 执行模式：script(1) 让输出既留在真实终端，又全量落盘到 capture 文件。
	// capFile 放库根、非 .txt/.md 扩展名，不会被索引当命令；执行后立即删除。
	capFile := filepath.Join(root, fmt.Sprintf(".np_capture_%d", os.Getpid()))
	c := execx.HandoffCmd(cmd, root, capFile)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	start := time.Now()
	_ = c.Run()
	cost := time.Since(start)
	output := execx.ReadCapture(capFile)
	_ = os.Remove(capFile)
	code := 0
	if c.ProcessState != nil {
		code = c.ProcessState.ExitCode()
	}
	// 全量捕获终端输出写日志：标签、填参后的真实命令、退出码、耗时、完整输出。
	_ = logger.Log(logging.Entry{
		Label: h.Label, Command: cmd, ExitCode: code, Cost: cost, Output: output,
	})
}
