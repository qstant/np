package cli

// editview_keys.go —— 编辑维护视图的按键分发（工作区 wsEdit，浏览态）。
// 覆盖层（phPrompt 输入 / phConfirm 确认 / phOutput 提示）由 tui.go 共用逻辑处理，
// 这里只处理树导航、焦点切换、文件编辑、目录/文件/命令的增删改。
//
// 分层交互（手机窄屏友好，全程无 Unicode 框线、无缩进）：
//
//	第一层 目录树（editLayerTree）：
//	  ↑↓/j k 选   h/← 折叠   l/→ 展开   Enter 用内置 nano 编辑文件
//	  v / Ctrl+P 进入选中文件的全屏预览层
//	  Ctrl+A 建目录 Ctrl+N 建文件 Ctrl+R 改名 Ctrl+D 删除
//	  Ctrl+B 返回执行视图 Ctrl+Q 退出 F1 帮助
//	第二层 文件预览（editLayerPreview，一行一条命令）：
//	  ↑↓ 选命令   a/^A 追加   d/^D 删除   e/^E 修改   ←→ 横向看长命令
//	  Esc / Ctrl+B 返回目录树层
//
// 全部用 Ctrl 键 + 方向键 + 单字母（物理键盘/手机软键盘都能用，不依赖 Alt/Esc/PgUp 物理键）。

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"np/internal/fsops"
)

// handleEditKey 编辑视图浏览态按键（按分层分发）。
func (m *tuiModel) handleEditKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	// F1 帮助（编辑视图专属帮助文本）。
	if k.Type == tea.KeyF1 {
		m.showOutput("编辑视图帮助", editHelpText())
		return m, nil
	}
	// Ctrl+B：预览层→返回目录树层；目录树层→返回执行视图。
	if isNavKey(k, tea.KeyCtrlB) {
		if m.editLayer == editLayerPreview {
			m.leaveEditPreview()
			return m, nil
		}
		m.leaveEditView()
		return m, nil
	}

	// 分层分发：预览层按键与目录树层按键完全独立。
	if m.editLayer == editLayerPreview {
		return m.handleEditPreviewKey(k)
	}
	return m.handleEditTreeKey(k)
}

// handleEditTreeKey 左栏目录树按键（照源码支持 hjkl 别名：h 折叠 / l 展开 / j 下 / k 上）。
func (m *tuiModel) handleEditTreeKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	// 单字母别名：j下 k上 h折叠 l展开（与方向键完全等价，适应不同键盘场景）。
	switch k.String() {
	case "j":
		k.Type = tea.KeyDown
	case "k":
		k.Type = tea.KeyUp
	case "h":
		k.Type = tea.KeyLeft
	case "l":
		k.Type = tea.KeyRight
	}
	switch k.Type {
	case tea.KeyUp:
		if m.editSel > 0 {
			m.editSel--
			m.editPreviewScroll = 0
			m.editPreviewScrollV = 0
			m.buildEditCmds()
		}
		return m, nil
	case tea.KeyDown:
		if m.editSel < len(m.editRows)-1 {
			m.editSel++
			m.editPreviewScroll = 0
			m.editPreviewScrollV = 0
			m.buildEditCmds()
		}
		return m, nil
	case tea.KeyLeft:
		m.editCollapseOrUp()
		m.editPreviewScroll = 0
		m.editPreviewScrollV = 0
		m.buildEditCmds()
		return m, nil
	case tea.KeyRight:
		m.editExpandCur()
		m.editPreviewScroll = 0
		m.editPreviewScrollV = 0
		m.buildEditCmds()
		return m, nil
	case tea.KeyEnter:
		t := m.editCurTarget()
		if t.kind == 2 {
			return m.editNano(t)
		}
		// 目录/根：切换展开。
		m.editToggleCur()
		m.editPreviewScroll = 0
		m.editPreviewScrollV = 0
		m.buildEditCmds()
		return m, nil
	case tea.KeyCtrlP: // 进入选中文件的全屏预览层。
		m.enterEditPreview()
		return m, nil
	case tea.KeyCtrlU:
		if m.editPreviewScrollV > 0 {
			m.editPreviewScrollV--
		}
		return m, nil
	case tea.KeyCtrlF:
		m.editPreviewScrollV++
		return m, nil
	}

	// 单字母 v：进入选中文件的全屏预览层（与 Ctrl+P 等价）。
	if k.Type == tea.KeyRunes && strings.ToLower(k.String()) == "v" {
		m.enterEditPreview()
		return m, nil
	}

	// 目录树维护快捷键（Ctrl+A 建目录 / Ctrl+N 建文件 / Ctrl+R 改名 / Ctrl+D 删除）。
	switch k.Type {
	case tea.KeyCtrlA:
		m.editNewDir()
	case tea.KeyCtrlN:
		m.editNewFile()
	case tea.KeyCtrlR:
		m.editRename()
	case tea.KeyCtrlD:
		m.editDelete()
	}
	return m, nil
}

