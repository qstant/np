// Package search 提供纯本地的 fzf 风格模糊检索引擎（不调用任何模型 / 不联网 / 无同义词表）。
//
// 检索语义（对齐 fzf）：
//   - 多关键字：按空白切词，词与词之间是 AND（每个词都要命中），越精准越靠前；
//   - 模糊匹配：子串/子序列匹配（字符按顺序出现即可，不必连续），大小写不敏感；
//   - 打分：连续匹配、词首、前缀、驼峰命中给高分，间隔给惩罚；
//   - 加权：标签 > 描述 > 分类 > 命令正文，同一词取命中的最佳字段分；
//   - 结果按相关度降序，同分按原始顺序，稳定可预期。
//
// 不做语义扩展、同义词归一、拼音/英文缩写映射、错别字容错——这些是"猜用户想搜什么"，
// 与 fzf「照字面模糊匹配、用排序体现相关度」的心智相反，故明确取消。
package search

import (
	"math"
	"sort"
	"strings"
	"unicode"
)

// Field 加权检索字段。Weight 越大，命中该字段得分越高。
type Field struct {
	Text   string
	Weight float64
}

// Doc 一个可检索文档（通常是一条命令）。
type Doc struct {
	ID     string
	Fields []Field
}

// Result 检索结果。
type Result struct {
	ID    string
	Score float64
}

// Engine 本地 fzf 风格模糊检索引擎。
type Engine struct {
	docs []Doc
}

// NewEngine 基于文档集构建引擎（fzf 风格为即时扫描，无需预建倒排索引）。
func NewEngine(docs []Doc) *Engine {
	return &Engine{docs: docs}
}

// Options 查询选项。保留 AllWords/Fuzzy 字段以兼容既有调用方；
// 检索语义固定为 fzf 的「多词 AND + 子序列模糊」，两个开关不再改变语义。
type Options struct {
	Limit    int  // 返回条数上限，0 = 20
	AllWords bool // 兼容字段（已固定为多词 AND）
	Fuzzy    bool // 兼容字段（已固定为子序列模糊）
}

// isSeparator 判断字符是否为"词首分隔符"，用于词首命中加权。
func isSeparator(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case '/', '-', '_', '.', '|', ':', '=', ',', ';', '(', ')', '[', ']', '{', '}', '<', '>', '"', '\'':
		return true
	}
	return false
}

// fuzzyScore 计算 pattern 作为 text 子序列的最佳匹配分数。
// 参照 fzf：命中基础分 + 词首/前缀/驼峰奖励 + 连续匹配奖励 - 间隔惩罚；
// 大小写不敏感；尝试每个可能首字符起点取最高分，避免贪心错过更优解。
// 未命中返回 ok=false。
func fuzzyScore(pattern, text string) (score int, ok bool) {
	p := []rune(strings.ToLower(pattern))
	tLower := []rune(strings.ToLower(text))
	tOrig := []rune(text)
	n, m := len(p), len(tLower)
	if n == 0 {
		return 0, true
	}
	if n > m {
		return 0, false
	}

	const (
		matchScore       = 16
		prefixBonus      = 10
		wordStartBonus   = 6
		camelBonus       = 4
		consecutiveBonus = 8
	)

	// 每个位置的命中奖励（词首/前缀/驼峰）。
	bonus := make([]int, m)
	for i := 0; i < m; i++ {
		switch {
		case i == 0:
			bonus[i] = prefixBonus
		case isSeparator(tLower[i-1]):
			bonus[i] = wordStartBonus
		case unicode.IsUpper(tOrig[i]) && unicode.IsLower(tOrig[i-1]):
			bonus[i] = camelBonus
		}
	}

	best := math.MinInt
	for start := 0; start < m; start++ {
		if tLower[start] != p[0] {
			continue
		}
		s := matchScore + bonus[start]
		prev := start
		matched := true
		for i := 1; i < n; i++ {
			found := -1
			for j := prev + 1; j < m; j++ {
				if tLower[j] == p[i] {
					found = j
					break
				}
			}
			if found < 0 {
				matched = false
				break
			}
			s += matchScore + bonus[found]
			if found == prev+1 {
				s += consecutiveBonus
			} else {
				gap := found - prev - 1
				s -= 3 + gap - 1 // 间隔惩罚：越远扣越多
			}
			prev = found
		}
		if matched && s > best {
			best = s
		}
	}
	if best == math.MinInt {
		return 0, false
	}
	return best, true
}

// Match 判断 pattern 是否为 text 的 fzf 风格模糊匹配（大小写不敏感）。
// 供目录层按目录名过滤复用，与命令检索同一套模糊语义。
func Match(pattern, text string) bool {
	_, ok := fuzzyScore(pattern, text)
	return ok
}

// Search 执行 fzf 风格检索：多关键字按空白切词、词间 AND；
// 每个词在文档各字段取最高加权命中分；全部命中才入选，按总分降序返回。
func (e *Engine) Search(query string, opt Options) []Result {
	if e == nil || len(e.docs) == 0 {
		return nil
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil
	}
	if opt.Limit <= 0 {
		opt.Limit = 20
	}
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 {
		return nil
	}

	type pair struct {
		doc   int
		score int
	}
	pairs := make([]pair, 0)
	for i, doc := range e.docs {
		total := 0
		allHit := true
		for _, term := range terms {
			bestField := math.MinInt
			for _, f := range doc.Fields {
				if f.Text == "" || f.Weight <= 0 {
					continue
				}
				s, ok := fuzzyScore(term, f.Text)
				if !ok {
					continue
				}
				// 字段权重用 log2 压缩：既保证标签优先，又让正文命中能进结果。
				ws := int(float64(s) * math.Log2(f.Weight+1.0))
				if ws > bestField {
					bestField = ws
				}
			}
			if bestField == math.MinInt {
				allHit = false
				break
			}
			total += bestField
		}
		if allHit {
			pairs = append(pairs, pair{doc: i, score: total})
		}
	}

	sort.Slice(pairs, func(a, b int) bool {
		if pairs[a].score == pairs[b].score {
			return pairs[a].doc < pairs[b].doc // 同分稳定按原始顺序
		}
		return pairs[a].score > pairs[b].score
	})
	if len(pairs) > opt.Limit {
		pairs = pairs[:opt.Limit]
	}
	out := make([]Result, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, Result{ID: e.docs[p.doc].ID, Score: float64(p.score)})
	}
	return out
}

// Len 返回引擎中的文档数。
func (e *Engine) Len() int {
	if e == nil {
		return 0
	}
	return len(e.docs)
}
