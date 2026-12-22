// Package segfmt 定义 np 唯一的命令文件格式。
//
// 格式规范（唯一标准）：
//
//	#标签|描述              <- 条目首行：# 开头，| 前是标签、| 后是描述（给人看，不执行）
//	具体命令（可多行）        <- 第二行起才是命令；段内无空行的多行都属于同一条命令
//	                        <- 空行 = 条目边界
//	#标签2|描述2
//	命令...
//
// 铁律：
//  1. 首行必须是 #标签|描述；命令从第二行开始，绝不允许反过来。
//  2. 空行分段；段内没有空行的多行 = 同一条命令（一次执行）。
//  3. 任何 # 开头的行都是给人看的说明，执行时一律过滤，绝不送进终端。
//  4. 文本支持 .txt / .md 两种扩展名，解析规则完全一致。
//
// 容错：即便误把 #标签|描述 写在命令之后，解析器也只把 # 行当说明、
// 非 # 行当命令，保证"执行只输入具体命令"，不会把描述当命令执行出错。
package segfmt

import "strings"

// Format 命令文件格式。仅保留一种标准格式（历史格式已剔除）。
type Format int

const (
	// FormatStd 段式标准格式：#标签|描述 首行 + 命令本体。
	FormatStd Format = iota
)

// String 返回格式名（写入索引快照的技术标识，非产品版本号）。
func (f Format) String() string { return "seg" }

// Segment 一个命令段（= 一条命令条目）。
type Segment struct {
	Label string   // 标签（首行 # 后、| 前）
	Desc  string   // 描述（首行 | 后）
	Body  []string // 命令本体行（非 # 行，保持顺序；多行同段 = 一次执行）
	Num   int      // 段序号（0 起）
}

// DescText 说明文本（兼容旧调用）。
func (s Segment) DescText() string { return s.Desc }

// BodyText 命令本体（多行用换行连接，已去除首尾空行）。
func (s Segment) BodyText() string {
	return strings.Trim(strings.Join(s.Body, "\n"), "\n")
}

// LabelText 条目标签：优先首行标签，其次描述，最后命令首行截断。
func (s Segment) LabelText() string {
	if l := strings.TrimSpace(s.Label); l != "" {
		return l
	}
	if d := strings.TrimSpace(s.Desc); d != "" {
		return d
	}
	body := strings.Split(s.BodyText(), "\n")
	if len(body) > 0 {
		return truncate(strings.TrimSpace(body[0]), 24)
	}
	return "(无名命令)"
}

// Exec 返回可执行的命令文本：过滤掉所有 # 说明行与空行，多行保留换行（一次执行）。
// 这是"执行只输入具体命令、绝不接收 #标签|描述"的核心保证。
func (s Segment) Exec() string {
	var kept []string
	for _, l := range s.Body {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		kept = append(kept, l)
	}
	return strings.Trim(strings.Join(kept, "\n"), "\n")
}

// Parse 解析文件内容（唯一格式）。返回段列表与格式标识。
func Parse(content string) ([]Segment, Format) {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	var segs []Segment
	for _, block := range splitBlocks(content) {
		seg := parseBlock(block)
		if strings.TrimSpace(seg.Exec()) == "" {
			continue // 只有说明没有命令的段：忽略
		}
		seg.Num = len(segs)
		segs = append(segs, seg)
	}
	return segs, FormatStd
}

// ParseSegments 仅返回段列表的便捷接口。
func ParseSegments(content string) []Segment {
	segs, _ := Parse(content)
	return segs
}

// Issue 一条命令格式问题（供 np check 与界面提示使用）。
type Issue struct {
	Line    int    // 行号（文件内绝对行号，1 起）
	Block   int    // 条目序号（1 起）
	Reason  string // 问题描述
	Excerpt string // 出错行内容片段
}

// Validation 严格校验结果：合法段 + 全部格式问题。
type Validation struct {
	Segs   []Segment // 仅含格式合法的条目（非法条目不加载）
	Issues []Issue   // 全部格式问题
}

// Validate 严格校验文件内容（命令行书写规则）。
//
// 规则（唯一标准，违反即判为不规范、不加载该条目）：
//  1. 每个条目（空行分隔）首行必须 `#标签|描述`：以 # 开头、含 | 、标签非空、描述非空。
//  2. 首行之后必须有命令本体（至少一行非 # 命令）。
//  3. # 说明行只能出现在条目首行；命令之后再出现 # 行 = 错位，拒绝加载
//     （这正是防止"第一行命令、第二行 #标签|描述"导致描述被当命令执行的关键）。
//  4. 首行是命令（非 # 开头）= 缺少标签头，拒绝加载。
//  5. 只有标签描述、没有命令的条目 = 空条目，拒绝加载。
//
// Parse 保持宽松解析以保证执行安全；Validate 负责判定"书写是否规范"。
func Validate(content string) Validation {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(content, "\n")
	var v Validation

	type block struct {
		start int
		lines []string
	}
	var blocks []block
	var cur *block
	for i, raw := range lines {
		if strings.TrimSpace(raw) == "" {
			if cur != nil {
				blocks = append(blocks, *cur)
				cur = nil
			}
			continue
		}
		if cur == nil {
			cur = &block{start: i + 1}
		}
		cur.lines = append(cur.lines, raw)
	}
	if cur != nil {
		blocks = append(blocks, *cur)
	}

	for bi, b := range blocks {
		seg, issues := validateBlock(b.lines, b.start, bi+1)
		v.Issues = append(v.Issues, issues...)
		if len(issues) == 0 && strings.TrimSpace(seg.Exec()) != "" {
			seg.Num = len(v.Segs)
			v.Segs = append(v.Segs, seg)
		}
	}
	return v
}

