package cli

import (
	"fmt"
	"strings"
)

// render 原地重绘整个屏幕（不切 alt-screen）。
func (a *App) render() {
	cols, rows := a.t.Size()
	a.t.moveTo(1, 1)
	var sb strings.Builder
	modeName := "执行模式 [n]"
	if a.mode == ModePrint {
		modeName = "打印模式 [p]"
	}
	head := "┌─ np 命令管理器  " + modeName
	warn := ""
	if n := len(a.data.issues); n > 0 {
		warn = "  ⚠ " + itoa(n) + "个格式错误未加载(np check)"
	}
	headW := displayWidth(head + warn)
	sb.WriteString(ansiBold + head + ansiRed + warn + ansiReset + ansiBold + " " +
		strings.Repeat("─", maxInt(0, cols-headW-1)) + "┐" + ansiReset + "\n")

	// 路径行：显示当前所在目录层级（最多 3 级）。
	pathLine := "├─ 位置: " + a.currentPathLabel()
	sb.WriteString(ansiDim + pathLine + ansiReset + "\n")

	if a.view == ViewCategory {
		a.renderCats(&sb, cols)
	} else {
		a.renderCmds(&sb, cols)
	}
	// 详情区
	a.renderDetail(&sb, cols)
	// 状态行
	status := a.status
	if a.filter != "" {
		status = "输入：「" + a.filter + "」  (回车确认 / Esc 清除)"
	}
	sb.WriteString(ansiDim + "│ " + clipDisplay(status, cols-4) + padDisplay("", maxInt(0, cols-4-displayWidth(status))) + " │" + ansiReset + "\n")
	// 功能键条
	a.renderKeybar(&sb, cols)
	out := sb.String()
	fmt.Fprint(a.t.out, out)
	used := strings.Count(out, "\n")
	for i := used; i < rows-1; i++ {
		a.t.clearLine()
		fmt.Fprint(a.t.out, "\n")
	}
}

// currentPathLabel 当前视图的位置描述。
func (a *App) currentPathLabel() string {
	switch a.view {
	case ViewSearch:
		return "搜索结果「" + a.searchQuery + "」"
	case ViewCommand:
		if a.allCmds {
			return "全部命令（跨目录）"
		}
		return a.data.dirPath(a.cmdDir) + " · 命令列表"
	default:
		return a.data.dirPath(a.curDir) + " · 目录浏览"
	}
}

// renderCats 渲染目录浏览：序号 | 子目录名（带 子目录数/命令数）。
func (a *App) renderCats(sb *strings.Builder, cols int) {
	entries := a.data.dirEntries(a.curDir)
	n := len(entries)
	h := a.listHeight()
	wSeq := 6
	wName := maxInt(8, cols-wSeq-24)
	sb.WriteString(fmt.Sprintf("│ %s │ %s %s\n",
		padDisplay("序号", wSeq), padDisplay("子目录（回车进入）", wName), ansiDim+"(共"+itoa(n)+"项)"+ansiReset))
	sb.WriteString("├" + strings.Repeat("─", cols-2) + "┤\n")
	if n == 0 {
		sb.WriteString(ansiDim + "│  (当前目录为空；执行模式按 /a 新建子目录)  │" + ansiReset + "\n")
		return
	}
	end := minInt(n, a.dirTop+h)
	for i := a.dirTop; i < end; i++ {
		e := entries[i]
		marker := "  "
		bg := ""
		if i == a.dirSel {
			marker = ansiCyan + "> " + ansiReset
			bg = ansiBgSel
		}
		name := e.Name
		if e.Global {
			name = "〔全〕" + name
		} else if e.ChildCount > 0 {
			name = "〔目〕" + name
		}
		hint := ""
		if e.Global {
			hint = itoa(e.CmdCount) + "条"
		} else if e.ChildCount > 0 {
			hint = itoa(e.ChildCount) + "个子目录"
		} else {
			hint = itoa(e.CmdCount) + "条命令"
		}
		row := fmt.Sprintf("%s%s %s %s%s", marker, padDisplay(itoa(i+1), wSeq-2),
			padDisplay(clipDisplay(name, wName), wName), ansiDim, hint)
		row = padDisplay(row, cols-4)
		sb.WriteString("│ " + bg + row + " │" + ansiReset + "\n")
	}
	if a.dirTop > 0 || end < n {
		sb.WriteString(ansiDim + fmt.Sprintf("│   … 第 %d-%d / %d 项（↑↓ 滚动）…", a.dirTop+1, end, n) + ansiReset + "\n")
	}
}