// handleEditPreviewKey 文件预览层按键：↑↓ 选命令；a/^A 追加 d/^D 删 e/^E 改；←→ 横向看长命令；
// Esc / Ctrl+B 返回目录树层。单字母 a/d/e 直接作用于选中命令，Ctrl 版等价。
func (m *tuiModel) handleEditPreviewKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Esc / Ctrl+B 返回目录树层（Ctrl+B 已在 handleEditKey 统一处理）。
	if k.Type == tea.KeyEsc {
		m.leaveEditPreview()
		return m, nil
	}
	switch k.Type {
	case tea.KeyUp:
		if m.editCmdSel > 0 {
			m.editCmdSel--
			m.editPreviewScroll = 0 // 横向回到行首
		}
		return m, nil
	case tea.KeyDown:
		if m.editCmdSel < len(m.editCmds)-1 {
			m.editCmdSel++
			m.editPreviewScroll = 0
		}
		return m, nil
	case tea.KeyLeft:
		if m.editPreviewScroll > 0 {
			m.editPreviewScroll -= 4
			if m.editPreviewScroll < 0 {
				m.editPreviewScroll = 0
			}
		}
		return m, nil
	case tea.KeyRight:
		m.editPreviewScroll += 4
		return m, nil
	case tea.KeyCtrlU:
		if m.editPreviewScrollV > 0 {
			m.editPreviewScrollV--
		}
		return m, nil
	case tea.KeyCtrlF:
		m.editPreviewScrollV++
		return m, nil
	}
	// 单字母 a/d/e（bubbletea 归一为 KeyRunes）与 Ctrl+A/D/E 等价。
	if k.Type == tea.KeyRunes {
		switch strings.ToLower(k.String()) {
		case "a":
			return m.editCmdAdd(), nil
		case "d":
			return m.editCmdDelete(), nil
		case "e":
			return m.editCmdModify(), nil
		}
	}
	switch k.Type {
	case tea.KeyCtrlA:
		return m.editCmdAdd(), nil
	case tea.KeyCtrlE:
		return m.editCmdModify(), nil
	case tea.KeyCtrlD:
		return m.editCmdDelete(), nil
	}
	return m, nil
}

// ---- 目录树导航 ----

// editToggleCur 切换当前目录/根的展开状态。
func (m *tuiModel) editToggleCur() {
	t := m.editCurTarget()
	if t.kind == 2 {
		return
	}
	m.editExpand[t.rel] = !m.editExpand[t.rel]
	m.buildEditTree()
}

// editExpandCur 展开当前目录（若已展开则不动）。
func (m *tuiModel) editExpandCur() {
	t := m.editCurTarget()
	if t.kind == 2 {
		return
	}
	if !m.editExpand[t.rel] {
		m.editExpand[t.rel] = true
		m.buildEditTree()
	}
}

// editCollapseOrUp ←：当前目录已展开则折叠；否则光标跳到父目录/根行。
func (m *tuiModel) editCollapseOrUp() {
	if m.editSel < 0 || m.editSel >= len(m.editRows) {
		return
	}
	r := m.editRows[m.editSel]
	if r.kind != 2 && m.editExpand[r.rel] {
		m.editExpand[r.rel] = false
		m.buildEditTree()
		return
	}
	// 找父节点行：文件/子目录的 depth 比父大，向上找第一个 depth 更小且 kind!=2 的行。
	if r.depth <= 0 {
		return
	}
	for i := m.editSel - 1; i >= 0; i-- {
		pr := m.editRows[i]
		if pr.kind != 2 && pr.depth < r.depth {
			m.editSel = i
			return
		}
	}
	m.editSel = 0
}

// ---- 目录/文件维护 ----

