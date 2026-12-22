package cli

// editview_render.go —— 编辑维护视图渲染：左侧可折叠目录树 + 右侧可交互命令列表。
// 无顶部搜索框、无顶部说明行；维护快捷键全部放底部提示栏（分行整齐、空格分隔）。
// 目录树符号照源码：折叠=+ 展开=- 无子项=空格；选中蓝底反色。

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

// editTipItems 返回指定分层底部提示栏的快捷键项（键 + 说明，键宽对齐用）。
// 仿 nano：一组组快捷键按固定键宽左对齐排成网格，不用中点、不用省略号。
func editTipItems(layer int) []keyHint {
	if layer == editLayerPreview {
		return []keyHint{
			{"↑↓", "选命令"}, {"a", "追加"}, {"d", "删除"}, {"e", "修改"},
			{"←→", "看长命令"}, {"Esc", "返回目录"}, {"^B", "返回目录"},
			{"^Q", "退出"}, {"F1", "帮助"},
		}
	}
	// 目录树层固定 9 项=3 列×3 行（项目要求：帮助栏最多三列三行）。
	// ↑↓ 选与 Enter 直接编辑为不言自明操作不再列出；^R/^D 合并一项。
	return []keyHint{
		{"h/l", "折叠展开"}, {"v", "预览文件"}, {"Enter", "编辑"},
		{"^A", "建目录"}, {"^N", "建文件"}, {"^R/^D", "改名删除"},
		{"^B", "返回"}, {"^Q", "退出"}, {"F1", "帮助"},
	}
}

// keyHint 一个快捷键提示项：键 + 说明。
type keyHint struct {
	key  string
	desc string
}

// renderKeyBar 把快捷键项渲染成固定的三列网格（最多三行、整块居中、紧凑）。
//
// 判据（项目负责人 2026-12-22 令）：帮助栏按字数长短分组、列宽一致、整齐紧凑，
// 绝不超过三行；不因屏宽变窄而降列成四/五行把命令详情挤没。
// 每项「键 + 单空格 + 说明」，行优先填 3 列；列宽取本列最宽项，列间固定 3 空格，
// 整块按屏宽居中，末行按各列就位对齐，绝不用省略号截断。
func renderKeyBar(items []keyHint, w int) []string {
	if len(items) == 0 {
		return nil
	}
	const colGap = 3 // 默认紧凑列距（不随屏宽膨胀）
	// 恒定最多 3 列（项目要求：四列在手机竖屏必然截断出残缺项）。
	// 各分层提示项已精简到 ≤9 项 = 恰 3 行；万一超 9 项则多排一行，绝不升列截断。
	cols := 3
	if cols > len(items) {
		cols = len(items)
	}
	// 列距自适应：屏宽装不下时依次收 3→2→1，保证每行完整不折行；
	// 仍装不下（列宽由整列最宽项决定）则逐行紧凑打包兜底。
	// 极窄屏三列物理放不下时按「绝不截断」底线降 2 列、1 列重排（常规手机宽度永不触发）。
	for _, c := range []int{cols, 2, 1} {
		for _, gap := range []int{colGap, 2, 1} {
			if lines, ok := layoutKeyBar(items, w, c, gap, false); ok {
				return lines
			}
		}
		packed := packKeyBarRows(items, w, c)
		allFit := true
		for _, ln := range packed {
			if dispW(stripANSI(ln)) > w {
				allFit = false
				break
			}
		}
		if allFit {
			return packed
		}
	}
	return packKeyBarRows(items, w, 1)
}

// packKeyBarRows 极窄屏兜底：每行单元格以单空格连接、整行居中，放弃跨行列对齐，
// 换取每行都完整放进屏宽（绝不折行、绝不截断）。
func packKeyBarRows(items []keyHint, w, cols int) []string {
	rows := (len(items) + cols - 1) / cols
	lines := make([]string, 0, rows)
	for r := 0; r < rows; r++ {
		var b strings.Builder
		for c := 0; c < cols; c++ {
			i := r*cols + c
			if i >= len(items) {
				break
			}
			if c > 0 {
				b.WriteString(" ")
			}
			b.WriteString(items[i].key + " " + items[i].desc)
		}
		row := b.String()
		padL := 0
		if dw := dispW(row); w > dw {
			padL = (w - dw) / 2
		}
		lines = append(lines, strings.Repeat(" ", padL)+row)
	}
	return lines
}

