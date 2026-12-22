package cli

// clipboard.go —— 把命令体复制到系统剪贴板。
//
// 重要（真机 bug 修复）：alt-screen TUI 里直接把 OSC52 序列写 stdout，会被不支持
// OSC52 的终端（如手机端 sh.haven.app）当成普通文本打印出来，base64 串盖住底部
// 快捷键菜单（真机截图复现：`52;c;aXAqbmVpZ2gc2hvdw==` 顶掉菜单文字）。因此默认
// 不再向 stdout 注入 OSC52。改用两条安全通道：
//   ① atotto/clipboard 写本地系统剪贴板（本机图形/X11 环境直接可用）；
//   ② 写入库内 .np/clipboard.txt 作为可见兜底（SSH/手机端可直接打开取用）。
// 仅当显式设置 NP_OSC52=1 时才发送 OSC52（供确实支持该协议的终端按需开启）。

import (
	"os"
	"path/filepath"

	clip "github.com/atotto/clipboard"
	osc52 "github.com/aymanbagabas/go-osc52/v2"
)

// copyToClipboard 复制文本到剪贴板，并把内容存一份到 root/.np/clipboard.txt。
// 返回本地系统剪贴板是否写入成功。
func copyToClipboard(text, root string) bool {
	if text == "" {
		return false
	}
	// ① 本地系统剪贴板。
	localOK := clip.WriteAll(text) == nil
	// ② 可见兜底：库内剪贴板文件，SSH/手机端可打开取用。
	if root != "" {
		dir := filepath.Join(root, ".np")
		if os.MkdirAll(dir, 0o755) == nil {
			_ = os.WriteFile(filepath.Join(dir, "clipboard.txt"), []byte(text+"\n"), 0o644)
		}
	}
	// ③ OSC52：默认关闭（避免 alt-screen 乱码），仅显式开启时发送。
	if os.Getenv("NP_OSC52") == "1" {
		_, _ = osc52.New(text).Tmux().WriteTo(os.Stdout)
	}
	return localOK
}
