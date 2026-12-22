package cli

// editview.go —— 编辑维护视图（第二工作区，终端敲 ne 进入）。
//
// 与执行视图（n/p/np：只搜索+执行）彻底分离：本视图只做"目录/文件/命令"的维护管理，
// 不执行任何命令。无搜索框、无底部命令详情显示区。
//
// 布局（分层，手机窄屏友好；全程无 Unicode 框线、无缩进、无乱码符号）：
//
//   第一层 · 目录树（全屏，齐头对齐）
//     + 全部命令
//     - 01-系统信息
//     + 系统概览.md
//     + 02-网络服务
//     ...
//     ↑↓ 选  h/l 折叠展开  v 预览选中文件  Enter nano 编辑
//     Ctrl+A 建目录  Ctrl+N 建文件  Ctrl+R 改名  Ctrl+D 删除
//     Ctrl+B 返回执行  Ctrl+Q 退出  F1 帮助
//
//   第二层 · 文件预览（选中文件按 v 进入，全屏一行一条命令）
//     预览  cpu.md  （5 条命令）
//       1 查内核 | 版本  uname -r
//       2 查端口 | 监听  ss -ltnp
//     ↑↓ 选  a 追加  d 删除  e 修改  ←→ 看长命令
//     Esc/Ctrl+B 返回目录树  Ctrl+Q 退出  F1 帮助
//
// 符号只用源码风格 + / - / 空格，绝不出现三角/菱形等手机会显示成 ?? 的字符。
//
// 命令行入口：ne（或 np ne）。执行视图不提供任何编辑入口。

import (
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"np/internal/model"
)

// workspace 当前工作区。
type workspace int

const (
	wsExec workspace = iota // 执行视图：搜索 + 执行（n/p/np）
	wsEdit                  // 编辑维护视图：目录树 + 命令列表（ne）
)

// 编辑视图左右栏焦点（与分层一一对应：树层=0，预览层=1）。
const (
	editFocusTree = 0 // 目录树层（全屏）
	editFocusCmd  = 1 // 文件预览层（全屏，一行一条）
)

// 编辑视图分层：第一层纯目录树全屏；第二层选中文件的命令全屏预览。
const (
	editLayerTree    = 0 // 目录树层
	editLayerPreview = 1 // 文件预览层
)

// editTreeRow 左侧目录树的一行。
type editTreeRow struct {
	kind  int    // 0=根库(未分类) 1=目录 2=文件
	rel   string // 目录 rel（"" = 库根）；文件 rel（相对库根，斜杠分隔）
	name  string // 显示名
	depth int    // 缩进层级
	open  bool   // 是否展开（目录/根有效）
	count int    // 子项数量（文件数/命令段数）
}

// editTarget 树光标当前指向的操作对象。
type editTarget struct {
	kind int    // 0=根 1=目录 2=文件
	rel  string // 相对库根（"" = 库根）
	name string
	path string // 绝对路径
}

// editCmdRow 右侧命令列表的一行：一条命令占一整行（完整显示，横向滚动查看超长部分）。
type editCmdRow struct {
	segIdx int    // 文件内段序号（0 起）
	idx    int    // 显示序号（1 起）
	label  string // 标签
	desc   string // 描述
	body   string // 命令体（多行用空格连接；一行一条命令完整显示）
}

// editDoneMsg 内置 nano 编辑结束回到面板（供记录提示、刷新数据）。
type editDoneMsg struct {
	name string
	err  error
}

