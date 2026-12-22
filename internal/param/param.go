// Package param 实现 np 的"带参数命令"机制。
//
// 占位符语法（尖括号，参照源码刀⑧裁决）：
//   - 通用写法 <提示文字>：尖括号内任意内容（中英文/数字/符号/空）都视为参数占位符；
//   - 兼容写法 <说明：提示文字>（全角/半角冒号均可）：提示文字取冒号后内容；
//   - 两者等价，提示文字相同的占位符视为同一个参数，只询问一次、一起替换。
//
// 该标记有两重身份：
//  1. 写在标签/描述行 = 给人看的注释，说明这条命令需要填什么参数；
//  2. 写在命令本体 = 待填占位符，执行前由使用者填入的值替换。
//
// 例：
//
//	#git提交|提交当前改动 <说明：提交信息>
//	git add -A
//	git commit -m "<说明：提交信息>"
//
//	#查端口|查看指定端口 <端口>
//	ss -tulnp | grep <端口>
//
// 执行时先弹就地输入框逐项填写，填完把命令体里所有同名占位符替换成所填值，
// 再用替换后的纯命令执行。绝不把标记本身送进终端。
package param

import (
	"regexp"
	"strings"
)

// placeholderRe 匹配尖括号占位符 <...>（尖括号内不含 < > 与换行，防止跨行误匹配）。
// 参照源码刀⑧裁决：尖括号内不论中英文/数字/符号/空，一律视为参数占位符。
// 同时兼容 <说明：提示> 写法：其提示文字取冒号后内容，与源码通用写法等价。
var placeholderRe = regexp.MustCompile(`<([^<>\r\n]*)>`)

// promptOf 由尖括号内原文得到参数提示名：
//   - "<说明：端口>" / "<说明:端口>" → "端口"（去掉"说明："前缀，向后兼容）
//   - "<端口>" → "端口"（源码通用写法）
//   - "<>" → ""（空名参数，展示为通用提示）
func promptOf(inner string) string {
	s := strings.TrimSpace(inner)
	if strings.HasPrefix(s, "说明：") || strings.HasPrefix(s, "说明:") {
		s = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(s, "说明："), "说明:"))
	}
	return s
}

// Placeholder 一个参数占位符。
type Placeholder struct {
	Raw    string // 原始标记文本，如 "<说明：提交信息>"
	Prompt string // 提示文字（去空白），作为参数唯一标识，如 "提交信息"
}

// Parse 按出现顺序提取文本中的所有占位符；相同 Prompt 去重（同一参数只问一次）。
// 空名参数（<>）也作为一种占位符保留，用空字符串 Prompt 表示（源码支持，填值时给通用提示）。
func Parse(text string) []Placeholder {
	matches := placeholderRe.FindAllStringSubmatch(text, -1)
	out := make([]Placeholder, 0, len(matches))
	seen := make(map[string]bool, len(matches))
	for _, m := range matches {
		inner := strings.TrimSpace(m[1])
		// 带"说明"前缀但内容为空（<说明：>）= 空注释标记，无参数意义，忽略。
		if (strings.HasPrefix(inner, "说明：") || strings.HasPrefix(inner, "说明:")) && promptOf(inner) == "" {
			continue
		}
		prompt := promptOf(inner)
		if seen[prompt] {
			continue
		}
		seen[prompt] = true
		out = append(out, Placeholder{Raw: m[0], Prompt: prompt})
	}
	return out
}

// Prompts 返回去重后的参数提示文字列表（按出现顺序）。
func Prompts(text string) []string {
	ps := Parse(text)
	if len(ps) == 0 {
		return nil
	}
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.Prompt)
	}
	return out
}

// Has 文本是否含至少一个合法占位符。
func Has(text string) bool {
	return len(Parse(text)) > 0
}

// Count 文本中合法占位符的去重个数。
func Count(text string) int { return len(Parse(text)) }

// Fill 用 values（key=提示文字，value=使用者填写值）替换 text 中所有占位符。
// 提示文字按 promptOf 归一化：<说明：端口> 与 <端口> 都对应 key="端口"。
// 找不到对应值的占位符保持原样，是否填全由调用方用 Missing 复核。
// 使用 ReplaceAllStringFunc 逐匹配替换，避免填入值中的 $ 被当作正则反向引用。
func Fill(text string, values map[string]string) string {
	return placeholderRe.ReplaceAllStringFunc(text, func(raw string) string {
		m := placeholderRe.FindStringSubmatch(raw)
		if len(m) < 2 {
			return raw
		}
		inner := strings.TrimSpace(m[1])
		// 空说明标记 <说明：> 无参数意义，保持原样不替换。
		if (strings.HasPrefix(inner, "说明：") || strings.HasPrefix(inner, "说明:")) && promptOf(inner) == "" {
			return raw
		}
		key := promptOf(m[1])
		if v, ok := values[key]; ok {
			return v
		}
		// 兼容调用方直接用尖括号内原文做 key 的情况。
		if v, ok := values[strings.TrimSpace(m[1])]; ok {
			return v
		}
		return raw
	})
}

// Unfilled 返回替换后仍残留的占位符标记（用于观察结果串，含填入值自带的标记，
// 不宜直接作为"是否填全"的判据）。
func Unfilled(text string) []Placeholder { return Parse(text) }

// Missing 返回 prompts 中在 values 里没有对应值的提示文字（去重保序）。
// 这是"是否填全"的正确判据：只检查待填项是否都有值，不重扫结果串，
// 因此用户填入值本身含 <说明：x> 不会被误判为未填。
func Missing(prompts []string, values map[string]string) []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range prompts {
		if seen[p] {
			continue
		}
		seen[p] = true
		if _, ok := values[p]; !ok {
			out = append(out, p)
		}
	}
	return out
}
