// segment.go 提供命令文件（标准格式）的段级编辑能力。
//
// 所有操作都基于 internal/segfmt 的解析/序列化，保证与 store 的读取结果一致。
// 标准格式：#标签|描述 首行 + 命令本体；空行分段；# 行不执行。
package fsops

import (
	"fmt"
	"os"
	"path/filepath"

	"np/internal/segfmt"
)

// ReadSegments 读取命令文件的全部段。
func ReadSegments(path string) ([]segfmt.Segment, segfmt.Format, error) {
	data, e := os.ReadFile(path)
	if e != nil {
		return nil, segfmt.FormatStd, e
	}
	segs, f := segfmt.Parse(string(data))
	return segs, f, nil
}

// WriteSegments 用段列表重写命令文件（原子写回）。
func WriteSegments(path string, segs []segfmt.Segment) error {
	return WriteFileAtomic(path, []byte(segfmt.Render(segs)))
}

// WriteFileAtomic 原子写回文件：同目录临时文件 → fsync → 原子 rename 覆盖。
// 目的：避免"写一半崩溃"损坏命令库；保留原文件权限。
func WriteFileAtomic(path string, data []byte) error {
	perm := os.FileMode(0o644)
	if fi, e := os.Stat(path); e == nil {
		perm = fi.Mode().Perm()
	}
	return WriteFileAtomicMode(path, data, perm)
}

// WriteFileAtomicMode 指定权限的原子写回（新建文件同样走原子路径）。
func WriteFileAtomicMode(path string, data []byte, perm os.FileMode) error {
	tmp, e := os.CreateTemp(filepath.Dir(path), ".nptmp_*")
	if e != nil {
		return e
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, e := tmp.Write(data); e != nil {
		_ = tmp.Close()
		return e
	}
	if e := tmp.Sync(); e != nil {
		_ = tmp.Close()
		return e
	}
	if e := tmp.Close(); e != nil {
		return e
	}
	if e := os.Chmod(tmpName, perm); e != nil {
		return e
	}
	if e := os.Rename(tmpName, path); e != nil {
		return e
	}
	cleanup = false
	return nil
}

// AppendSegment 在文件末尾追加一条命令，返回新段序号。
// label = 首行标签，desc = 描述，body = 命令本体行（不含 # 说明）。
func AppendSegment(path, label, desc string, body []string) (int, error) {
	segs, _, e := ReadSegments(path)
	if e != nil {
		return -1, e
	}
	segs = append(segs, segfmt.Segment{Label: label, Desc: desc, Body: body})
	if e := WriteSegments(path, segs); e != nil {
		return -1, e
	}
	return len(segs) - 1, nil
}

// ReplaceSegment 替换指定段的内容。
func ReplaceSegment(path string, idx int, label, desc string, body []string) error {
	segs, _, e := ReadSegments(path)
	if e != nil {
		return e
	}
	if idx < 0 || idx >= len(segs) {
		return fmt.Errorf("段序号越界（0-%d）", len(segs)-1)
	}
	segs[idx] = segfmt.Segment{Label: label, Desc: desc, Body: body}
	return WriteSegments(path, segs)
}

// DeleteSegment 删除指定段。
func DeleteSegment(path string, idx int) error {
	segs, _, e := ReadSegments(path)
	if e != nil {
		return e
	}
	if idx < 0 || idx >= len(segs) {
		return fmt.Errorf("段序号越界（0-%d）", len(segs)-1)
	}
	segs = append(segs[:idx], segs[idx+1:]...)
	return WriteSegments(path, segs)
}

// CreateFileWithSegment 新建命令文件并写入第一条命令（标准格式）。
func CreateFileWithSegment(dir, name, label, desc string, body []string) (string, error) {
	p, e := CreateCmdFile(dir, name)
	if e != nil {
		return "", e
	}
	if label == "" && desc == "" && len(body) == 0 {
		return p, nil
	}
	if e := WriteSegments(p, []segfmt.Segment{{Label: label, Desc: desc, Body: body}}); e != nil {
		return p, e
	}
	return p, nil
}
