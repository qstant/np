package cli

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// 导航键全部走 Ctrl（物理键盘/蓝牙手机键盘都能用，不再依赖 Alt 与物理 Esc）：
//
//	Ctrl+B 返回上一级、Ctrl+N 进入下一级。
//
// 不选 I/K 的原因：Ctrl+I 在终端是 Tab，Ctrl+K 已用于复制命令。
func TestIsNavKey(t *testing.T) {
	b := tea.KeyMsg{Type: tea.KeyCtrlB}
	n := tea.KeyMsg{Type: tea.KeyCtrlN}
	cases := []struct {
		name string
		msg  tea.KeyMsg
		want tea.KeyType
		ok   bool
	}{
		{"Ctrl+B=返回", b, tea.KeyCtrlB, true},
		{"Ctrl+N=进入", n, tea.KeyCtrlN, true},
		{"Ctrl+B不匹配进入", b, tea.KeyCtrlN, false},
		{"Ctrl+N不匹配返回", n, tea.KeyCtrlB, false},
		{"普通字符非导航", tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'b'}}, tea.KeyCtrlB, false},
		{"Esc非导航", tea.KeyMsg{Type: tea.KeyEsc}, tea.KeyCtrlB, false},
		{"带Alt的Ctrl不算", tea.KeyMsg{Type: tea.KeyCtrlB, Alt: true}, tea.KeyCtrlB, false},
	}
	for _, c := range cases {
		got := isNavKey(c.msg, c.want)
		if got != c.ok {
			t.Errorf("%s: isNavKey=%v 期望%v", c.name, got, c.ok)
		}
	}
}

// 固化 Ctrl+B / Ctrl+N 的 String 表达，确认是原生 Ctrl 键而非 Alt/ESC 序列。
func TestNavKeyString(t *testing.T) {
	b := tea.KeyMsg{Type: tea.KeyCtrlB}
	n := tea.KeyMsg{Type: tea.KeyCtrlN}
	if got := b.String(); got != "ctrl+b" {
		t.Errorf("Ctrl+B String=%q 期望 ctrl+b", got)
	}
	if got := n.String(); got != "ctrl+n" {
		t.Errorf("Ctrl+N String=%q 期望 ctrl+n", got)
	}
}