// editNewDir 在当前目录（或根）下新建子目录（就地输入名）。
func (m *tuiModel) editNewDir() {
	t := m.editCurTarget()
	parent := m.d.Root
	var parentRel string
	if t.kind == 1 {
		parent = t.path
		parentRel = t.rel
	} else if t.kind == 2 {
		// 文件行：在其所在目录建同级子目录。
		parentRel = parentRelOf(t.rel)
		if parentRel != "" {
			parent = filepathJoinSlash(m.d.Root, parentRel)
		}
	}
	level := strings.Count(parentRel, "/")
	if parentRel != "" {
		level++ // 顶层=1
	}
	if level >= MaxDirLevel {
		m.setMsg("目录最多 "+itoa(MaxDirLevel)+" 级：此处不能再建子目录", false)
		return
	}
	m.startPrompt(promptStep{
		label: "新目录名称（回车确认，Esc 取消）", emptyOK: false,
		onDone: func(v string, canceled bool) {
			if canceled || strings.TrimSpace(v) == "" {
				return
			}
			if _, err := fsops.Mkdir(parent, v); err != nil {
				m.setMsg("新建目录失败: "+err.Error(), false)
				return
			}
			// 新目录默认展开，便于直接看见。
			newRel := v
			if parentRel != "" {
				newRel = parentRel + "/" + v
			}
			m.editExpand[newRel] = true
			m.reloadEdit("已新建目录: "+v, true)
		},
	})
}

// editNewFile 在当前目录（或根）下新建命令文件（就地输入名，建完自动用 nano 打开）。
func (m *tuiModel) editNewFile() {
	t := m.editCurTarget()
	dir := m.d.Root
	if t.kind == 1 {
		dir = t.path
	} else if t.kind == 2 {
		dir = filepathDir(t.path)
	}
	m.startPrompt(promptStep{
		label: "新文件名（回车确认并打开编辑器，Esc 取消）", emptyOK: false,
		onDone: func(v string, canceled bool) {
			if canceled || strings.TrimSpace(v) == "" {
				return
			}
			p, err := fsops.CreateCmdFile(dir, v)
			if err != nil {
				m.setMsg("新建文件失败: "+err.Error(), false)
				return
			}
			m.reloadEdit("已新建文件: "+filepathBase(p), true)
			// 建完立即用编辑器打开，直接写命令。
			cm, name, err := editorCommand(m.root, p)
			if err != nil {
				m.setMsg("已建文件，但编辑器不可用: "+err.Error(), false)
				return
			}
			nm := filepathBase(p)
			m.setMsg("新文件 "+nm+"（"+name+" 编辑，保存退出后回面板）", true)
			m.nextCmd = tea.ExecProcess(cm, func(runErr error) tea.Msg {
				return editDoneMsg{name: nm, err: runErr}
			})
		},
	})
}

// editRename 重命名选中的目录/文件（就地输入新名）。
func (m *tuiModel) editRename() {
	t := m.editCurTarget()
	if t.kind == 0 {
		m.setMsg("库根不可改名", false)
		return
	}
	m.startPrompt(promptStep{
		label: "新名称（回车确认，Esc 取消）", def: t.name, emptyOK: false,
		onDone: func(v string, canceled bool) {
			if canceled || strings.TrimSpace(v) == "" {
				return
			}
			if v == t.name {
				m.setMsg("名称未变，已保留: "+v, true)
				return
			}
			newPath, err := fsops.Rename(t.path, v)
			if err != nil {
				m.setMsg("重命名失败: "+err.Error(), false)
				return
			}
			// 迁移展开状态：目录的旧 rel → 新 rel；文件的 rel 也变。
			oldRel := t.rel
			newRel := replaceBase(oldRel, v)
			if t.kind == 1 {
				if open, ok := m.editExpand[oldRel]; ok {
					m.editExpand[newRel] = open
					delete(m.editExpand, oldRel)
				}
			}
			_ = newPath
			m.reloadEdit("已重命名为: "+v, true)
		},
	})
}

// editDelete 删除选中的目录/文件（需确认）。库根不可删。
func (m *tuiModel) editDelete() {
	t := m.editCurTarget()
	if t.kind == 0 {
		m.setMsg("库根不可删除", false)
		return
	}
	name := t.name
	m.needConfirm("删除「"+name+"」及其全部内容？", func(yes bool) {
		if !yes {
			m.setMsg("已取消", false)
			return
		}
		if err := fsops.Delete(t.path); err != nil {
			m.setMsg("删除失败: "+err.Error(), false)
			return
		}
		delete(m.editExpand, t.rel)
		m.editCmdSel = 0
		m.reloadEdit("已删除: "+name, true)
	})
}

// ---- 命令增删改（右栏，作用于选中文件）----

// editCmdFile 返回右栏命令操作的目标文件路径（树光标须选中文件）。
func (m *tuiModel) editCmdFile() (string, bool) {
	t := m.editCurTarget()
	if t.kind != 2 {
		m.setMsg("请先在左栏选中一个命令文件", false)
		return "", false
	}
	return t.path, true
}