// layoutKeyBar 按 cols 列排布；force=true 忽略宽度检查（固定三列用），保证行数与内容。
// 行优先填入：第 i 项落在第 i%cols 列；列宽 = 该列内最宽一项宽度；列间固定 gap，整块居中。
func layoutKeyBar(items []keyHint, w, cols, gap int, force bool) ([]string, bool) {
	if cols > len(items) {
		cols = len(items)
	}
	if cols < 1 {
		cols = 1
	}
	// 每项渲染文本固定为「键 + 1 空格 + 说明」。
	cellText := make([]string, len(items))
	colW := make([]int, cols)
	for i, it := range items {
		cellText[i] = it.key + " " + it.desc
		c := i % cols
		if cw := dispW(cellText[i]); cw > colW[c] {
			colW[c] = cw
		}
	}
	// 整块宽度 = 各列宽之和 + 列间距。
	blockW := gap * (cols - 1)
	for c := 0; c < cols; c++ {
		blockW += colW[c]
	}
	if blockW > w && !force {
		return nil, false // 装不下，交给调用方降列
	}

	padL := 0
	if w > blockW {
		padL = (w - blockW) / 2 // 整块居中
	}
	rows := (len(items) + cols - 1) / cols
	lines := make([]string, 0, rows)
	for r := 0; r < rows; r++ {
		start := r * cols
		rowCount := len(items) - start
		if rowCount > cols {
			rowCount = cols
		}
		lastCol := rowCount - 1 // 本行最后一列，其后无需再补列间距
		var b strings.Builder
		b.WriteString(strings.Repeat(" ", padL))
		for c := 0; c < rowCount; c++ {
			i := start + c
			b.WriteString(cellText[i])
			if c < lastCol {
				b.WriteString(strings.Repeat(" ", colW[c]-dispW(cellText[i])+gap))
			}
		}
		lines = append(lines, strings.TrimRight(b.String(), " "))
	}
	return lines, true
}

// viewEdit 渲染编辑维护视图（分层：目录树层 / 文件预览层，任一时刻只全屏显示一层）。
// 全程无 Unicode 框线、无缩进、齐头对齐、仿 nano 底部快捷键网格。
func (m *tuiModel) viewEdit(w, h int) string {
	if m.editLayer == editLayerPreview {
		return m.viewEditPreview(w, h)
	}
	return m.viewEditTree(w, h)
}

