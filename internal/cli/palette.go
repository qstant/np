package cli

// palette.go —— 终端色深检测 + 主题配色（参照源码 palette8.go）。
//
// 高端精美：256 色/真彩终端用柔和 256 色板，选中行青底深字、边框分色、标签/命令分色高亮。
// 8 色降级：物理控制台 TERM=linux 等低色终端强制 ANSI profile 并用 8 标准色安全板，
//   选中行改绿底白字（避免 256 色被剥掉后黑字在黑底隐形）——这是源码踩过的坑。

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// 主题颜色变量（运行时按色深切换）。全部为 var，供 initTheme 覆盖。
var (
	cBorder = lipgloss.Color("6")   // 普通边框：青
	cFocus  = lipgloss.Color("51")  // 搜索框焦点边框：亮青（高端）
	cTitle  = lipgloss.Color("86")  // 标题/详情标题：亮青
	cDir    = lipgloss.Color("42")  // 目录文字：亮绿青
	cFile   = lipgloss.Color("231") // 命令/普通文字：近白
	cDesc   = lipgloss.Color("245") // 说明/辅助：灰
	cSel    = lipgloss.Color("36")  // 选中行背景：青绿
	cSelFg  = lipgloss.Color("16")  // 选中行前景：深（青底上清晰）
	cOK     = lipgloss.Color("46")  // 成功：亮绿
	cWarn   = lipgloss.Color("214") // 提示：琥珀
	cErr    = lipgloss.Color("203") // 错误：亮红
	cLabel  = lipgloss.Color("213") // 标签：亮紫（与命令正文区分）
	cCmd    = lipgloss.Color("117") // 命令正文：亮蓝
	cDetail = lipgloss.Color("214") // 详情框边框：琥珀（与搜索框青色区分）
	cScroll = lipgloss.Color("51")  // 滚动条：亮青
)

var themeOnce sync.Once

// initTheme 在启动 TUI 前调用一次：检测色深，必要时切到 8 色安全板。
func initTheme() {
	themeOnce.Do(func() {
		if detect256Color() {
			return // 256 色/真彩：保留上面的高端板，lipgloss 自动检测
		}
		applyTheme8()
	})
}

// detect256Color 三层判定终端是否 256 色+（COLORTERM / TERM 名 / tput colors）。
func detect256Color() bool {
	if ct := strings.ToLower(os.Getenv("COLORTERM")); ct != "" {
		if strings.Contains(ct, "truecolor") || strings.Contains(ct, "24bit") || strings.Contains(ct, "direct") {
			return true
		}
	}
	if strings.Contains(os.Getenv("TERM"), "256color") {
		return true
	}
	if out, e := exec.Command("tput", "colors").Output(); e == nil {
		if n, e2 := strconv.Atoi(strings.TrimSpace(string(out))); e2 == nil {
			return n >= 256
		}
	}
	switch strings.ToLower(os.Getenv("TERM")) {
	case "alacritty", "wezterm", "xterm-kitty", "contour", "foot", "ghostty":
		return true
	}
	return false
}

// applyTheme8 8 标准色安全板（黑红绿黄蓝紫青白）。
func applyTheme8() {
	lipgloss.SetColorProfile(termenv.ANSI)
	cBorder = lipgloss.Color("4") // 蓝
	cFocus = lipgloss.Color("6")  // 青（焦点边框）
	cTitle = lipgloss.Color("6")  // 青
	cDir = lipgloss.Color("6")    // 青
	cFile = lipgloss.Color("7")   // 白
	cDesc = lipgloss.Color("7")   // 白（8色无可靠灰，用白）
	cSel = lipgloss.Color("2")    // 绿底（导航色，醒目）
	cSelFg = lipgloss.Color("7")  // 白字（绿底白字，绝不用黑字）
	cOK = lipgloss.Color("2")     // 绿
	cWarn = lipgloss.Color("3")   // 黄
	cErr = lipgloss.Color("1")    // 红
	cLabel = lipgloss.Color("2")  // 绿（标签）
	cCmd = lipgloss.Color("6")    // 青（命令）
	cDetail = lipgloss.Color("3") // 黄（详情框边框）
	cScroll = lipgloss.Color("6") // 青（滚动条）
}
