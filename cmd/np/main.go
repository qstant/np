// Command np —— 分类命令管理器（纯 CLI 双模式、fzf 风格模糊检索）。
//
// 产品名：np。n = 执行模式，p = 只读打印模式。
//
// 启动方式（装好后终端直接敲，无需别名）：
//
//	n          执行模式：选中命令回车即在终端执行并记录日志，执行完退出面板
//	p          只读模式：选中命令回车只打印命令、不执行
//	np         捕获执行模式：在面板内执行，执行完回到面板，可连续执行不退出
//	ne         编辑维护视图：左侧可折叠目录树 + 内置 nano 全屏编辑命令文件
//	            （也可在 n/p/np 里输入 /edit 切换进来）
//	np capture 捕获执行模式（同 np，显式入口）；也承载管理子命令
//	np ne      编辑维护视图（同 ne，显式入口）
//	np install [--prefix DIR]   把 np/n/p 安装到全局 PATH
//	np uninstall [--prefix DIR] 卸载全局命令
//	np version 显示版本
//	p --help   打印完整说明书（唯一一份）
//
// 数据：NP_ROOT 指定库根，默认 ~/.np；日志在 <库根>/logs；索引在 <库根>/.np/np.db。
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"np/internal/cli"
)

// Version 产品版本。1.0.3 帮助栏恒定最多三列（树层 11 项精简 9 项，修四列截断）。
const Version = "1.0.3"

func main() {
	// 先按启动名判断模式：n → 执行，p → 只读打印（真命令，非别名）。
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(os.Args[0])), ".exe")
	if name == "n" || name == "p" || name == "ne" {
		if wantsHelp(os.Args[1:]) {
			helpCmd()
			return
		}
		mode := cli.ModeExec
		switch name {
		case "p":
			mode = cli.ModePrint
		case "ne":
			mode = cli.ModeEdit
		}
		// 命令行直接带搜索词：n pick / p 端口 —— 不再报"未知命令"。
		seed := strings.Join(os.Args[1:], " ")
		runRepl(mode, seed)
		return
	}

	// 以 np 启动时按子命令分发。无参数 = 捕获执行模式（面板内执行、可连续执行不退出）。
	if len(os.Args) < 2 {
		runRepl(cli.ModeCapture, "")
		return
	}
	switch os.Args[1] {
	case "capture":
		if wantsHelp(os.Args[2:]) {
			helpCmd()
			return
		}
		runRepl(cli.ModeCapture, strings.Join(os.Args[2:], " "))
	case "version", "-v", "--version":
		fmt.Printf("np %s (%s/%s)\n", Version, runtime.GOOS, runtime.GOARCH)
	case "n":
		if wantsHelp(os.Args[2:]) {
			helpCmd()
			return
		}
		runRepl(cli.ModeExec, strings.Join(os.Args[2:], " "))
	case "p":
		if wantsHelp(os.Args[2:]) {
			helpCmd()
			return
		}
		runRepl(cli.ModePrint, strings.Join(os.Args[2:], " "))
	case "ne", "edit":
		if wantsHelp(os.Args[2:]) {
			helpCmd()
			return
		}
		runRepl(cli.ModeEdit, "")
	case "pick":
		// 兼容原版 shell 集成（n/nf 函数调用 np pick）：走只读搜索框，选中只打印。
		if wantsHelp(os.Args[2:]) {
			helpCmd()
			return
		}
		runRepl(cli.ModePrint, strings.Join(os.Args[2:], " "))
	case "install":
		installCmd(os.Args[2:])
	case "uninstall":
		uninstallCmd(os.Args[2:])
	case "log":
		logCmd(os.Args[2:])
	case "check":
		checkCmd(os.Args[2:])
	case "init":
		initCmd(os.Args[2:])
	case "--help", "-h", "help":
		helpCmd()
	default:
		fmt.Fprintf(os.Stderr, "未知命令：%s\n用法：np [n|p|install|uninstall|init|check|log|version|--help]\n", os.Args[1])
		os.Exit(1)
	}
}

// runRepl 启动 TUI 搜索交互（顶部搜索框 + 下方一级分类竖排）。seed 为命令行直接带入的搜索词。
// TUI 只负责"选"，退出后把选中命令交回终端接管执行/打印（源码 shell 集成思路）。
func runRepl(mode cli.Mode, seed string) {
	h, e := cli.RunTUI(root(), mode, seed)
	if e != nil {
		fmt.Fprintln(os.Stderr, "启动失败:", e)
		os.Exit(1)
	}
	cli.RunHandoff(root(), mode, h)
}

// run 保留兼容：启动 TUI 交互（无预置搜索词）。
func run(mode cli.Mode) { runRepl(mode, "") }

// wantsHelp 判断参数里是否含 --help / -h。
func wantsHelp(args []string) bool {
	for _, a := range args {
		if a == "--help" || a == "-h" {
			return true
		}
	}
	return false
}

// root 返回库根目录（NP_ROOT 优先，默认 ~/.np）。数据与日志都固定在此。
func root() string {
	if v := os.Getenv("NP_ROOT"); v != "" {
		return v
	}
	if h, e := os.UserHomeDir(); e == nil && h != "" {
		return filepath.Join(h, ".np")
	}
	return filepath.Join(".", ".np")
}