// validateBlock 校验单个条目，返回（宽松解析出的段, 问题列表）。
func validateBlock(lines []string, startLine, blockNo int) (Segment, []Issue) {
	var issues []Issue
	add := func(line int, reason, excerpt string) {
		issues = append(issues, Issue{Line: line, Block: blockNo, Reason: reason, Excerpt: clip(excerpt, 60)})
	}

	first := strings.TrimSpace(lines[0])
	firstIsMeta := strings.HasPrefix(first, "#")
	if !firstIsMeta {
		add(startLine, "条目首行必须是 #标签|描述，不能以命令开始", lines[0])
	} else {
		meta := strings.TrimSpace(strings.TrimPrefix(first, "#"))
		i := strings.Index(meta, "|")
		if i < 0 {
			add(startLine, "首行缺少 | 分隔符，应为 #标签|描述", lines[0])
		} else {
			if strings.TrimSpace(meta[:i]) == "" {
				add(startLine, "标签不能为空（#与|之间）", lines[0])
			}
			if strings.TrimSpace(meta[i+1:]) == "" {
				add(startLine, "描述不能为空（|之后）", lines[0])
			}
		}
	}

	bodyCount := 0
	for j := 1; j < len(lines); j++ {
		t := strings.TrimSpace(lines[j])
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "#") {
			add(startLine+j, "#说明行只能在条目首行；命令之后不应再有 # 行（防止描述被当命令执行）", lines[j])
			continue
		}
		bodyCount++
	}
	// 仅当首行是合法 # 头时才报"无命令"；首行是命令的情形上面已报"不能以命令开始"，避免重复。
	if firstIsMeta && bodyCount == 0 {
		add(startLine, "条目只有标签/描述，没有可执行命令", "")
	}

	return parseBlock(lines), issues
}

// splitBlocks 按空行切块（连续空行视为一个分隔）。
func splitBlocks(content string) [][]string {
	var blocks [][]string
	var cur []string
	for _, raw := range strings.Split(content, "\n") {
		if strings.TrimSpace(strings.TrimRight(raw, "\r")) == "" {
			if len(cur) > 0 {
				blocks = append(blocks, cur)
				cur = nil
			}
			continue
		}
		cur = append(cur, strings.TrimRight(raw, "\r"))
	}
	if len(cur) > 0 {
		blocks = append(blocks, cur)
	}
	return blocks
}

// parseBlock 解析单个段：# 行一律作说明（提取标签/描述），非 # 行作命令本体。
func parseBlock(lines []string) Segment {
	var s Segment
	var body []string
	for _, raw := range lines {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "#") {
			meta := strings.TrimSpace(strings.TrimPrefix(t, "#"))
			if i := strings.Index(meta, "|"); i >= 0 {
				label := strings.TrimSpace(meta[:i])
				desc := strings.TrimSpace(meta[i+1:])
				if s.Label == "" {
					s.Label = label
				}
				if s.Desc == "" {
					s.Desc = desc
				} else if desc != "" {
					s.Desc += " · " + desc
				}
			} else if meta != "" {
				if s.Desc == "" {
					s.Desc = meta
				} else {
					s.Desc += " · " + meta
				}
			}
			continue // 说明行绝不进入命令本体
		}
		body = append(body, raw)
	}
	s.Body = body
	return s
}

// Render 把段列表序列化为标准文本（#标签|描述 首行 + 命令本体，段间空一行）。
func Render(segs []Segment) string {
	var out []string
	for _, s := range segs {
		var block []string
		label := strings.TrimSpace(s.Label)
		desc := strings.TrimSpace(s.Desc)
		if label != "" || desc != "" {
			block = append(block, "#"+label+"|"+desc)
		}
		for _, b := range s.Body {
			if strings.TrimSpace(b) != "" {
				block = append(block, b)
			}
		}
		if len(block) == 0 {
			continue
		}
		out = append(out, strings.Join(block, "\n"))
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "\n\n") + "\n"
}

// RenderSegment 把单个段序列化为文本块（不含结尾空行）。
func RenderSegment(s Segment) string {
	return strings.TrimRight(Render([]Segment{s}), "\n")
}

// ---------- 内部工具 ----------

func truncate(s string, n int) string {
	return clip(s, n)
}

// clip 按 rune 截断，超出加省略号。
func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "..."
}
