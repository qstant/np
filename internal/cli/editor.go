package cli

// editor.go —— 内置编辑器抽象层。
//
// 目标：编辑视图里"选中文件 → 全屏编辑文件里的命令"不依赖用户系统是否装了 nano。
// 实现优先级：① 内嵌的静态 nano（go:embed，按平台构建标签提供）→ 释放到临时目录执行；
//   ② 系统 PATH 里的 nano；③ 系统 vi/vim（最后的兜底）。
// 内嵌 nano 字节由 embed_nano_*.go 提供变量 embeddedNano []byte；无内嵌时为 nil。

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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
	}
	if len(dirs) > 0 {
		env = append(env, "TERMINFO="+dirs[0])
		env = append(env, "TERMINFO_DIRS="+strings.Join(dirs, ":"))
	}
	return env
}

// editorCommand 返回用于全屏编辑 path 的 *exec.Cmd，以及 Human 可读的编辑器名。
// workRoot 用于放置释放出来的内嵌 nano（优先放库内 .np 隐藏目录，通常可写）。
func editorCommand(workRoot, path string) (*exec.Cmd, string, error) {
	var cmd *exec.Cmd
	var name string
	// ① 内嵌静态 nano（随工具发布，不依赖系统）
	bin, err := releaseEmbeddedNano(workRoot)
	if err == nil {
		cmd, name = exec.Command(bin, path), "内置 nano"
	} else if p, e := exec.LookPath("nano"); e == nil {
		// ② 系统 nano
		cmd, name = exec.Command(p, path), "nano"
	} else {
		// ③ 系统 vi/vim 兜底
		for _, n := range []string{"vim", "vi"} {
			if p, e := exec.LookPath(n); e == nil {
				cmd, name = exec.Command(p, path), n
				break
			}
		}
		if cmd == nil {
			return nil, "", fmt.Errorf("未找到可用编辑器（内置 nano 未编译，系统也无 nano/vi）")
		}
	}
	cmd.Env = editorEnv()
	return cmd, name, nil
}

// releaseEmbeddedNano 把内嵌的静态 nano 释放到 <workRoot>/.np/bin/nano 并返回路径。
// 用内容比较避免每次重写；释放失败（只读目录等）时回退到系统临时目录。
func releaseEmbeddedNano(workRoot string) (string, error) {
	if len(embeddedNano) == 0 {
		return "", fmt.Errorf("未内嵌 nano")
	}
	cands := []string{}
	if workRoot != "" {
		cands = append(cands, filepath.Join(workRoot, ".np", "bin"))
	}
	cands = append(cands, filepath.Join(os.TempDir(), "np-editor-bin"))
	for _, dir := range cands {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			continue
		}
		name := "nano"
		if runtime.GOOS == "windows" {
			name = "nano.exe"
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
	return "", fmt.Errorf("释放内嵌 nano 失败")
}