// editCmdAdd 在选中文件末尾新增一条命令（标签/描述/命令体三步输入）。
func (m *tuiModel) editCmdAdd() *tuiModel {
	path, ok := m.editCmdFile()
	if !ok {
		return m
	}
	label, desc, body := "", "", ""
	m.startPrompt(
		promptStep{label: "新命令标签", emptyOK: false, onDone: func(v string, c bool) {
			if !c {
				label = strings.TrimSpace(v)
			}
		}},
		promptStep{label: "描述", emptyOK: true, onDone: func(v string, c bool) {
			if !c {
				desc = strings.TrimSpace(v)
			}
		}},
		promptStep{label: "命令体（\\n = 换行，回车保留）", emptyOK: false, onDone: func(v string, c bool) {
			if c {
				return
			}
			body = strings.ReplaceAll(v, "\\n", "\n")
			if strings.TrimSpace(body) == "" {
				m.setMsg("命令体为空，已取消", false)
				return
			}
			if _, err := fsops.AppendSegment(path, label, desc, strings.Split(body, "\n")); err != nil {
				m.setMsg("新增命令失败: "+err.Error(), false)
				return
			}
			m.reloadEdit("已新增命令: "+firstNonEmpty(label, "(未命名)"), true)
			if len(m.editCmds) > 0 {
				m.editCmdSel = len(m.editCmds) - 1 // 光标落到新命令
			}
		}},
	)
	return m
}

// editCmdModify 修改选中命令（标签/描述/命令体三步输入，写回该文件段）。
func (m *tuiModel) editCmdModify() *tuiModel {
	path, ok := m.editCmdFile()
	if !ok {
		return m
	}
	row, ok := m.editCurCmd()
	if !ok {
		m.setMsg("右栏暂无命令可选", false)
		return m
	}
	label, desc := row.label, row.desc
	// 命令体还原：显示时把换行替换成 ⏎，编辑时换回 \n。
	body := strings.ReplaceAll(row.body, " ⏎ ", "\n")
	m.startPrompt(
		promptStep{label: "标签（回车保留 " + label + "）", emptyOK: true, def: label, onDone: func(v string, c bool) {
			if !c && v != "" {
				label = strings.TrimSpace(v)
			}
		}},
		promptStep{label: "描述（回车保留）", emptyOK: true, def: desc, onDone: func(v string, c bool) {
			if !c {
				desc = strings.TrimSpace(v)
			}
		}},
		promptStep{label: "命令体（\\n = 换行，回车保留）", emptyOK: true, def: body, onDone: func(v string, c bool) {
			if c {
				return
			}
			if strings.TrimSpace(v) != "" {
				body = strings.ReplaceAll(v, "\\n", "\n")
			}
			if err := fsops.ReplaceSegment(path, row.segIdx, label, desc, strings.Split(body, "\n")); err != nil {
				m.setMsg("修改命令失败: "+err.Error(), false)
				return
			}
			m.reloadEdit("已修改命令: "+firstNonEmpty(label, "(未命名)"), true)
		}},
	)
	return m
}

// editCmdDelete 删除选中命令（需确认）。
func (m *tuiModel) editCmdDelete() *tuiModel {
	path, ok := m.editCmdFile()
	if !ok {
		return m
	}
	row, ok := m.editCurCmd()
	if !ok {
		m.setMsg("右栏暂无命令可选", false)
		return m
	}
	name := firstNonEmpty(row.label, "(未命名)")
	m.needConfirm("删除命令「"+name+"」？", func(yes bool) {
		if !yes {
			m.setMsg("已取消", false)
			return
		}
		if err := fsops.DeleteSegment(path, row.segIdx); err != nil {
			m.setMsg("删除命令失败: "+err.Error(), false)
			return
		}
		if m.editCmdSel >= len(m.editCmds)-1 && m.editCmdSel > 0 {
			m.editCmdSel--
		}
		m.reloadEdit("已删除命令: "+name, true)
	})
	return m
}

// ---- 小工具（避免引入额外 import 冲突）----

func parentRelOf(rel string) string {
	for i := len(rel) - 1; i >= 0; i-- {
		if rel[i] == '/' {
			return rel[:i]
		}
	}
	return ""
}

func replaceBase(rel, newBase string) string {
	p := parentRelOf(rel)
	if p == "" {
		return newBase
	}
	return p + "/" + newBase
}

func filepathDir(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' || p[i] == '\\' {
			return p[:i]
		}
	}
	return "."
}

func filepathBase(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' || p[i] == '\\' {
			return p[i+1:]
		}
	}
	return p
}

func filepathJoinSlash(root, rel string) string {
	return root + "/" + rel
}