// buildEditTree 从 store 的 Category 树重建左侧目录树行。
// 展开状态保存在 m.editExpand（rel → bool）；默认全部折叠，只展开已点开的。
func (m *tuiModel) buildEditTree() {
	rows := make([]editTreeRow, 0, 32)
	// 根库（未分类 / 库根散装文件）：固定第一行。
	rootFiles := m.d.st.FilesIn("")
	rootOpen := m.editExpand[""]
	rows = append(rows, editTreeRow{kind: 0, rel: "", name: "全部命令", depth: 0, open: rootOpen, count: len(rootFiles)})
	if rootOpen {
		for _, f := range rootFiles {
			rows = append(rows, fileRow(f, 1))
		}
	}
	// 分类树：按名称排序，深度优先。
	var walk func(cats []*model.Category, depth int)
	walk = func(cats []*model.Category, depth int) {
		sorted := append([]*model.Category(nil), cats...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
		for _, c := range sorted {
			files := m.d.st.FilesIn(c.Rel)
			open := m.editExpand[c.Rel]
			rows = append(rows, editTreeRow{
				kind: 1, rel: c.Rel, name: c.Name, depth: depth,
				open: open, count: len(files) + len(c.Children),
			})
			if open {
				// 先列文件，再递归子目录（与源码树一致）。
				for _, f := range files {
					rows = append(rows, fileRow(f, depth+1))
				}
				walk(c.Children, depth+1)
			}
		}
	}
	walk(m.d.st.Cats, 0)
	m.editRows = rows
	if m.editSel >= len(m.editRows) {
		m.editSel = len(m.editRows) - 1
	}
	if m.editSel < 0 {
		m.editSel = 0
	}
}

// fileRow 把一个命令文件转成树行。
func fileRow(f *model.File, depth int) editTreeRow {
	return editTreeRow{
		kind: 2, rel: f.Rel, name: f.Name, depth: depth,
		count: f.Segs,
	}
}

// editCurTarget 返回树光标当前指向的操作对象。
func (m *tuiModel) editCurTarget() editTarget {
	if m.editSel < 0 || m.editSel >= len(m.editRows) {
		return editTarget{kind: 0, rel: "", path: m.d.Root}
	}
	r := m.editRows[m.editSel]
	abs := m.d.Root
	if r.rel != "" {
		abs = filepath.Join(m.d.Root, filepath.FromSlash(r.rel))
	}
	return editTarget{kind: r.kind, rel: r.rel, name: r.name, path: abs}
}

// buildEditCmds 从树光标选中的文件重建右侧命令列表（按段序号排序）。
// 选中的不是文件（目录/根）时列表为空。
func (m *tuiModel) buildEditCmds() {
	t := m.editCurTarget()
	if t.kind != 2 {
		m.editCmds = nil
		m.editCmdSel = 0
		return
	}
	cs := append([]model.Command(nil), m.d.st.ByFile(t.rel)...)
	sort.SliceStable(cs, func(i, j int) bool { return cs[i].SegIdx < cs[j].SegIdx })
	rows := make([]editCmdRow, 0, len(cs))
	for _, c := range cs {
		label, _ := splitTagDesc(c)
		// 命令体多行合并为一行（用空格），保证"一条命令一行"完整显示。
		body := strings.Join(strings.Fields(c.Body), " ")
		rows = append(rows, editCmdRow{
			segIdx: c.SegIdx, idx: len(rows) + 1,
			label: label, desc: strings.TrimSpace(c.Desc), body: body,
		})
	}
	m.editCmds = rows
	if m.editCmdSel >= len(rows) {
		m.editCmdSel = len(rows) - 1
	}
	if m.editCmdSel < 0 {
		m.editCmdSel = 0
	}
}

// editCurCmd 返回预览层命令列表当前选中的命令。
func (m *tuiModel) editCurCmd() (editCmdRow, bool) {
	if m.editLayer != editLayerPreview {
		return editCmdRow{}, false
	}
	if m.editCmdSel < 0 || m.editCmdSel >= len(m.editCmds) {
		return editCmdRow{}, false
	}
	return m.editCmds[m.editCmdSel], true
}

// enterEditPreview 从目录树层进入选中文件的全屏预览层（v / Ctrl+P）。
// 只有选中文件才进得去；选中的是目录/根则给提示。
func (m *tuiModel) enterEditPreview() {
	t := m.editCurTarget()
	if t.kind != 2 {
		m.setMsg("请先用 ↑↓ 选中一个命令文件，再按 v 预览", false)
		return
	}
	m.buildEditCmds()
	m.editLayer = editLayerPreview
	m.editCmdSel = 0
	m.editPreviewScroll = 0
	m.editPreviewScrollV = 0
	m.setMsg("预览 "+t.name+" · Esc 返回", true)
}

// leaveEditPreview 从预览层返回目录树层（Esc / Ctrl+B）。
func (m *tuiModel) leaveEditPreview() {
	m.editLayer = editLayerTree
	m.editPreviewScroll = 0
	m.editPreviewScrollV = 0
}

// firstNonEmpty 返回第一个非空串。
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return v
		}
	}
	return ""
}

