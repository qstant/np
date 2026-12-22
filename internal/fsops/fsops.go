// Package fsops 提供命令库的文件系统操作：新建分类/命令文件、重命名、删除。
// 所有名称必须经 SafeName 校验，禁止路径穿越等非法输入；删除操作由调用方做二次确认。
// 删除即真删除，不经回收站——回收站是系统设置，与本命令管理器产品无关。
package fsops

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrInvalidName 名称非法（含路径分隔符、穿越片段或控制字符）。
var ErrInvalidName = errors.New("名称非法：不能包含 / \\ : 或 .. 等路径符号，且不能为空")

// SafeName 校验并清洗名称：拒绝路径穿越与分隔符，返回可用名。
func SafeName(name string) (string, error) {
	n := strings.TrimSpace(name)
	if n == "" {
		return "", ErrInvalidName
	}
	// 拒绝路径分隔符与冒号（Windows 盘符）
	if strings.ContainsAny(n, "/\\:") {
		return "", ErrInvalidName
	}
	// 拒绝穿越片段
	if n == "." || n == ".." || strings.Contains(n, "..") {
		return "", ErrInvalidName
	}
	// 拒绝控制字符
	for _, r := range n {
		if r < 32 || r == 127 {
			return "", ErrInvalidName
		}
	}
	// Windows 保留名
	upper := strings.ToUpper(n)
	reserved := []string{"CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9"}
	for _, r := range reserved {
		if upper == r {
			return "", ErrInvalidName
		}
	}
	return n, nil
}

// Mkdir 在 parent 下新建分类目录，返回新目录路径。
func Mkdir(parent, name string) (string, error) {
	n, e := SafeName(name)
	if e != nil {
		return "", e
	}
	p := filepath.Join(parent, n)
	if _, e := os.Stat(p); e == nil {
		return "", fmt.Errorf("已存在同名目录：%s", n)
	}
	if e := os.MkdirAll(p, 0o755); e != nil {
		return "", e
	}
	return p, nil
}

// CreateCmdFile 在 dir 下新建命令文件（无扩展名自动补 .md；.txt/.md 均可读），预填标准模板。
// 模板首行 #标签|描述（给人看、不执行），下一行起写命令本体。
func CreateCmdFile(dir, name string) (string, error) {
	n, e := SafeName(name)
	if e != nil {
		return "", e
	}
	if filepath.Ext(n) == "" {
		n += ".md"
	}
	p := filepath.Join(dir, n)
	if _, e := os.Stat(p); e == nil {
		return "", fmt.Errorf("已存在同名文件：%s", n)
	}
	// 标准模板：首行 #标签|描述（不执行），用户从第二行起写命令。
	tmpl := "#标签|描述（此行不执行，第二行起写命令）\n"
	if e := WriteFileAtomicMode(p, []byte(tmpl), 0o644); e != nil {
		return "", e
	}
	return p, nil
}

// Rename 重命名文件或目录（自动识别类型），返回新路径。
func Rename(oldPath, newName string) (string, error) {
	n, e := SafeName(newName)
	if e != nil {
		return "", e
	}
	fi, e := os.Stat(oldPath)
	if e != nil {
		return "", e
	}
	// 保留原扩展名（若新名未带扩展名）
	if !fi.IsDir() {
		ext := filepath.Ext(oldPath)
		if ext != "" && filepath.Ext(n) == "" {
			n += ext
		}
	}
	newPath := filepath.Join(filepath.Dir(oldPath), n)
	if _, e := os.Stat(newPath); e == nil {
		return "", fmt.Errorf("目标已存在：%s", n)
	}
	if e := os.Rename(oldPath, newPath); e != nil {
		return "", e
	}
	return newPath, nil
}

// Delete 删除文件或目录（目录递归删除）。调用方须先做二次确认。
// 直接删除，不做任何备份或回收中转。
func Delete(path string) error {
	fi, e := os.Stat(path)
	if e != nil {
		return e
	}
	if fi.IsDir() {
		return os.RemoveAll(path)
	}
	return os.Remove(path)
}
