package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// installCmd 把二进制安装为全局命令：np / n / p / ne。
// n、p、ne 与 np 是同一个二进制的硬链接（不支持时回退为副本），靠启动名区分模式，
// 因此不是 shell 别名、无需写 ~/.bashrc，装好后终端直接敲 n / p / ne 即可。
func installCmd(args []string) {
	prefix := ""
	noData := false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--prefix", "-p":
			if i+1 < len(args) {
				prefix = args[i+1]
				i++
			}
		case "--no-data":
			noData = true
		}
	}
	if prefix == "" {
		prefix = defaultInstallDir()
	}

	exe, e := os.Executable()
	if e != nil || exe == "" {
		fmt.Fprintln(os.Stderr, "无法确定当前可执行文件路径")
		os.Exit(1)
	}
	if abs, e := filepath.Abs(exe); e == nil {
		exe = abs
	}

	fmt.Printf("安装 np 命令管理器\n")
	fmt.Printf("  源二进制：%s\n", exe)
	fmt.Printf("  目标目录：%s\n", prefix)

	if e := os.MkdirAll(prefix, 0o755); e != nil {
		fmt.Fprintf(os.Stderr, "创建目标目录失败（可能需要 sudo）：%v\n", e)
		os.Exit(1)
	}

	// 三个名字指向同一份二进制。
	names := []string{"np", "n", "p", "ne"}
	if runtime.GOOS == "windows" {
		names = []string{"np.exe", "n.exe", "p.exe", "ne.exe"}
	}
	installed := make([]string, 0, len(names))
	for _, name := range names {
		dst := filepath.Join(prefix, name)
		if sameFileOrRemove(exe, dst) {
			// exe 与 dst 已是同一文件（例如从安装目录原地重装），跳过。
			installed = append(installed, dst)
			continue
		}
		if e := os.Link(exe, dst); e == nil {
			installed = append(installed, dst)
			continue
		}
		// 硬链接失败（跨文件系统等）→ 副本回退。
		if e := copyFile(exe, dst); e != nil {
			fmt.Fprintf(os.Stderr, "安装 %s 失败（可能需要 sudo）：%v\n", name, e)
			os.Exit(1)
		}
		installed = append(installed, dst)
	}

	// 固定数据 / 日志目录。
	if !noData {
		root := root()
		for _, dir := range []string{root, filepath.Join(root, "logs")} {
			if e := os.MkdirAll(dir, 0o755); e != nil {
				fmt.Fprintf(os.Stderr, "创建数据目录失败：%s : %v\n", dir, e)
			}
		}
		fmt.Printf("  命令库：%s\n", root)
		fmt.Printf("  日志：  %s\n", filepath.Join(root, "logs"))
	}

	fmt.Println("安装完成：")
	for _, p := range installed {
		fmt.Printf("  ✓ %s\n", p)
	}
	fmt.Println("现在可在终端直接敲 n（执行）或 p（只读打印），无需任何别名或环境配置。")
	fmt.Println("查看完整说明书：p --help")
}

// defaultInstallDir 返回默认的全局安装目录。
func defaultInstallDir() string {
	if runtime.GOOS == "windows" {
		return "C:\\Program Files\\np"
	}
	for _, d := range []string{"/usr/local/bin", "/usr/bin"} {
		if fi, e := os.Stat(d); e == nil && fi.IsDir() {
			return d
		}
	}
	return "/usr/local/bin"
}

// sameFileOrRemove 若 src 与 dst 是同一文件返回 true；否则删除已存在的 dst 以便安装。
func sameFileOrRemove(src, dst string) bool {
	si, se := os.Stat(src)
	di, de := os.Stat(dst)
	if se == nil && de == nil && os.SameFile(si, di) {
		return true
	}
	if de == nil {
		_ = os.Remove(dst)
	}
	return false
}

// copyFile 复制文件（用于硬链接不可用时）。
func copyFile(src, dst string) error {
	data, e := os.ReadFile(src)
	if e != nil {
		return e
	}
	info, e := os.Stat(src)
	perm := os.FileMode(0o755)
	if e == nil {
		perm = info.Mode().Perm()
	}
	return os.WriteFile(dst, data, perm)
}

// uninstallCmd 卸载全局命令（仅移除 np/n/p 三个链接，不动数据）。
func uninstallCmd(args []string) {
	prefix := ""
	for i := 0; i < len(args); i++ {
		if (args[i] == "--prefix" || args[i] == "-p") && i+1 < len(args) {
			prefix = args[i+1]
			i++
		}
	}
	if prefix == "" {
		prefix = defaultInstallDir()
	}
	names := []string{"np", "n", "p", "ne"}
	if runtime.GOOS == "windows" {
		names = []string{"np.exe", "n.exe", "p.exe", "ne.exe"}
	}
	for _, name := range names {
		p := filepath.Join(prefix, name)
		if e := os.Remove(p); e == nil {
			fmt.Printf("已移除 %s\n", p)
		}
	}
	fmt.Println("卸载完成（命令库与日志保留）。")
}

// launchModeFromName 根据启动文件名返回模式："p" → 打印；其余 → 执行。
// 返回值仅用于提示，实际模式由调用方决定。
func launchModeFromName(argv0 string) string {
	base := strings.ToLower(filepath.Base(argv0))
	base = strings.TrimSuffix(base, ".exe")
	if base == "p" {
		return "print"
	}
	return "exec"
}
