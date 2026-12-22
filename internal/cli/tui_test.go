package cli

import (
	"strings"
	"testing"
)

// TestDispWidth 确认中文/全角按 2 列计宽，ANSI 转义不计入——
// 这是列表列对齐、详情框折行不错位的基础（曾因按 rune 当 1 列导致列参差）。
func TestDispWidth(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"ascii", 5},
		{"中文", 4},
		{"查指定端口", 10},
		{"a中b", 4},
		{"", 0},
	}
	for _, c := range cases {
		if got := dispW(c.in); got != c.want {
			t.Errorf("dispW(%q)=%d, want %d", c.in, got, c.want)
		}
	}
}

// TestPadRightByWidth 确认补空格按显示宽度，中文行与英文行补到同一视觉列。
func TestPadRightByWidth(t *testing.T) {
	a := padRight("中文", 8) // 中文占 4 列 → 补 4 空格
	b := padRight("ascii", 8)
	if dispW(a) != 8 || dispW(b) != 8 {
		t.Errorf("padRight 未按显示宽度补齐: a=%q(%d) b=%q(%d)", a, dispW(a), b, dispW(b))
	}
}

// TestWrapRunesNoLoss 确认折行完整保留所有字符（含中文），不截断不丢字。
func TestWrapRunesNoLoss(t *testing.T) {
	s := "echo '这是一条很长的命令用于测试折行完整显示绝不丢字' && echo third"
	segs := wrapRunes(s, 20)
	joined := ""
	for _, seg := range segs {
		joined += seg
	}
	if joined != s {
		t.Errorf("折行丢字: got=%q want=%q", joined, s)
	}
	for _, seg := range segs {
		if w := dispW(seg); w > 20 {
			t.Errorf("折行段超宽: %q 宽 %d > 20", seg, w)
		}
	}
}

// TestIsAllDigits 序号跳转的纯数字判定：空/含非数字为 false。
func TestIsAllDigits(t *testing.T) {
	cases := map[string]bool{"": false, "1": true, "123": true, "9": true, "1a": false, " 1": false, "１２": false}
	for in, want := range cases {
		if got := isAllDigits(in); got != want {
			t.Errorf("isAllDigits(%q)=%v want %v", in, got, want)
		}
	}
}

// TestSearchScopeIsolation 分层检索范围隔离：在「乙」子树内检索，
// 结果只能来自乙子树，绝不混入甲/丙/根散装命令。
func TestSearchScopeIsolation(t *testing.T) {
	d, err := LoadData(writeTree(t))
	if err != nil {
		t.Fatal(err)
	}
	res := d.SearchInScope("echo", "乙")
	if len(res) == 0 {
		t.Fatal("乙子树内搜 echo 应有命中")
	}
	for _, it := range res {
		if it.Cat != "乙" && !strings.HasPrefix(it.Cat, "乙/") {
			t.Errorf("分层检索跨目录：%q 属于 %q，不应出现在乙范围结果里", it.Label, it.Cat)
		}
	}
	// 全库检索应能拿到甲乙丙各方命令（对比组）
	all := d.SearchInScope("echo", "")
	if len(all) <= len(res) {
		t.Errorf("全库结果(%d)应多于乙子树结果(%d)", len(all), len(res))
	}
}

// TestSubstringFallback 命令正文连续字母子串兜底：搜 DEEP 命中「深命令」(echo DEEP)。
func TestSubstringFallback(t *testing.T) {
	d, err := LoadData(writeTree(t))
	if err != nil {
		t.Fatal(err)
	}
	res := d.SearchInScope("DEEP", "")
	found := false
	for _, it := range res {
		if it.Label == "深命令" {
			found = true
		}
	}
	if !found {
		t.Errorf("搜 DEEP 应通过命令正文子串命中「深命令」，实际结果 %+v", res)
	}
}

// TestFilterDirsByQuery 目录层按名称过滤：只过滤目录名，不检索命令。
func TestFilterDirsByQuery(t *testing.T) {
	d, err := LoadData(writeTree(t))
	if err != nil {
		t.Fatal(err)
	}
	entries := d.dirEntries("")
	filtered := d.FilterDirs("甲", entries)
	if len(filtered) != 1 || filtered[0].Name != "甲" {
		t.Errorf("按目录名过滤异常：%+v", filtered)
	}
	if got := d.FilterDirs("", entries); len(got) != len(entries) {
		t.Errorf("空查询应返回全部目录：got %d want %d", len(got), len(entries))
	}
}
