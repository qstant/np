// Package model 定义 np 的数据模型：三层结构
//
//	分类（目录） → 文件（.txt/.md） → 命令（段）
//
// 命令文件格式见 internal/segfmt：#标签|描述 首行 + 命令本体，空行分段。
package model

import (
	"strings"
	"time"
)

// Command 一条命令（= 某个命令文件内的一个段）。
type Command struct {
	ID       string // 唯一键：文件相对路径 + "#" + 段序号
	Tag      string // 文件标签（= 文件名去扩展名）
	Label    string // 条目标签（段首行 # 后的标签）
	FileRel  string // 文件相对库根的路径，如 "网络/常用.txt"
	FilePath string // 文件绝对路径
	SegIdx   int    // 段序号（0 起）
	Desc     string // 描述（段首行 | 后）
	Body     string // 命令本体（多行；执行时只取非 # 行）
	Category string // 顶层分类名（根散装文件为空 = 未分类）
	SubPath  string // 所在目录相对路径（根散装为空）
	Format   string // 解析来源格式标识（技术标识）
}

// LabelText 条目标签（首行标签优先，其次文件标签，再其次描述）。
func (c Command) LabelText() string {
	if l := strings.TrimSpace(c.Label); l != "" {
		return l
	}
	if t := strings.TrimSpace(c.Tag); t != "" {
		return t
	}
	if d := strings.TrimSpace(c.Desc); d != "" {
		return d
	}
	return "(未命名)"
}

// DisplayName 展示名：标签 + 描述（用于输出标题、日志）。
func (c Command) DisplayName() string {
	label := c.LabelText()
	desc := strings.TrimSpace(c.Desc)
	switch {
	case label != "" && desc != "" && label != desc:
		return truncate(label+" · "+desc, 30)
	case label != "":
		return truncate(label, 30)
	}
	if b := strings.TrimSpace(c.Body); b != "" {
		return truncate(strings.TrimSpace(strings.Split(b, "\n")[0]), 30)
	}
	return "(无名命令)"
}

// OneLine 命令本体的单行预览（多行折叠为空格分隔，过滤 # 行）。
func (c Command) OneLine() string {
	var kept []string
	for _, l := range strings.Split(c.Body, "\n") {
		if t := strings.TrimSpace(l); t != "" && !strings.HasPrefix(t, "#") {
			kept = append(kept, t)
		}
	}
	return strings.Join(kept, " ")
}

// Exec 返回可执行文本：过滤 # 说明行与空行，多行保留换行（一次执行）。
// 保证绝不把 #标签|描述 等说明内容送进终端。
func (c Command) Exec() string {
	var kept []string
	for _, l := range strings.Split(c.Body, "\n") {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		kept = append(kept, l)
	}
	return strings.Trim(strings.Join(kept, "\n"), "\n")
}

// LineCount 命令本体的有效行数（判断是否多行脚本）。
func (c Command) LineCount() int {
	n := 0
	for _, l := range strings.Split(c.Body, "\n") {
		if t := strings.TrimSpace(l); t != "" && !strings.HasPrefix(t, "#") {
			n++
		}
	}
	return n
}

// DisplayCat 分类展示名（空 → 未分类）。
func (c Command) DisplayCat() string {
	if c.SubPath != "" {
		return c.SubPath
	}
	return "未分类"
}

// SearchText 返回用于检索的全部文本（标签/描述/命令/分类/文件标签）。
func (c Command) SearchText() string {
	return strings.ToLower(strings.Join([]string{
		c.Label, c.Desc, c.Tag, c.Category, c.SubPath, c.Body,
	}, " "))
}

// Match 多关键词 AND 匹配（供无引擎时的兜底，忽略大小写）。
func (c Command) Match(keywords []string) bool {
	if len(keywords) == 0 {
		return true
	}
	hay := c.SearchText()
	for _, kw := range keywords {
		kw = strings.TrimSpace(strings.ToLower(kw))
		if kw == "" {
			continue
		}
		if !strings.Contains(hay, kw) {
			return false
		}
	}
	return true
}

// File 命令文件（= 标签文件，文件名即标签）。
type File struct {
	Name     string    // 文件名（含扩展名），如 "常用.md"
	Tag      string    // 标签 = 文件名去扩展名
	Path     string    // 绝对路径
	Rel      string    // 相对库根路径（斜杠分隔）
	Category string    // 顶层分类名（根散装为空）
	SubPath  string    // 所在目录相对路径（根散装为空）
	Size     int64     // 字节数
	ModTime  time.Time // 修改时间
	Segs     int       // 命令段数
	Format   string    // 格式标识
}

// Category 分类目录节点（支持多级，可挂命令文件）。
type Category struct {
	Name     string      // 目录名
	Path     string      // 绝对路径
	Rel      string      // 相对库根路径
	Depth    int         // 层级，0 = 顶层
	Files    []*File     // 该目录直属的命令文件
	Children []*Category // 子分类
}

// DisplayName 带缩进的展示名（多级目录用两个空格缩进一级）。
func (c *Category) DisplayName() string {
	return strings.Repeat("  ", c.Depth) + c.Name
}

// Walk 深度优先遍历分类树（含自身）。
func (c *Category) Walk(fn func(*Category)) {
	if c == nil {
		return
	}
	fn(c)
	for _, ch := range c.Children {
		ch.Walk(fn)
	}
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}