// editFrame 分层视图通用框架：标题行 + 主体(body) + 新鲜消息 + 仿 nano 底部提示栏。
// bodyH 为留给主体的行数；标题固定 1 行，提示栏按屏宽自动折行。
func (m *tuiModel) editFrame(w, h int, title string, body []string, layer int) string {
	tips := renderKeyBar(editTipItems(layer), w-2)
	msgH := 0
	if m.msgFresh() {
		msgH = 1
	}
	reserve := 1 + len(tips) + msgH // 标题 + 提示栏 + 消息
	bodyH := h - reserve
	if bodyH < 1 {
		bodyH = 1
	}

	var b strings.Builder
	// 标题行：整行宽度高亮，左侧 2 列缩进。
	b.WriteString("  " + lipgloss.NewStyle().Foreground(cFocus).Bold(true).Render(clipRunes(title, w-4)) + "\n")
	// 主体：不足 bodyH 用空行补齐，超出按 bodyH 截断（导航已保证选中行在窗口内）。
	for i := 0; i < bodyH; i++ {
		if i < len(body) {
			b.WriteString(body[i])
		}
		b.WriteString("\n")
	}
	// 新鲜消息。
	if msgH > 0 {
		col := cErr
		if m.msgOK {
			col = cOK
		}
		b.WriteString("  " + lipgloss.NewStyle().Foreground(col).Render("> "+clipRunes(m.msg, w-4)) + "\n")
	}
	// 仿 nano 底部提示栏：每行一组项，键宽对齐，绝不省略号截断。
	for _, line := range tips {
		b.WriteString(lipgloss.NewStyle().Foreground(cHelpColor()).Render(line) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// viewEditTree 第一层：全屏目录树，齐头对齐无缩进。
func (m *tuiModel) viewEditTree(w, h int) string {
	body := m.renderEditTree(w-2, maxInt(1, h-8))
	return m.editFrame(w, h, "编辑视图", splitLines(body), editLayerTree)
}

// viewEditPreview 第二层：全屏文件命令预览，一行一条命令。
func (m *tuiModel) viewEditPreview(w, h int) string {
	t := m.editCurTarget()
	name := firstNonEmpty(t.name, "文件")
	title := "预览  " + name + "  （" + itoa(len(m.editCmds)) + " 条命令）"
	body := m.renderEditCmdList(w-4, maxInt(1, h-8))
	// 命令行统一缩进 2 列，与标题齐头。
	lines := splitLines(body)
	for i, ln := range lines {
		lines[i] = "  " + ln
	}
	return m.editFrame(w, h, title, lines, editLayerPreview)
}

// renderEditTree 第一层全屏目录树：齐头对齐、无缩进、无 Unicode 框线。
// 只用源码风格 + / - / 空格三种标记；目录用 +/- 标记与加粗色区分、名字不加斜杠；计数右对齐成列。
func (m *tuiModel) renderEditTree(w, h int) string {
	if w < 4 || h < 1 {
		return ""
	}
	// 先算出名字列最大宽度，让右侧计数整列对齐（仿资源管理器的整齐感）。
	nameW := 0
	for _, r := range m.editRows {
		nw := dispW(r.name)
		if nw > nameW {
			nameW = nw
		}
	}
	// 布局：2 缩进 + 2 标记 + nameW 名字 + 空格 + 计数。
	markW := 2
	gap := 2
	countStart := 2 + markW + nameW + gap
	if countStart > w-4 {
		countStart = w - 4
	}
	nameColW := countStart - 2 - markW
	if nameColW < 4 {
		nameColW = 4
	}

	var b strings.Builder
	start := 0
	if m.editSel >= h {
		start = m.editSel - h + 1
	}
	end := start + h
	if end > len(m.editRows) {
		end = len(m.editRows)
	}
	for i := start; i < end; i++ {
		r := m.editRows[i]
		// 标记：根/目录用 +/-（有子项）、空格（无子项）；文件用空格。齐头，无缩进。
		mark := "  "
		var st lipgloss.Style
		name := r.name
		switch r.kind {
		case 0: // 库根
			if r.count > 0 {
				mark = "- "
				if !r.open {
					mark = "+ "
				}
			}
			st = lipgloss.NewStyle().Foreground(cDir).Bold(true)
		case 1: // 目录：按层级配色，展开后的子目录与一级目录一眼可辨（项目要求）
			if r.count > 0 {
				mark = "- "
				if !r.open {
					mark = "+ "
				}
			}
			if r.depth <= 0 {
				// 一级分类目录：亮绿青加粗
				st = lipgloss.NewStyle().Foreground(cDir).Bold(true)
			} else {
				// 二级及以下子目录：琥珀加粗，与一级目录明显区分
				st = lipgloss.NewStyle().Foreground(cWarn).Bold(true)
			}
		case 2: // 文件
			st = lipgloss.NewStyle().Foreground(cFile)
		}
		// 名字列（齐头，不缩进），超宽按显示宽度截断不切半个字。
		nameCell := padRight(clipRunes(name, nameColW), nameColW)
		// 计数：命令段数/子项数，右对齐到固定起始列。
		count := ""
		if r.count > 0 {
			count = itoa(r.count)
		}
		plain := "  " + mark + nameCell + "  " + count
		if i == m.editSel {
			padded := padRight(stripANSI(plain), w)
			b.WriteString(lipgloss.NewStyle().Foreground(cSelFg).Background(cSel).Bold(true).Render(padded) + "\n")
		} else {
			// 分段上色：标记+名字用 st，计数用 cDesc。
			colored := "  " + st.Render(mark+nameCell) + "  " +
				lipgloss.NewStyle().Foreground(cDesc).Render(count)
			b.WriteString(colored + "\n")
		}
	}
	if len(m.editRows) == 0 {
		b.WriteString(lipgloss.NewStyle().Foreground(cDesc).Render("  （库为空，按 Ctrl+N 建文件）"))
	}
	return strings.TrimRight(b.String(), "\n")
}

// renderEditCmdList 右侧命令列表：一条命令占一整行，完整显示；超长用 ←→ 横向滚动。
func (m *tuiModel) renderEditCmdList(w, h int) string {
	if w < 4 || h < 1 {
		return ""
	}
	t := m.editCurTarget()
	var b strings.Builder
	if t.kind != 2 {
		b.WriteString(lipgloss.NewStyle().Foreground(cDesc).Render("未选中文件。返回目录树（Esc），用 v 选中一个文件后进入预览。"))
		return strings.TrimRight(b.String(), "\n")
	}
	if len(m.editCmds) == 0 {
		b.WriteString(lipgloss.NewStyle().Foreground(cDir).Bold(true).Render("文件："+t.name) + "\n\n")
		b.WriteString(lipgloss.NewStyle().Foreground(cDesc).Render("（此文件暂无命令）") + "\n\n")
		b.WriteString(lipgloss.NewStyle().Foreground(cDesc).Render("按 a 追加第一条命令"))
		return strings.TrimRight(b.String(), "\n")
	}

	// 一条命令一行：序号 + 标签[|描述] + 命令体，完整拼在一行；超长由横向偏移裁窗口。
	lines := make([]string, 0, len(m.editCmds))
	for _, c := range m.editCmds {
		head := itoa(c.idx) + "  " + c.label
		if c.desc != "" {
			head += " | " + c.desc
		}
		row := head
		if c.body != "" {
			row += "  " + c.body
		}
		lines = append(lines, row)
	}

	// 纵向滚动窗口，保证选中命令可见（一行=一条命令，选中即整行）。
	start := 0
	if m.editCmdSel >= h {
		start = m.editCmdSel - h + 1
	}
	if m.editPreviewScrollV > 0 && m.editPreviewScrollV+h <= len(lines) {
		start = m.editPreviewScrollV
	}
	end := start + h
	if end > len(lines) {
		end = len(lines)
	}

	for i := start; i < end; i++ {
		line := lines[i]
		// 横向滚动：从偏移处截取一屏宽度（超长命令用 ←→ 滑动查看）。
		if w > 1 && dispW(line) > w {
			line = sliceByWidth(line, m.editPreviewScroll, w)
		}
		if i == m.editCmdSel && m.editLayer == editLayerPreview {
			padded := padRight(stripANSI(line), w)
			b.WriteString(lipgloss.NewStyle().Foreground(cSelFg).Background(cSel).Bold(true).Render(padded) + "\n")
		} else {
			b.WriteString(line + "\n")
		}
	}
	// 底部进度：行 x/y + 横向偏移提示。
	if len(lines) > h || m.editPreviewScroll > 0 {
		info := itoa(end) + "/" + itoa(len(lines)) + " 条"
		if m.editPreviewScroll > 0 {
			info += "  横向+" + itoa(m.editPreviewScroll)
		}
		tip := lipgloss.NewStyle().Foreground(cDesc).Render("  " + info)
		s := strings.TrimRight(b.String(), "\n")
		body := splitLines(s)
		if len(body) > 0 {
			body[len(body)-1] = clipRunes(tip, w)
		}
		return strings.Join(body, "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// sliceByWidth 按显示宽度从第 start 列截取 max 列（中文按 2 列，不切半个字）。
func sliceByWidth(s string, start, max int) string {
	if start <= 0 && dispW(s) <= max {
		return s
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := runewidth.RuneWidth(r)
		if w+rw <= start {
			w += rw
			continue
		}
		if w-start+rw > max {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	return b.String()
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// editHelpText 编辑视图帮助（可滚动覆盖层显示）。分层结构，1~2 行说清，无废话。
func editHelpText() string {
	return strings.Join([]string{
		"编辑视图  只维护目录/文件/命令，不执行",
		"分两层：第一层目录树，第二层文件预览（选中文件按 v 进入）",
		"",
		"通用",
		"  Ctrl+B      预览层→返回目录树；目录树→返回执行视图",
		"  Ctrl+Q      退出   F1 本帮助",
		"",
		"第一层 · 目录树（齐头对齐，无缩进）",
		"  ↑↓ / j k    选目录或文件",
		"  h / ←       折叠目录     l / → 展开目录",
		"  Enter       目录展开/折叠；文件用内置 nano 全屏编辑",
		"  v / Ctrl+P  进入选中文件的全屏预览层",
		"  Ctrl+A      在选中目录下新建子目录（根目录=建一级目录）",
		"  Ctrl+N      在当前目录新建命令文件并打开编辑器",
		"  Ctrl+R      重命名选中的目录/文件",
		"  Ctrl+D      删除选中的目录/文件（y 确认）",
		"",
		"第二层 · 文件预览（一行一条命令）",
		"  ↑↓          选命令",
		"  a / Ctrl+A  在文件末尾追加一条命令",
		"  d / Ctrl+D  删除选中命令（y 确认）",
		"  e / Ctrl+E  修改选中命令",
		"  ← / →       横向滚动查看超长命令",
		"  Esc         返回目录树层",
		"",
		"编辑文件",
		"  目录树选中文件 Enter → nano 打开，Ctrl+O 保存，Ctrl+X 退出回面板",
		"  Tab          在非编辑态用于焦点占位（分层后由 v 进入预览）",
	}, "\n")
}