// renderCmds 渲染命令列表：序号 | 标签 | 命令。
func (a *App) renderCmds(sb *strings.Builder, cols int) {
	list := a.currentCmds()
	n := len(list)
	h := a.listHeight()
	cat := a.currentPathLabel()
	wSeq, wTag := 6, 16
	wCmd := maxInt(10, cols-wSeq-wTag-10)
	sb.WriteString("│ " + padDisplay("序号", wSeq) + " " + padDisplay("标签", wTag) + " " +
		padDisplay("命令", wCmd) + ansiDim + "│ " + clipDisplay(cat, 14) + ansiReset + "\n")
	sb.WriteString("├" + strings.Repeat("─", cols-2) + "┤\n")
	if n == 0 {
		sb.WriteString(ansiDim + "│  (该目录下暂无命令；执行模式按 /a 新增)  │" + ansiReset + "\n")
		return
	}
	end := minInt(n, a.cmdTop+h)
	for i := a.cmdTop; i < end; i++ {
		it := list[i]
		bg := ""
		if i == a.cmdSel {
			bg = ansiBgSel
		}
		label := it.Label
		if len(it.Params) > 0 {
			label = "〈参〉" + label
		}
		cmdOne := strings.ReplaceAll(it.Command, "\n", " ")
		row := fmt.Sprintf("%s %s %s", padDisplay(itoa(it.Index), wSeq),
			padDisplay(clipDisplay(label, wTag), wTag), padDisplay(clipDisplay(cmdOne, wCmd), wCmd))
		row = padDisplay(row, cols-4)
		sb.WriteString("│ " + bg + row + " │" + ansiReset + "\n")
	}
	if a.cmdTop > 0 || end < n {
		sb.WriteString(ansiDim + fmt.Sprintf("│   … 第 %d-%d / %d 条（↑↓ 滚动）…", a.cmdTop+1, end, n) + ansiReset + "\n")
	}
}

// renderDetail 底部详情区。
func (a *App) renderDetail(sb *strings.Builder, cols int) {
	sb.WriteString("├" + strings.Repeat("─", cols-2) + "┤\n")
	if a.view == ViewCommand || a.view == ViewSearch {
		list := a.currentCmds()
		if a.cmdSel >= 0 && a.cmdSel < len(list) {
			it := list[a.cmdSel]
			sb.WriteString("│ " + ansiBold + "详情" + ansiReset + "  分类:" + it.Cat + "  标签:" + it.Label + "\n")
			if it.Desc != "" {
				sb.WriteString("│ 描述: " + clipDisplay(it.Desc, cols-8) + "\n")
			}
			if len(it.Params) > 0 {
				sb.WriteString("│ " + ansiRed + "待填参数(" + itoa(len(it.Params)) + "): " +
					clipDisplay(joinPrompts(it.Params), cols-20) + "（回车执行前逐项填写）" + ansiReset + "\n")
			}
			sb.WriteString("│ " + ansiYellow + "命令:" + ansiReset + "\n")
			lines := strings.Split(it.Command, "\n")
			for i, l := range lines {
				if i >= detailMax-3 {
					sb.WriteString(ansiDim + fmt.Sprintf("│   …（命令共 %d 行）…\n", len(lines)) + ansiReset)
					break
				}
				sb.WriteString("│   " + clipDisplay(l, cols-8) + "\n")
			}
		}
	} else {
		sb.WriteString("│ " + ansiBold + "详情" + ansiReset + "  " + a.modeTip() + "\n")
		sb.WriteString("│ 目录最多3级：有子目录只显示子目录，叶子目录才显示命令；直接打字全局搜索\n")
	}
}

// renderKeybar 底部快捷键菜单（双控制体系）。
func (a *App) renderKeybar(sb *strings.Builder, cols int) {
	sb.WriteString("├" + strings.Repeat("─", cols-2) + "┤\n")
	bar1 := "↑↓选择  Enter/→进入目录或执行  ←/Esc返回上一级  /斜杠命令"
	bar2 := "Ctrl+N新建 R改名 A子目录或命令 D删除 E编辑 F改文件（Ctrl键）"
	sb.WriteString(ansiDim + "│ " + clipDisplay(bar1, cols-4) + ansiReset + "\n")
	sb.WriteString(ansiDim + "│ " + clipDisplay(bar2, cols-4) + ansiReset + "\n")
	sb.WriteString("└" + strings.Repeat("─", cols-2) + "┘\n")
}

const (
	ansiReset  = "\x1b[0m"
	ansiBold   = "\x1b[1m"
	ansiDim    = "\x1b[2m"
	ansiCyan   = "\x1b[36m"
	ansiYellow = "\x1b[33m"
	ansiRed    = "\x1b[31m"
	ansiBgSel  = "\x1b[46m"
)

func displayWidth(s string) int {
	w := 0
	for _, r := range stripANSI(s) {
		if r > 0x7f {
			w += 2
		} else {
			w++
		}
	}
	return w
}

func padDisplay(s string, w int) string {
	d := displayWidth(s)
	if d >= w {
		return s
	}
	return s + strings.Repeat(" ", w-d)
}

func clipDisplay(s string, w int) string {
	s = stripANSI(s)
	if displayWidth(s) <= w {
		return s
	}
	var sb strings.Builder
	width := 0
	for _, r := range s {
		rw := 1
		if r > 0x7f {
			rw = 2
		}
		if width+rw > w-1 {
			break
		}
		sb.WriteRune(r)
		width += rw
	}
	return sb.String() + "…"
}

func stripANSI(s string) string {
	var sb strings.Builder
	in := false
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b {
			in = true
			continue
		}
		if in {
			if (s[i] >= 'A' && s[i] <= 'Z') || (s[i] >= 'a' && s[i] <= 'z') {
				in = false
			}
			continue
		}
		sb.WriteByte(s[i])
	}
	return sb.String()
}

func itoa(n int) string { return fmt.Sprintf("%d", n) }