// enterEditView 切换进编辑维护视图（终端 ne 入口）。
func (m *tuiModel) enterEditView() {
	m.ws = wsEdit
	m.ph = phBrowse
	if m.editExpand == nil {
		m.editExpand = map[string]bool{}
	}
	// 默认展开所有一级目录，让用户一进来就看见结构。
	for _, c := range m.d.st.Cats {
		if _, ok := m.editExpand[c.Rel]; !ok {
			m.editExpand[c.Rel] = true
		}
	}
	m.editExpand[""] = true
	m.editSel = 0
	m.editFocus = editFocusTree
	m.editLayer = editLayerTree
	m.buildEditTree()
	m.buildEditCmds()
	m.setMsg("编辑视图就绪 · v 预览文件", true)
}

// leaveEditView 返回执行视图。
func (m *tuiModel) leaveEditView() {
	m.ws = wsExec
	m.ph = phBrowse
	m.backToBrowse()
	m.setMsg("已返回执行视图", true)
}

// reloadEdit 维护操作后重载数据并重建树，保持光标位置。
func (m *tuiModel) reloadEdit(msg string, ok bool) {
	sel := m.editSel
	cmdSel := m.editCmdSel
	_ = m.d.Reload()
	if m.editExpand == nil {
		m.editExpand = map[string]bool{}
	}
	m.buildEditTree()
	if sel >= 0 && sel < len(m.editRows) {
		m.editSel = sel
	}
	m.buildEditCmds()
	if cmdSel >= 0 && cmdSel < len(m.editCmds) {
		m.editCmdSel = cmdSel
	}
	if msg != "" {
		m.setMsg(msg, ok)
	}
}

// editNano 用内置 nano 全屏编辑目标文件（tea.ExecProcess 让出终端，退出后回面板）。
func (m *tuiModel) editNano(t editTarget) (tea.Model, tea.Cmd) {
	if t.kind != 2 {
		m.setMsg("请先选中一个文件（↑↓ 移动，展开目录）", false)
		return m, nil
	}
	c, name, err := editorCommand(m.root, t.path)
	if err != nil {
		m.setMsg("编辑器不可用: "+err.Error(), false)
		return m, nil
	}
	m.setMsg("打开文件: "+t.name+"（"+name+" 编辑，保存退出后回面板）", true)
	nm := t.name
	return m, tea.ExecProcess(c, func(runErr error) tea.Msg {
		return editDoneMsg{name: nm, err: runErr}
	})
}

// handleEditDone 编辑结束后刷新树与命令列表（nano 保存可能改了命令内容）。
func (m *tuiModel) handleEditDone(msg editDoneMsg) (tea.Model, tea.Cmd) {
	m.reloadEdit("", false)
	if msg.err != nil {
		m.setMsg("编辑退出异常: "+msg.err.Error(), false)
	} else {
		m.setMsg("已编辑: "+msg.name+"（内容已更新）", true)
	}
	return m, nil
}

// msgFresh 判断底部临时消息是否仍在展示期。
func (m *tuiModel) msgFresh() bool {
	return m.msg != "" && time.Since(m.msgTime) < 4*time.Second
}
