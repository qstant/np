package cli

// tui.go —— bubbletea TUI 界面层（顶部 pick 圆角搜索框 + 一级目录 + 命令详情）。
//
// 布局（自顶向下，顶部无标题废话）：
//   ╭────────────────────────────────────────╮
//   │ [常亮光标搜索框]                        │  ← 圆角搜索框（RoundedBorder）
//   ╰────────────────────────────────────────╯
//     01-系统信息                12 条 · 3 子目录   ← 搜索框下方：一级目录（文件夹名）
//       02-CPU与内存                8 条
//       全部命令（跨目录）          1408 条
//   ──────────────────────────────────────────
//   位置: 根/01-系统信息 │ 查看内核版本: 显示内核版本信息  ← 底部：选中项详情（命令则显示详情）
//   $ uname -r                                       ← 命令原文
//   ↑↓ 选 · Enter 进入/执行 · / 操作 · Esc 返回 · 更多 p --help  ← 快捷键（一行，最多两行）
//
// 交互：打开即显示一级目录；选中目录 Enter 进子目录，选中命令 Enter 执行/打印；
//   打字即搜（列表换成搜索结果）；输入 / 弹出斜杠命令清单（无序号）↑↓ 选 Enter 执行；
//   Esc 返回上一级（根则退出）；Ctrl+Q 退出（唯一退出快捷键）。更多说明见 p --help。
//   选中命令后退出 TUI，把命令交回终端接管执行/打印（源码 shell 集成思路）。

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"np/internal/execx"
	"np/internal/fsops"
	"np/internal/logging"
	"np/internal/param"
)

// phase 当前交互态。
type phase int

const (
	phBrowse  phase = iota // 正常浏览/搜索
	phPrompt               // 逐个输入框（建名/填参/编辑命令）
	phConfirm              // 是/否确认
	phOutput               // 打印/提示结果覆盖层（含 Ctrl+L 执行结果），可滚动，Esc/Ctrl+Q 返回
	phRename               // 就地重命名：在选中目录行内编辑名称（无弹窗）
)

// promptStep 一个输入步骤。
type promptStep struct {
	label   string
	def     string
	emptyOK bool               // true=空值可直接提交；false=空值视为取消
	onDone  func(string, bool) // (值, 是否取消)
}

// captureDoneMsg 捕获执行（np 模式）结束后由 ExecProcess 回调送回，
// 用于在执行完回到面板后提示结果、记录日志。命令输出本身已由终端直接显示。
type captureDoneMsg struct {
	label, command string
	exitCode       int
	cost           time.Duration
	output         string
	runErr         error
}

// row 中间列表的一行。
type row struct {
	num   string // "[d1]" / "[1]"
	mark  string // "〔目〕" "〔全〕" "〈参〉"
	title string
	sub   string
	kind  string // "dir" | "all" | "cmd"
	ref   int    // 索引：dir/all → entries 下标；cmd → cur 下标
}

// tuiModel 会话状态。
type tuiModel struct {
	d       *Data
	mode    Mode
	root    string
	logger  *logging.Logger
	curRel  string // 当前目录 rel，"" = 根
	showAll bool   // 是否在全库入口（看全部命令）

	view View // 当前列表视图：目录 / 命令 / 搜索结果

	cur        []CmdItem // 命令列表（搜索结果 / 当前目录直属 / 全库）
	curLabel   string
	entries    []DirEntry // 目录浏览条目（当前目录的子目录，可能经过目录名过滤）
	entriesAll []DirEntry // 目录浏览条目原始表（未过滤），目录层检索时从这里筛
	dirQuery   string     // 目录层的名称过滤词

	search       textinput.Model // 顶部搜索框
	sel          int             // 当前选中行（0 起）；斜杠清单态下为清单项索引
	objSel       int             // 斜杠命令的操作对象索引（进入斜杠前的选中项，不受清单选择影响）
	detailScroll int             // 详情框滚动偏移（行）
	ph           phase

	renamingPath string          // 就地重命名目标目录绝对路径（非空=重命名态）
	renameInput  textinput.Model // 行内重命名输入框

	prompts   []promptStep // 输入步骤队列
	confirmQ  string
	confirmFn func(bool)

	msg     string
	msgTime time.Time
	msgOK   bool

	width, height int
	quitting      bool

	outputTitle  string
	outputBody   string
	outputScroll int  // 结果/帮助覆盖层的滚动偏移（行）
	outputIsLog  bool // 当前覆盖层是否为执行结果（Ctrl+L），决定 ←/→ 可切日期

	logDays   []string // 有日志的日期（倒序，最新在前）
	logCursor int      // 当前查看结果的日期索引（0=最新）

	// 编辑维护视图（另一工作区）：左侧可折叠目录树 + 右侧文件命令预览 + 内置 nano 编辑。
	ws                 workspace       // 当前工作区：执行视图 / 编辑维护视图
	editRows           []editTreeRow   // 左侧目录树行（构建后缓存）
	editSel            int             // 树光标
	editExpand         map[string]bool // 目录展开状态（rel → 是否展开）
	editPreviewScroll  int             // 右侧命令列表横向滚动偏移（超长命令用 ←→ 查看）
	editPreviewScrollV int             // 右侧命令列表纵向滚动偏移
	editTarget         editTarget      // 新建/重命名/删除的操作目标（来自树光标）
	editFocus          int             // 编辑视图焦点：0=目录树层 1=文件预览层（与 editLayer 同步）
	editLayer          int             // 编辑视图分层：0=目录树层（全屏） 1=文件预览层（全屏，一行一条）
	editCmds           []editCmdRow    // 预览层：当前选中文件的命令列表
	editCmdSel         int             // 预览层命令列表选中项

	nextCmd tea.Cmd // 延迟到事件循环出口返回（退出 TUI 用）

	handoff *Handoff // TUI 退出后交给终端执行的命令（选中命令回车后填充）
}

// RunTUI 启动 bubbletea TUI。seed 为命令行直接带入的搜索词。
// 返回选中命令（handoff）：TUI 退出后由终端接管执行/打印。
func RunTUI(root string, mode Mode, seed string) (*Handoff, error) {
	initTheme() // 检测色深，加载高端/8色安全配色
	d, err := LoadData(root)
	if err != nil {
		return nil, err
	}
	ti := textinput.New()
	ti.Prompt = ""
	ti.Placeholder = "输入关键词搜索命令 / 斜杠命令"
	ti.CharLimit = 160
	ti.Width = 60
	ti.Focus()

	m := &tuiModel{
		d: d, mode: mode, root: root,
		logger: logging.New(root + "/logs"),
		search: ti,
	}
	m.syncEntries()       // 默认展示根目录的一级分类（文件夹名）
	m.view = ViewCategory // 初始视图 = 目录浏览
	if mode == ModeEdit {
		// ne：直接进入编辑维护视图。
		m.enterEditView()
	} else if strings.TrimSpace(seed) != "" {
		m.search.SetValue(seed)
		m.doSearch(seed)
	}
	p := tea.NewProgram(m, tea.WithAltScreen())
	fm, err := p.Run()
	if err != nil {
		return nil, err
	}
	if tm, ok := fm.(*tuiModel); ok {
		return tm.handoff, nil
	}
	return nil, nil
}

func modeName(mode Mode) string {
	switch mode {
	case ModePrint:
		return "打印模式 [p]"
	case ModeCapture:
		return "捕获执行模式 [np] · 执行完回面板可连续执行"
	default:
		return "执行模式 [n]"
	}
}

// syncEntries 刷新分类区 = 当前目录的子目录（根第一行带「全部命令」入口）。
// 同时保存未过滤原始表，供目录层名称检索使用。
func (m *tuiModel) syncEntries() {
	m.entriesAll = m.d.dirEntries(m.curRel)
	m.entries = m.entriesAll
	m.dirQuery = ""
}

// initRenameInput 准备行内重命名输入框（照源码 inline.go：无边框、光标反色、名字原地可编辑）。
func (m *tuiModel) initRenameInput(name string) {
	ti := textinput.New()
	ti.Prompt = ""
	ti.SetValue(name)
	ti.CharLimit = 120
	ti.CursorEnd()
	ti.Focus()
	// 源码 setupInput：光标反色加粗、不闪烁；就地编辑时名字那行直接变输入框。
	ti.Cursor.Style = lipgloss.NewStyle().Reverse(true).Bold(true)
	ti.Cursor.Blink = false
	m.renameInput = ti
}

// Init 让搜索框光标开始闪烁。
func (m *tuiModel) Init() tea.Cmd { return textinput.Blink }

// doDirFilter 目录层检索：只按目录分类名称过滤，不动视图、不检索命令。
// 过滤结果缓存到 m.entries（原始子目录表另存 m.entriesAll），选中归零。
func (m *tuiModel) doDirFilter(q string) {
	m.entries = m.d.FilterDirs(q, m.entriesAll)
	m.dirQuery = q
	m.sel = 0
	if len(m.entries) == 0 {
		m.setMsg("无匹配的分类名称", false)
	}
}

// doSearch 命令检索：按当前所在层限定范围。
//   - 「全部命令」层（showAll 或根目录）：检索全库
//   - 进入某分类目录后：只检索该目录子树内的命令，绝不跨到其它分类
func (m *tuiModel) doSearch(q string) {
	rel := ""
	if !m.showAll {
		rel = m.curRel
	}
	m.cur = m.d.SearchInScope(q, rel)
	if m.showAll || m.curRel == "" {
		m.curLabel = fmt.Sprintf("「%s」命中 %d 条（全部命令）", q, len(m.cur))
	} else {
		m.curLabel = fmt.Sprintf("「%s」命中 %d 条（%s 内）", q, len(m.cur), m.d.dirPath(m.curRel))
	}
	m.view = ViewSearch
	m.sel = 0
	if len(m.cur) == 0 {
		m.setMsg("「"+q+"」在本分类内无命中", false)
	}
}

// backToBrowse 退出搜索/全库态，回到当前目录的浏览视图。
// 叶子目录（无子目录且有直属命令）显示命令，否则显示子目录。
func (m *tuiModel) backToBrowse() {
	m.showAll = false
	m.syncEntries()
	if len(m.entries) > 0 {
		m.view = ViewCategory
	} else {
		m.view = ViewCommand
		if node := m.d.dirs[m.curRel]; node != nil {
			m.cur = node.Cmds
		} else {
			m.cur = nil
		}
		if m.cur == nil {
			m.cur = []CmdItem{}
		}
		m.curLabel = m.d.dirPath(m.curRel)
	}
	m.sel = 0
}

// setMsg 设置底部临时消息。
func (m *tuiModel) setMsg(s string, ok bool) {
	m.msg, m.msgOK, m.msgTime = s, ok, time.Now()
}

// slashEntry 斜杠命令清单的一项。op=执行的命令；tpl==op 时选中即执行，
// 否则把 tpl 填回搜索框供继续输入参数（避免 /d 直接删当前目录等危险操作）。
type slashEntry struct {
	op   string
	desc string
	tpl  string
}

// slashDirEntries 目录层斜杠命令：执行视图只做检索/导航，维护全部在 ne 编辑视图。
// 执行视图（n/np/p）不出现任何编辑类斜杠命令，连进入编辑视图的入口也只在 ne。
var slashDirEntries = []slashEntry{
	{op: "/h", desc: "帮助", tpl: "/h"},
	{op: "/q", desc: "退出", tpl: "/q"},
}

// slashAllEntries 「全部命令」层斜杠命令：执行视图不提供增删改（全部在 ne）。
var slashAllEntries = []slashEntry{
	{op: "/h", desc: "帮助", tpl: "/h"},
	{op: "/q", desc: "退出", tpl: "/q"},
}

// slashCmdEntries 命令层斜杠命令：执行视图只读执行，维护已全部移至 ne。
var slashCmdEntries = []slashEntry{
	{op: "/cp", desc: "复制选中命令到剪贴板", tpl: "/cp"},
	{op: "/h", desc: "帮助", tpl: "/h"},
	{op: "/q", desc: "退出", tpl: "/q"},
}

// slashObjIndex 斜杠命令的操作对象索引：一律用 objSel。
// objSel 在进入斜杠态（输入 /）或快捷键触发时已锁定为当时的选中项，
// 不受清单上下选择、也不受执行前清空搜索框的影响。
// 非斜杠执行场景（objSel 越界）回退到 sel。
func (m *tuiModel) slashObjIndex() int {
	if m.objSel >= 0 && m.objSel < len(m.entries) {
		return m.objSel
	}
	return m.sel
}

// selectedIsAll 判断目录层斜杠操作对象是否为「全部命令」入口。
func (m *tuiModel) selectedIsAll() bool {
	if m.view != ViewCategory {
		return false
	}
	idx := m.slashObjIndex()
	if idx < 0 || idx >= len(m.entries) {
		return false
	}
	return m.entries[idx].Global
}

// slashEntriesFor 按当前视图与选中对象返回斜杠命令清单。
// 目录层选中「全部命令」→ 只有 /a /d /h /q；选中普通目录 → 目录操作；命令层 → 命令操作。
func (m *tuiModel) slashEntriesFor() []slashEntry {
	if m.view == ViewCategory {
		if m.selectedIsAll() {
			return slashAllEntries
		}
		return slashDirEntries
	}
	return slashCmdEntries
}

// slashMode 判定搜索框当前处于斜杠清单模式还是参数输入模式。
// 值以 / 开头且不含空格 → 清单（可上下选择）；含空格 → 正在输入参数。
func (m *tuiModel) slashMode() (listMode, paramMode bool) {
	raw := m.search.Value()
	if !strings.HasPrefix(raw, "/") {
		return false, false
	}
	if strings.ContainsAny(raw, " \t") {
		return false, true
	}
	return true, false
}

// rows 构造列表行，按当前视图分层：
//   - 斜杠清单模式：展示 slashEntries（无序号）；
//   - ViewCategory：当前目录的子目录（文件夹名）；
//   - ViewCommand / ViewSearch：命令列表，选中可 Enter 执行/打印。
func (m *tuiModel) rows() []row {
	listMode, _ := m.slashMode()
	if listMode {
		f := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(m.search.Value()), "/"))
		ses := m.slashEntriesFor()
		out := make([]row, 0, len(ses))
		for i, se := range ses {
			if f != "" && !strings.Contains(strings.ToLower(se.op), f) && !strings.Contains(se.desc, f) {
				continue
			}
			// 斜杠命令不标序号：num 留空。
			out = append(out, row{
				title: se.op, sub: se.desc, kind: "slash", ref: i,
			})
		}
		return out
	}
	// 目录浏览：一级/子目录（只显示分类名称，无图标/编号/计数）。
	if m.view == ViewCategory {
		out := make([]row, 0, len(m.entries))
		for i, e := range m.entries {
			kind := "dir"
			if e.Global {
				kind = "all"
			}
			out = append(out, row{title: e.Name, kind: kind, ref: i})
		}
		return out
	}
	// 命令列表：序号 + 标签 + 具体命令（描述在底部详情框完整显示）。
	out := make([]row, 0, len(m.cur))
	for i, it := range m.cur {
		cmdOne := strings.ReplaceAll(strings.TrimSpace(it.Command), "\n", " ⏎ ")
		if cmdOne == "" {
			cmdOne = "(仅说明，无命令体)"
		}
		out = append(out, row{
			num: fmt.Sprintf("%d", i+1), title: it.Label,
			sub: cmdOne, kind: "cmd", ref: i,
		})
	}
	return out
}

// Update 主事件循环。用命名返回值+defer 统一把 nextCmd 接回 bubbletea。
func (m *tuiModel) Update(msg tea.Msg) (model tea.Model, cmd tea.Cmd) {
	model = m
	defer func() {
		// 选中命令后设置 handoff → 退出 TUI，把命令交回终端接管执行/打印。
		if m.handoff != nil {
			cmd = tea.Quit
			m.nextCmd = nil
		} else if m.nextCmd != nil {
			cmd = m.nextCmd
			m.nextCmd = nil
		}
	}()
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		// 圆角搜索框：内容宽 = 终端宽 - 8（左右各留边框与边距），照 nf/pick。
		sw := m.width - 8
		if sw < 16 {
			sw = 16
		}
		m.search.Width = sw
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)

	case editDoneMsg:
		// 内置 nano 编辑结束、TUI 已恢复：刷新树与预览。
		return m.handleEditDone(msg)

	case captureDoneMsg:
		// 捕获执行结束、TUI 已恢复：完整输出已写入日志（含真实命令/退出码/耗时）。
		_ = m.logger.Log(logging.Entry{
			Label: msg.label, Command: msg.command, ExitCode: msg.exitCode,
			Cost: msg.cost, Output: msg.output,
		})
		if msg.runErr != nil {
			m.setMsg("执行失败: "+msg.runErr.Error(), false)
		} else {
			m.setMsg(fmt.Sprintf("✓ 已执行并记录日志：%s（退出码 %d，耗时 %s）",
				msg.label, msg.exitCode, msg.cost.Round(time.Millisecond)), true)
		}
		// 命令可能改动了库文件（如自身带重定向），刷新一次保持列表与磁盘一致。
		_ = m.d.Reload()
		m.refreshCur()
		return m, nil
	}
	return m, nil
}

// handleHotkey 第二套操作体系：键盘快捷键，与斜杠命令一一等价、按当前层分发。
// 原则：一个功能只配一个键；退出全局唯一 Ctrl+Q（在 handleKey 顶部已处理），
// 故 Ctrl+D 这里只承担"删除"（目录层删目录、命令层删命令），不作退出。
// 返回 true 表示本键已被消费。
func (m *tuiModel) handleHotkey(k tea.KeyMsg) bool {
	// 斜杠清单态/参数输入态不抢快捷键，避免与清单选择、参数输入冲突。
	listMode, paramMode := m.slashMode()
	if listMode || paramMode {
		return false
	}
	// 帮助键两层通用（源码 F1=帮助）。
	if k.Type == tea.KeyF1 {
		m.execSlash("/h")
		return true
	}
	// 快捷键直接作用于当前选中对象：先记录 objSel，与斜杠清单等价。
	m.objSel = m.sel
	// 导航键全部走 Ctrl（物理键盘/蓝牙手机键盘都能用，无需 Alt 与物理 Esc）：
	// Ctrl+B 返回上一级、Ctrl+N 进入下一级；Ctrl+I 是 Tab、Ctrl+K 已用于复制，故选 B/N。
	if isNavKey(k, tea.KeyCtrlB) {
		m.goUpNav()
		return true
	}
	if m.view == ViewCategory && isNavKey(k, tea.KeyCtrlN) {
		m.enterSelectedDir()
		return true
	}
	// 执行视图只做检索/执行：增删改快捷键已移至编辑维护视图（/edit 或 ne 进入）。
	// 这些键给出明确引导，不再在执行视图执行管理操作。
	switch k.Type {
	case tea.KeyCtrlA, tea.KeyCtrlR, tea.KeyCtrlE, tea.KeyCtrlD:
		m.setMsg("执行视图只做检索与执行；维护请用终端 ne 编辑视图", true)
		return true
	case tea.KeyCtrlK: // 复制选中命令到剪贴板（只读辅助，保留）
		if m.view == ViewCategory {
			return false
		}
		m.execSlash("/cp")
		return true
	}
	return false
}

// isNavKey 判断按键是否为指定的 Ctrl 导航键（Ctrl+B 返回 / Ctrl+N 进入）。
// 直接匹配 bubbletea 的 KeyCtrl 类型；物理键盘与蓝牙手机键盘的 Ctrl 字母都归一到此类型。
func isNavKey(k tea.KeyMsg, want tea.KeyType) bool {
	return k.Type == want && !k.Alt
}

func (m *tuiModel) handleKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	// 结果/帮助覆盖层：内容多时可滚动，Esc/Ctrl+Q/q/Enter 才返回（不再"任意键返回"）。
	if m.ph == phOutput {
		if k.Type == tea.KeyCtrlC || k.Type == tea.KeyCtrlQ {
			m.quitting = true
			return m, tea.Quit
		}
		switch k.Type {
		case tea.KeyUp:
			if m.outputScroll > 0 {
				m.outputScroll--
			}
			return m, nil
		case tea.KeyDown:
			m.outputScroll++
			return m, nil
		case tea.KeyCtrlU: // Ctrl+U 上翻一页（PgUp 在部分终端/蓝牙键盘按不出来）
			m.outputScroll -= m.outputPage()
			if m.outputScroll < 0 {
				m.outputScroll = 0
			}
			return m, nil
		case tea.KeyCtrlF: // Ctrl+F 下翻一页
			m.outputScroll += m.outputPage()
			return m, nil
		case tea.KeyHome:
			m.outputScroll = 0
			return m, nil
		case tea.KeyEnd:
			m.outputScroll = 1 << 30 // 渲染时夹到末尾
			return m, nil
		case tea.KeyLeft: // 执行结果查看器：← 看更新的日期
			if m.outputIsLog && m.logCursor > 0 {
				m.showLogDay(m.logCursor - 1)
			}
			return m, nil
		case tea.KeyRight: // 执行结果查看器：→ 看更早的日期
			if m.outputIsLog && m.logCursor < len(m.logDays)-1 {
				m.showLogDay(m.logCursor + 1)
			}
			return m, nil
		}
		// Esc / q / Enter / 空格 返回
		if k.Type == tea.KeyEsc || k.Type == tea.KeyEnter {
			m.ph = phBrowse
			return m, nil
		}
		if k.Type == tea.KeyRunes && (k.String() == "q" || k.String() == "Q") {
			m.ph = phBrowse
			return m, nil
		}
		return m, nil
	}

	// 全局退出键：Ctrl+Q（用户指定的唯一退出快捷键）；Ctrl+C 为终端标准中断，不算重复配置。
	if k.Type == tea.KeyCtrlQ {
		m.quitting = true
		return m, tea.Quit
	}

	// 确认态：y/n
	if m.ph == phConfirm {
		switch strings.ToLower(k.String()) {
		case "y", "yes":
			fn := m.confirmFn
			m.ph = phBrowse
			if fn != nil {
				fn(true)
			}
		case "n", "no", "esc":
			fn := m.confirmFn
			m.ph = phBrowse
			if fn != nil {
				fn(false)
			}
		}
		return m, nil
	}

	// 输入步骤态：把键交给搜索框，回车提交一步
	if m.ph == phPrompt {
		switch k.Type {
		case tea.KeyEnter:
			return m.submitPrompt()
		case tea.KeyEsc:
			if len(m.prompts) > 0 {
				st := m.prompts[0]
				m.prompts = nil
				m.ph = phBrowse
				st.onDone("", true)
			}
			return m, nil
		default:
			var cmd tea.Cmd
			m.search, cmd = m.search.Update(k)
			return m, cmd
		}
	}

	// 就地重命名态：在选中目录行内直接改名，回车生效、Esc 取消，无弹窗。
	if m.ph == phRename {
		switch k.Type {
		case tea.KeyEnter:
			m.commitRename()
		case tea.KeyEsc:
			m.cancelRename()
		default:
			var cmd tea.Cmd
			m.renameInput, cmd = m.renameInput.Update(k)
			return m, cmd
		}
		return m, nil
	}

	// Ctrl+L：查看执行结果（浏览态全局，执行视图与编辑视图都可用）。
	if isNavKey(k, tea.KeyCtrlL) {
		return m.openLogs(), nil
	}

	// 工作区分发：编辑维护视图有独立的树导航与维护按键（覆盖层上面已通用处理）。
	if m.ws == wsEdit {
		return m.handleEditKey(k)
	}

	// 浏览态
	// 第二套操作体系：键盘快捷键，与斜杠命令一一等价、按当前层分发。
	// 一个功能只配一个键：退出唯一 Ctrl+Q，Ctrl+C 保留终端中断，故删除命令用 Ctrl+K。
	if m.handleHotkey(k) {
		return m, nil
	}
	switch k.Type {
	case tea.KeyUp:
		if m.sel > 0 {
			m.sel--
			m.detailScroll = 0 // 切换行，详情框回到顶部
		}
		return m, nil
	case tea.KeyDown:
		rs := m.rows()
		if m.sel < len(rs)-1 {
			m.sel++
			m.detailScroll = 0
		}
		return m, nil
	case tea.KeyCtrlU: // Ctrl+U 详情框上滚一行（原 PgUp）
		if m.detailScroll > 0 {
			m.detailScroll--
		}
		return m, nil
	case tea.KeyCtrlF: // Ctrl+F 详情框下滚一行（原 PgDn）
		m.detailScroll++
		return m, nil
	case tea.KeyEnter:
		return m.handleEnter()
	case tea.KeyEsc:
		// 有输入（搜索词/斜杠）：先清空搜索框，回到当前浏览态（不退出、不返回目录）
		if strings.TrimSpace(m.search.Value()) != "" {
			m.search.SetValue("")
			m.backToBrowse()
			return m, nil
		}
		// 空框 Esc = 返回上一级：搜索/全库/命令列表先回到所在目录层；目录层逐级上退；根则退出
		if m.view == ViewSearch || m.showAll {
			m.search.SetValue("")
			m.backToBrowse()
			return m, nil
		}
		if m.curRel == "" && m.view == ViewCategory {
			m.quitting = true
			return m, tea.Quit
		}
		m.goUp()
		return m, nil
	}

	// 退出统一走 Ctrl+Q（不重复配置 q/Ctrl+D）；其它字符交给搜索框。
	var cmd tea.Cmd
	before := m.search.Value()
	m.search, cmd = m.search.Update(k)
	after := m.search.Value()
	if after != before {
		m.detailScroll = 0
		if strings.HasPrefix(after, "/") {
			// 刚从非斜杠态进入斜杠态：记录操作对象，避免清单选择覆盖业务目标
			if !strings.HasPrefix(before, "/") {
				m.objSel = m.sel
			}
			m.sel = 0
			return m, cmd
		}
		if after == "" {
			// 清空搜索 → 回到当前目录浏览
			m.backToBrowse()
		} else if m.view == ViewCategory {
			// 目录层：检索的是目录分类名称（过滤目录），不是命令
			m.doDirFilter(after)
		} else if isAllDigits(after) && (m.view == ViewCommand || m.view == ViewSearch) {
			// 命令/搜索视图输入纯数字：恒当作序号跳转，越界只提示、绝不清空列表误当搜索
			if !m.selectBySeq(after) {
				m.setMsg(fmt.Sprintf("序号 %s 超出范围（共 %d 条）", after, len(m.cur)), false)
			}
			return m, cmd
		} else {
			m.sel = 0
			m.doSearch(after)
		}
	}
	return m, cmd
}

// selectBySeq 若当前处于命令列表且输入为纯数字，则把选中项跳到该序号（1 起）。
// 返回 true 表示已按序号处理（调用方不再做语义搜索）。
func (m *tuiModel) selectBySeq(s string) bool {
	if m.view != ViewCommand && m.view != ViewSearch {
		return false
	}
	t := strings.TrimSpace(s)
	if !isAllDigits(t) {
		return false
	}
	n, err := strconv.Atoi(t)
	if err != nil || n < 1 || n > len(m.cur) {
		return false
	}
	m.sel = n - 1
	m.detailScroll = 0
	return true
}

// handleEnter 回车：斜杠清单选择 / 进入目录 / 执行打印命令。
func (m *tuiModel) handleEnter() (tea.Model, tea.Cmd) {
	raw := m.search.Value()
	if strings.HasPrefix(raw, "/") {
		_, paramMode := m.slashMode()
		if paramMode {
			// 参数输入态：执行完整斜杠命令（如 /d 1、/b 1 新名）
			val := strings.TrimSpace(raw)
			m.search.SetValue("")
			m.backToBrowse()
			return m.execSlash(val)
		}
		// 斜杠清单态：↑↓ 选中某项后回车
		rs := m.rows()
		if len(rs) == 0 || m.sel < 0 || m.sel >= len(rs) {
			return m, nil
		}
		ses := m.slashEntriesFor()
		se := ses[rs[m.sel].ref]
		if se.tpl == se.op {
			// 无需参数：立即执行（/a /c /h /q 内部会按需进入 prompt）
			m.search.SetValue("")
			return m.execSlash(se.op)
		}
		// 需参数：把模板填回搜索框，光标移到末尾，继续输入后再回车
		m.search.SetValue(se.tpl)
		m.search.CursorEnd()
		m.setMsg("继续输入参数后回车", true)
		return m, nil
	}
	rs := m.rows()
	if len(rs) == 0 || m.sel < 0 || m.sel >= len(rs) {
		return m, nil
	}
	r := rs[m.sel]
	switch r.kind {
	case "dir":
		// 进入子目录：有更深子目录则继续浏览目录，否则显示直属命令
		e := m.entries[r.ref]
		m.curRel = e.Rel
		m.backToBrowse()
	case "all":
		// 全库入口：显示全部命令
		m.showAll = true
		m.view = ViewCommand
		m.cur = m.d.allCmds
		m.curLabel = fmt.Sprintf("全部命令 · %d 条", len(m.cur))
		m.sel = 0
	case "cmd":
		if r.ref >= 0 && r.ref < len(m.cur) {
			m.runCmdItem(m.cur[r.ref])
		}
	}
	return m, nil
}

// goUp 返回上一级目录（命令态先回本目录层，再逐级回根）。
// 当前位置由搜索框上方的常驻位置栏承载，不再用"已返回"临时消息。
func (m *tuiModel) goUp() {
	if m.showAll {
		m.backToBrowse()
		return
	}
	if m.curRel == "" {
		return // 已在根层，位置栏已显示"根"
	}
	m.curRel = parentRel(m.curRel)
	m.backToBrowse()
}

// goUpNav 快捷键 Ctrl+B 的返回上一级：搜索态先清空回浏览，再逐级上退。
// Ctrl 键物理键盘/蓝牙手机键盘均可用，根层不退出（退出仍唯一 Ctrl+Q）。
func (m *tuiModel) goUpNav() {
	if strings.TrimSpace(m.search.Value()) != "" || m.view == ViewSearch || m.showAll {
		m.search.SetValue("")
		m.backToBrowse()
		return
	}
	m.goUp()
}

// enterSelectedDir 快捷键 Ctrl+N 的"进入下一级目录"：仅目录层有效，进入选中子目录 / 全部命令。
// 命令层 Ctrl+N 不介入（Ctrl+K 已用于复制）。
func (m *tuiModel) enterSelectedDir() {
	if m.view != ViewCategory {
		return
	}
	rs := m.rows()
	if m.sel < 0 || m.sel >= len(rs) {
		return
	}
	r := rs[m.sel]
	switch r.kind {
	case "dir":
		m.curRel = m.entries[r.ref].Rel
		m.backToBrowse()
	case "all":
		m.showAll = true
		m.view = ViewCommand
		m.cur = m.d.allCmds
		m.curLabel = fmt.Sprintf("全部命令 · %d 条", len(m.cur))
		m.sel = 0
	}
}

// startPrompt 压入一个输入步骤队列并进入 phPrompt。
func (m *tuiModel) startPrompt(steps ...promptStep) {
	m.prompts = append([]promptStep(nil), steps...)
	m.search.SetValue("")
	m.ph = phPrompt
	if len(m.prompts) > 0 {
		m.search.Placeholder = m.prompts[0].label
	}
}

// submitPrompt 提交当前一步。
func (m *tuiModel) submitPrompt() (tea.Model, tea.Cmd) {
	if len(m.prompts) == 0 {
		m.ph = phBrowse
		return m, nil
	}
	st := m.prompts[0]
	val := strings.TrimSpace(m.search.Value())
	if val == "" {
		if st.emptyOK {
			val = st.def
		} else {
			// 空值 = 取消整条命令链
			m.prompts = nil
			m.ph = phBrowse
			m.search.Placeholder = "输入关键词搜索命令 / 斜杠命令"
			st.onDone("", true)
			return m, nil
		}
	}
	m.prompts = m.prompts[1:]
	m.search.SetValue("")
	if len(m.prompts) > 0 {
		m.search.Placeholder = m.prompts[0].label
		st.onDone(val, false)
	} else {
		m.ph = phBrowse
		m.search.Placeholder = "输入关键词搜索命令 / 斜杠命令"
		st.onDone(val, false)
	}
	return m, nil
}

// needConfirm 进入确认态。
func (m *tuiModel) needConfirm(q string, fn func(bool)) {
	m.confirmQ, m.confirmFn = q, fn
	m.ph = phConfirm
}

// showOutput 显示结果覆盖层。
func (m *tuiModel) showOutput(title, body string) {
	m.outputTitle, m.outputBody = title, body
	m.outputScroll = 0
	m.outputIsLog = false
	m.ph = phOutput
}

// openLogs 执行结果查看器（Ctrl+L）：直接在面板内显示最近一次执行的命令、退出码与终端输出。
// 不再列日期、不再写通用说明；←/→ 切换日期，↑↓/Ctrl+U/F 滚动，Esc 返回。
func (m *tuiModel) openLogs() *tuiModel {
	days, err := m.logger.Days()
	if err != nil || len(days) == 0 {
		m.outputTitle, m.outputBody = "执行结果", "暂无执行结果。执行一条命令（n 接管 / np 捕获）后，这里会显示命令、退出码与终端输出。"
		m.outputScroll = 0
		m.outputIsLog = false
		m.ph = phOutput
		return m
	}
	m.logDays = days
	m.logCursor = 0
	m.showLogDay(0)
	return m
}

// showLogDay 在面板内显示指定日期索引的执行结果（最新=0）：原始日志含命令/退出码/输出。
func (m *tuiModel) showLogDay(idx int) {
	if idx < 0 || idx >= len(m.logDays) {
		return
	}
	m.logCursor = idx
	day := m.logDays[idx]
	content, err := m.logger.Read(day)
	if err != nil || strings.TrimSpace(content) == "" {
		content = "（这一天暂无执行结果）"
	}
	m.outputTitle = "执行结果 · " + day
	m.outputBody = content
	m.outputScroll = 0
	m.outputIsLog = true
	m.ph = phOutput
}

// outputPage 覆盖层每次翻页的行数（终端可视高度留边）。
func (m *tuiModel) outputPage() int {
	p := m.height - 6
	if p < 3 {
		p = 3
	}
	return p
}

// runCmdItem 执行/打印一条命令；带参数先进入输入步骤。
func (m *tuiModel) runCmdItem(it CmdItem) {
	prompts := param.Prompts(it.Command)
	if len(prompts) == 0 {
		m.execOrPrint(it, it.Command)
		return
	}
	// 参数去重（相同提示只问一次）
	seen := map[string]bool{}
	uniq := []string{}
	for _, p := range prompts {
		if !seen[p] {
			seen[p] = true
			uniq = append(uniq, p)
		}
	}
	vals := map[string]string{}
	steps := make([]promptStep, 0, len(uniq))
	for i, p := range uniq {
		name := p
		// 参照源码：显示进度 i/n；空名参数（<>）给通用说明，不留空白【】。
		what := name
		if what == "" {
			what = "该参数未命名，请输入此位置的值"
		}
		label := fmt.Sprintf("参数 %d/%d · %s（填完自动执行，回车取消）", i+1, len(uniq), what)
		steps = append(steps, promptStep{
			label:   label,
			emptyOK: false,
			onDone: func(v string, canceled bool) {
				if canceled {
					m.setMsg("已取消：命令未执行", false)
					return
				}
				vals[name] = v
				// 最后一步结束后统一执行：用计数判断（相同提示已去重，故个数即步数）
				if len(vals) == len(uniq) {
					m.execOrPrint(it, param.Fill(it.Command, vals))
				}
			},
		})
	}
	m.startPrompt(steps...)
}

// execOrPrint 选中命令（含填参完成）后的分发：
//   - ModeExec（n）：退出 TUI，把命令交回终端接管执行（执行完进程结束）；
//   - ModePrint（p）：退出 TUI，只打印命令；
//   - ModeCapture（np）：暂停 TUI 把终端交给命令执行（script(1) 全量捕获），
//     执行完自动恢复面板、记日志，可继续选下一条命令，无需重新敲 n。
func (m *tuiModel) execOrPrint(it CmdItem, command string) {
	if m.mode == ModeCapture {
		m.captureExec(it, command)
		return
	}
	m.handoff = &Handoff{Label: it.Label, Cat: it.Cat, Command: command}
}

// captureExec 捕获执行（np 模式核心）：用 tea.ExecProcess 暂停 TUI、让出终端给命令，
// script(1) 让输出既在真实终端显示又全量落盘；执行完读回清洗记日志，回到面板。
func (m *tuiModel) captureExec(it CmdItem, command string) {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		m.setMsg("命令为空，未执行", false)
		return
	}
	capFile := filepath.Join(m.root, fmt.Sprintf(".np_capture_%d", os.Getpid()))
	c := execx.HandoffCmd(cmd, m.root, capFile)
	// stdin/stdout/stderr 留空 → tea.ExecProcess 自动接到真实终端，交互命令体验不变。
	label, full := it.Label, cmd
	start := time.Now()
	m.nextCmd = tea.ExecProcess(c, func(runErr error) tea.Msg {
		cost := time.Since(start)
		output := execx.ReadCapture(capFile)
		_ = os.Remove(capFile)
		code := 0
		if c.ProcessState != nil {
			code = c.ProcessState.ExitCode()
		}
		return captureDoneMsg{
			label: label, command: full, exitCode: code,
			cost: cost, output: output, runErr: runErr,
		}
	})
}

// execSlash 解析并执行斜杠命令（/a /b /d 等 CRUD）。
func (m *tuiModel) execSlash(input string) (tea.Model, tea.Cmd) {
	parts := strings.SplitN(strings.TrimSpace(input), " ", 2)
	raw := parts[0]
	op := strings.ToLower(raw)
	arg := ""
	if len(parts) > 1 {
		arg = strings.TrimSpace(parts[1])
	}
	// 执行视图彻底隔离管理操作：增删改一律引导到编辑维护视图。
	// 编辑视图有自己的 handleEditKey（editNewDir/editRename/editDelete），不走这里。
	if m.ws == wsExec {
		switch op {
		case "/a", "/b", "/r", "/d", "/e", "/c", "/f":
			m.setMsg("执行视图只做检索与执行；维护请用终端 ne 编辑视图", true)
			return m, nil
		}
	}
	switch op {
	case "/q", "/quit":
		m.quitting = true
		return m, tea.Quit
	case "/edit", "/e2e":
		if m.ws == wsEdit {
			m.setMsg("已在编辑维护视图", true)
			return m, nil
		}
		m.enterEditView()
		return m, nil
	case "/h", "/help", "/?":
		m.showOutput("斜杠命令帮助", slashHelpText())
	case "/a": // 新建：目录层按选中对象操作；命令层不提供新建
		if m.view != ViewCategory {
			m.setMsg("当前层不提供新建命令，/a 仅用于目录层新建目录", false)
			return m, nil
		}
		if m.selectedIsAll() {
			// 选中「全部命令」：在当前层（根）新建一级目录
			m.newDirAt(m.d.Root, arg, "一级目录")
		} else {
			// 选中普通目录：在选中目录下新建子目录
			e, ok := m.selectedDirEntry()
			if !ok {
				return m, nil
			}
			parent := filepath.Join(m.d.Root, filepath.FromSlash(e.Rel))
			m.newDirAt(parent, arg, "子目录")
		}
	case "/b", "/r": // 就地重命名选中目录（行内编辑，无弹窗）；全部命令不可改名
		if m.view != ViewCategory {
			m.setMsg("命令层无重命名操作（/h 查看）", false)
			return m, nil
		}
		if m.selectedIsAll() {
			m.setMsg("「全部命令」不可改名", false)
			return m, nil
		}
		e, ok := m.selectedDirEntry()
		if !ok {
			return m, nil
		}
		abs := filepath.Join(m.d.Root, filepath.FromSlash(e.Rel))
		m.renamingPath = abs
		m.initRenameInput(e.Name)
		m.ph = phRename
	case "/d": // 删除：目录层删选中目录/全部命令清空；命令层删选中命令（统一小写，需确认）
		if m.view == ViewCategory {
			if m.selectedIsAll() {
				m.deleteAllTopDirs()
			} else {
				e, ok := m.selectedDirEntry()
				if !ok {
					return m, nil
				}
				abs := filepath.Join(m.d.Root, filepath.FromSlash(e.Rel))
				m.deletePath(abs, e.Name)
			}
		} else {
			m.delSelectedCmd()
		}
	case "/e": // 编辑选中命令（命令层）：三步弹窗，写回后 Reload 实时更新缓存
		if m.view == ViewCategory {
			m.setMsg("/e 只对命令条目有效", false)
			return m, nil
		}
		m.editSelectedCmd()
	case "/cp": // 复制选中命令的命令体到剪贴板（仅命令，不含标签/描述）
		if m.view == ViewCategory {
			m.setMsg("/cp 只对命令条目有效", false)
			return m, nil
		}
		m.copySelectedCmd()
	default:
		m.setMsg("未知斜杠命令: "+op+"（/h 查看）", false)
	}
	return m, nil
}

// selectedDirEntry 返回目录层斜杠操作对象的 DirEntry（全部命令入口由调用方单独处理）。
func (m *tuiModel) selectedDirEntry() (DirEntry, bool) {
	idx := m.slashObjIndex()
	if idx < 0 || idx >= len(m.entries) || m.entries[idx].Global {
		m.setMsg("请先选中一个目录分类", false)
		return DirEntry{}, false
	}
	return m.entries[idx], true
}

// newDirAt 在指定父目录绝对路径下新建子目录；name 为空则弹就地输入框等待命名。
func (m *tuiModel) newDirAt(parent, name, what string) {
	do := func(v string) {
		// 目录层级上限检查：parent 相对 root 的深度即父层级，新建后 +1 不能超过 MaxDirLevel。
		rel, _ := filepath.Rel(m.d.Root, parent)
		parentLevel := 0
		if rel != "." && rel != "" {
			parentLevel = strings.Count(filepath.ToSlash(rel), "/") + 1
		}
		if parentLevel >= MaxDirLevel {
			m.setMsg(fmt.Sprintf("目录最多 %d 级：此处不能再建子目录", MaxDirLevel), false)
			return
		}
		n, e := fsops.Mkdir(parent, v)
		if e != nil {
			m.setMsg("新建失败: "+e.Error(), false)
			return
		}
		_ = m.d.Reload()
		m.backToBrowse()
		m.sel = 0
		m.setMsg("已新建"+what+": "+n, true)
	}
	if name != "" {
		do(name)
		return
	}
	m.startPrompt(promptStep{
		label: "新" + what + "名称（回车确认，Esc 取消）", emptyOK: false,
		onDone: func(v string, c bool) {
			if !c {
				do(v)
			}
		},
	})
}

// deletePath 删除指定目录/文件（含其下全部内容），需确认。
func (m *tuiModel) deletePath(abs, label string) {
	m.needConfirm("删除「"+label+"」及其全部内容？", func(yes bool) {
		if !yes {
			m.setMsg("已取消", false)
			return
		}
		if err := fsops.Delete(abs); err != nil {
			m.setMsg("删除失败: "+err.Error(), false)
			return
		}
		// 若删的是当前所在目录或其祖先，退回根
		if m.curRel != "" {
			curAbs := filepath.Join(m.d.Root, filepath.FromSlash(m.curRel))
			if curAbs == abs || strings.HasPrefix(curAbs, abs+string(filepath.Separator)) {
				m.curRel = ""
			}
		}
		_ = m.d.Reload()
		m.backToBrowse()
		m.sel = 0
		m.setMsg("已删除: "+label, true)
	})
}

// deleteAllTopDirs 删除所有一级目录和数据，但保留「全部命令」分类本身（库根不删）。
func (m *tuiModel) deleteAllTopDirs() {
	entries := m.d.dirEntries("")
	top := 0
	for _, e := range entries {
		if !e.Global {
			top++
		}
	}
	if top == 0 {
		m.setMsg("当前没有一级目录可删除", false)
		return
	}
	m.needConfirm(fmt.Sprintf("删除全部 %d 个一级目录及其数据？（保留「全部命令」）", top), func(yes bool) {
		if !yes {
			m.setMsg("已取消", false)
			return
		}
		failed := 0
		for _, e := range entries {
			if e.Global {
				continue
			}
			abs := filepath.Join(m.d.Root, filepath.FromSlash(e.Rel))
			if err := fsops.Delete(abs); err != nil {
				failed++
			}
		}
		m.curRel = ""
		_ = m.d.Reload()
		m.backToBrowse()
		m.sel = 0
		if failed > 0 {
			m.setMsg(fmt.Sprintf("已清空 %d 个一级目录，%d 个删除失败", top-failed, failed), false)
		} else {
			m.setMsg("已删除全部 "+fmt.Sprintf("%d", top)+" 个一级目录（「全部命令」保留）", true)
		}
	})
}

// commitRename 提交就地重命名（回车）。
func (m *tuiModel) commitRename() {
	name := strings.TrimSpace(m.renameInput.Value())
	oldPath := m.renamingPath
	oldName := filepath.Base(oldPath)
	m.ph = phBrowse
	m.renamingPath = ""
	if name == "" {
		m.setMsg("名称为空，已取消重命名", false)
		return
	}
	if name == oldName {
		// 未修改直接回车 = 保持原名，视为无变化成功，不该报「目标已存在」
		m.setMsg("名称未变，已保留: "+name, true)
		return
	}
	if _, e := fsops.Rename(oldPath, name); e != nil {
		m.setMsg("重命名失败: "+e.Error(), false)
		return
	}
	_ = m.d.Reload()
	m.syncEntries()
	m.setMsg("已重命名为: "+name, true)
}

// cancelRename 取消就地重命名（Esc）。
func (m *tuiModel) cancelRename() {
	m.ph = phBrowse
	m.renamingPath = ""
	m.setMsg("已取消重命名", false)
}

// ---- CRUD 业务（复用 fsops，逻辑同旧 REPL）----

// selCmdItem 返回命令层斜杠操作对象：一律用 objSel（进入斜杠态/快捷键时锁定），
// 越界则回退 sel。不依赖 slashMode，避免执行前清空搜索框后失效。
func (m *tuiModel) selCmdItem() (CmdItem, bool) {
	idx := m.objSel
	if idx < 0 || idx >= len(m.cur) {
		idx = m.sel
	}
	if idx < 0 || idx >= len(m.cur) {
		m.setMsg("请先选中一条命令", false)
		return CmdItem{}, false
	}
	return m.cur[idx], true
}

// editSelectedCmd 编辑选中命令：弹窗改标签/描述/命令体，写回后 Reload + 重建当前视图，
// 确保执行用的是改后的新命令，而不是缓存里的旧命令。
func (m *tuiModel) editSelectedCmd() {
	it, ok := m.selCmdItem()
	if !ok {
		return
	}
	tag, desc, body := it.Label, it.Desc, strings.ReplaceAll(it.Command, "\n", "\\n")
	path := filepath.Join(m.d.Root, filepath.FromSlash(it.FileRel))
	seg := it.SegIdx
	m.startPrompt(
		promptStep{
			label: "标签（回车保留 " + it.Label + "）", emptyOK: true, def: tag,
			onDone: func(v string, c bool) {
				if !c && v != "" {
					tag = v
				}
			},
		},
		promptStep{
			label: "描述（回车保留）", emptyOK: true, def: desc,
			onDone: func(v string, c bool) {
				if !c && v != "" {
					desc = v
				}
			},
		},
		promptStep{
			label: "命令体（\\n = 换行，回车保留）", emptyOK: true, def: body,
			onDone: func(v string, c bool) {
				if !c && v != "" {
					body = v
				}
				body = strings.ReplaceAll(body, "\\n", "\n")
				if err := fsops.ReplaceSegment(path, seg, tag, desc, strings.Split(body, "\n")); err != nil {
					m.setMsg("编辑失败: "+err.Error(), false)
					return
				}
				_ = m.d.Reload()
				m.refreshCur()
				m.setMsg("已编辑，执行将使用新命令: "+tag, true)
			},
		},
	)
}

// delSelectedCmd 删除选中命令（需确认，统一小写 /d）。
func (m *tuiModel) delSelectedCmd() {
	it, ok := m.selCmdItem()
	if !ok {
		return
	}
	m.needConfirm("删除命令「"+it.Label+"」？", func(yes bool) {
		if !yes {
			m.setMsg("已取消", false)
			return
		}
		path := filepath.Join(m.d.Root, filepath.FromSlash(it.FileRel))
		if err := fsops.DeleteSegment(path, it.SegIdx); err != nil {
			m.setMsg("删除失败: "+err.Error(), false)
			return
		}
		_ = m.d.Reload()
		m.refreshCur()
		m.setMsg("已删除命令: "+it.Label, true)
	})
}

// copySelectedCmd 复制选中命令的命令体（仅命令，不含标签/描述）到剪贴板。
func (m *tuiModel) copySelectedCmd() {
	it, ok := m.selCmdItem()
	if !ok {
		return
	}
	body := strings.TrimSpace(it.Command)
	if body == "" {
		m.setMsg("该命令没有可复制的命令体", false)
		return
	}
	okCopy := copyToClipboard(body, m.root)
	if okCopy {
		m.setMsg("已复制命令到剪贴板（并存 .np/clipboard.txt）", true)
	} else {
		m.setMsg("已复制命令到 .np/clipboard.txt（可打开取用）", true)
	}
}

// refreshCur 刷新结果区（编辑/删除命令后）：让执行用的是改后的命令，不是旧缓存。
// 覆盖三种来源：搜索结果、全部命令、某目录直属命令层。
func (m *tuiModel) refreshCur() {
	q := strings.TrimSpace(m.search.Value())
	if q != "" && !strings.HasPrefix(q, "/") && m.view == ViewSearch {
		m.doSearch(q)
		return
	}
	if m.showAll {
		m.cur = m.d.allCmds
		m.view = ViewCommand
		m.curLabel = fmt.Sprintf("全部命令 · %d 条", len(m.cur))
		m.sel = clampSel(m.sel, len(m.cur))
		return
	}
	// 目录直属命令层：重载当前目录的直属命令（叶子目录）
	if node := m.d.dirs[m.curRel]; node != nil {
		m.cur = node.Cmds
		m.view = ViewCommand
		m.curLabel = m.d.dirPath(m.curRel)
		m.sel = clampSel(m.sel, len(m.cur))
	}
}

func clampSel(sel, n int) int {
	if n <= 0 {
		return 0
	}
	if sel < 0 {
		return 0
	}
	if sel >= n {
		return n - 1
	}
	return sel
}

// View 渲染整屏：顶部圆角搜索框 + 层级列表 + 底部独立命令详情框 + 分层快捷键。
// 顶部无标题废话；搜索框严格照源码 pick.go：Border(RoundedBorder).Width(w-4)，无 padding。
func (m *tuiModel) View() string {
	if m.quitting {
		return ""
	}
	w := m.width
	if w <= 0 {
		w = 80
	}
	h := m.height
	if h <= 0 {
		h = 24
	}
	boxW := w - 4
	if boxW < 20 {
		boxW = 20
	}

	// 就地输入弹窗（新建/改名/填参）：居中 modal，不占用顶部搜索框
	if m.ph == phPrompt {
		return m.renderInputModal(w, h)
	}
	// 覆盖层：执行结果（Ctrl+L，照源码 viewOutput）/ 打印结果 / 帮助 / 确认
	if m.ph == phOutput {
		if m.outputIsLog {
			return m.renderExecutionResult(boxW, h)
		}
		return m.renderBox("结果 · "+m.outputTitle, m.outputBody, boxW, h, m.outputScroll, cOK)
	}
	if m.ph == phConfirm {
		body := "\n  " + m.confirmQ + "\n\n  y 确认 · n/Esc 取消"
		return m.renderBox("确认", body, boxW, h, 0, cWarn)
	}

	// 编辑维护视图（另一工作区）：左侧目录树 + 右侧文件命令预览，无搜索框。
	if m.ws == wsEdit {
		return m.viewEdit(w, h)
	}

	rs := m.rows()
	listMode, _ := m.slashMode()

	// 是否显示命令详情区：只有「命令列表 / 搜索结果」层才显示；目录层、斜杠清单层不显示。
	showDetail := (m.view == ViewCommand || m.view == ViewSearch) && !listMode

	// 顶部圆角搜索框（源码同款：无 padding，Width(boxW)）
	searchBox := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(cFocus).
		Width(boxW).
		Render(m.search.View())

	// 搜索框3 + 快捷键1 + 详情框 = 剩余都给列表。
	// 命令详情区：高度按内容自适应但封顶（最多 1/3 屏），超出用滚动条查看完整命令。
	var detailBody string
	detailContentH := 0
	if showDetail {
		detailBody = m.detailBody(boxW - 6)
		detailLines := strings.Split(detailBody, "\n")
		detailContentH = len(detailLines)
		maxDetailH := h / 3 // 详情区最多占 1/3 屏，超出滚动（项目要求：不可无限扩大）
		if maxDetailH < 4 {
			maxDetailH = 4
		}
		if h < 12 && maxDetailH > h/3 {
			maxDetailH = h / 3 // 极矮屏仍守 1/3 上限，至少 1 行
			if maxDetailH < 1 {
				maxDetailH = 1
			}
		}
		if detailContentH > maxDetailH {
			detailContentH = maxDetailH
		}
	}
	detailBoxLines := 0
	if showDetail {
		detailBoxLines = detailContentH + 2 // 内容 + 上下边框
	}
	// 无详情框的层（目录层/斜杠清单层）：单独预留一行状态栏承载操作反馈，
	// 否则 setMsg 只在详情框首行显示，目录层新建/删除/返回后用户看不到任何提示。
	msgLine := 0
	if !showDetail && m.msg != "" && time.Since(m.msgTime) < 4*time.Second {
		msgLine = 1
	}
	// 当前位置栏：移到最底部（快捷键上方），完整显示当前层级路径。
	// 预留前缀「当前位置  」约 10 列，避免路径+前缀总宽超出屏宽。
	locLines := m.locationLines(boxW - 10)
	locH := len(locLines)
	// 快捷键提示：固定三列三行、紧凑（照样板）；给足宽度避免手机竖屏被降到两列。
	// 用整屏宽 w-2（与编辑视图一致），不再用窄 4 列的 boxW-2。
	tipLines := renderKeyBar(m.tipHints(listMode, showDetail), w-2)
	tipH := len(tipLines)
	listH := h - 3 - detailBoxLines - msgLine - locH - tipH
	if listH < 1 {
		listH = 1
	}

	var b strings.Builder
	b.WriteString(searchBox + "\n")

	// 状态栏（仅无详情框的层）：显示新建/删除/返回/序号越界等操作反馈。
	if msgLine > 0 {
		col := cErr
		if m.msgOK {
			col = cOK
		}
		b.WriteString("  " + lipgloss.NewStyle().Foreground(col).Render("> "+clipRunes(m.msg, boxW-6)) + "\n")
	}

	// 列表区（目录纯名称 / 命令按 序号 标签 具体命令），紧凑对齐。
	start := 0
	if m.sel >= listH {
		start = m.sel - listH + 1
	}
	end := start + listH
	if end > len(rs) {
		end = len(rs)
	}
	shown := 0
	if len(rs) == 0 {
		b.WriteString("  " + lipgloss.NewStyle().Foreground(cDesc).Render("(无条目)") + "\n")
		shown = 1
	} else {
		for i := start; i < end; i++ {
			if m.ph == phRename && i == m.sel {
				// 就地重命名（照源码 inline.go）：选中目录名那一行原地变成输入框，
				// 不套整行大框、不弹窗；选中高亮 + 反色光标即"可编辑状态"。
				fieldW := boxW - 6
				if fieldW < 8 {
					fieldW = 8
				}
				m.renameInput.Width = fieldW
				b.WriteString(lipgloss.NewStyle().Foreground(cFocus).Bold(true).Render(" ") +
					m.renameInput.View() + "\n")
			} else {
				b.WriteString(m.renderRow(rs[i], i == m.sel, boxW) + "\n")
			}
			shown++
		}
	}
	for shown < listH {
		b.WriteString("\n")
		shown++
	}

	// 命令详情框（仅命令层）：圆角，标题 ─ 命令详情 ─，内容可滚动，完整显示选中命令。
	if showDetail {
		b.WriteString(m.renderDetailBox(detailBody, detailContentH, boxW) + "\n")
	}

	// 当前位置栏：底部单行，前缀「当前位置 」+ 路径；绝不换行出孤字。
	if len(locLines) > 0 {
		b.WriteString("  " + lipgloss.NewStyle().Foreground(cDir).Bold(true).Render("当前位置  ") +
			lipgloss.NewStyle().Foreground(cDesc).Render(locLines[0]))
		if len(tipLines) > 0 {
			b.WriteString("\n")
		}
	}

	// 快捷键提示：仿 nano 网格，键宽对齐，每行一组项，全部显示不截断。
	for i, tl := range tipLines {
		b.WriteString(lipgloss.NewStyle().Foreground(cHelpColor()).Render(tl))
		if i < len(tipLines)-1 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// locationLines 返回当前位置栏文字（严格单行）：完整显示当前层级路径，绝不换行出孤字。
// 路径统一用 / 连接（紧凑）；窄屏超宽时保留尾部，前缀用 / 表示前面还有上级，不用 >。
func (m *tuiModel) locationLines(boxW int) []string {
	path := "根"
	if m.showAll {
		path = "全部命令"
	} else if m.curRel != "" {
		path = m.d.dirPath(m.curRel)
	}
	w := boxW - 4
	if w < 8 {
		w = 8
	}
	if dispW(path) <= w {
		return []string{path}
	}
	// 单行放不下：保留尾部最近两级（当前目录最重要），前缀 / 表示省略了上级。
	parts := strings.Split(path, "/")
	if len(parts) >= 2 {
		path = parts[len(parts)-2] + "/" + parts[len(parts)-1]
	}
	if dispW(path) > w {
		path = clipRunesRight(path, w)
	}
	return []string{path}
}

// clipRunesRight 从右侧保留（按显示宽度取尾部 w 列），不切半个宽字符，前面用 > 表示截断。
func clipRunesRight(s string, w int) string {
	if w <= 0 {
		return ""
	}
	rs := []rune(s)
	// 从后往前累加显示宽度，超过 w 就停下。
	var kept []rune
	width := 0
	for i := len(rs) - 1; i >= 0; i-- {
		rw := runewidth.RuneWidth(rs[i])
		if width+rw > w {
			break
		}
		kept = append(kept, rs[i])
		width += rw
	}
	// kept 是逆序，翻转回正序。
	for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
		kept[i], kept[j] = kept[j], kept[i]
	}
	return string(kept)
}

// tipLines 按当前层返回快捷键提示（每行一类、分行整齐、空格分隔不用中点）。
// 每层有哪些操作完整分行列出，一行不够就多行，全部显示不截断。
func (m *tuiModel) tipLines(listMode, showDetail bool) []string {
	if listMode {
		return []string{
			"↑↓ 选命令     Enter 执行     Esc 返回     Ctrl+Q 退出",
		}
	}
	common := "Ctrl+L 日志     Ctrl+Q 退出     F1 帮助"
	if m.view == ViewCategory {
		return []string{
			"↑↓ 选目录     Enter 进入     Ctrl+N 进入选中目录",
			"Ctrl+B 返回上级     打字 过滤目录名",
			common,
		}
	}
	lines := []string{
		"↑↓ 选命令     Enter 执行/打印     Ctrl+K 复制命令体",
		"数字 跳序号     打字 本分类检索     Ctrl+B 返回上级",
	}
	if showDetail {
		lines = append(lines, "Ctrl+U/Ctrl+F 滚动详情")
	}
	return append(lines, common)
}

// tipHints 按当前层返回快捷键提示项（仿 nano：^X 缩写键 + 键宽对齐网格，窄屏自动降列不截断）。
// 用 nano 那套 ^X 记法让键更短、每行能并列多项；帮助文档里仍写 Ctrl+X 全称。
func (m *tuiModel) tipHints(listMode, showDetail bool) []keyHint {
	if m.ph == phRename {
		return []keyHint{{"Enter", "生效"}, {"Esc", "取消"}}
	}
	if listMode {
		return []keyHint{
			{"↑↓", "选命令"}, {"Enter", "执行"}, {"Esc", "返回"}, {"^Q", "退出"},
		}
	}
	common := []keyHint{{"^L", "日志"}, {"^Q", "退出"}, {"F1", "帮助"}}
	if m.view == ViewCategory {
		return []keyHint{
			{"↑↓", "选目录"}, {"Enter", "进入"}, {"^N", "进入选中"},
			{"^B", "返回上级"}, {"打字", "过滤"},
		}
	}
	// 命令浏览层固定 9 项，三行三列整齐居中（顶部搜索框已提示检索，不再重复列"打字检索"）。
	// 文案按项目要求压短：字数相近的归一列、列宽接近、紧凑省屏（"执行/打印"→"执行"等）。
	hints := []keyHint{
		{"↑↓", "选命令"}, {"Enter", "执行"}, {"数字", "跳序"},
		{"^K", "复制"}, {"^B", "返回"},
	}
	if showDetail {
		hints = append(hints, keyHint{"^U/^F", "滚动"})
	}
	return append(hints, common...)
}

// detailBody 生成选中项的完整详情正文（参照源码 view_detail.go：标签/描述/命令，可不要分类）。
// 命令多行完整保留，由 renderDetailBox 负责滚动窗口。
func (m *tuiModel) detailBody(w int) string {
	kv := lipgloss.NewStyle().Foreground(cLabel).Bold(true) // 字段标题（标签/描述/命令）：紫
	val := lipgloss.NewStyle().Foreground(cDesc)            // 普通值：灰
	cmdVal := lipgloss.NewStyle().Foreground(cCmd)          // 命令正文：蓝（高亮区分）
	title := lipgloss.NewStyle().Foreground(cTitle).Bold(true).Render("─ 命令详情 ─")
	head := title
	// 临时消息优先显示在详情框首行
	if m.msg != "" && time.Since(m.msgTime) < 4*time.Second {
		col := cErr
		if m.msgOK {
			col = cOK
		}
		head = title + "   " + lipgloss.NewStyle().Foreground(col).Render(clipRunes(m.msg, w-16))
	}
	rs := m.rows()
	if len(rs) == 0 || m.sel < 0 || m.sel >= len(rs) {
		return head + "\n" + val.Render("未选中条目   ↑↓ 选择")
	}
	r := rs[m.sel]
	if r.kind != "cmd" {
		// 目录/全库/斜杠：给出该层说明（无命令详情）
		desc := r.title
		if r.sub != "" {
			desc += " · " + r.sub
		}
		return head + "\n" + kv.Render("【当前】") + " " + val.Render(clipRunes(desc, w-10)) +
			"\n" + val.Render("Enter 进入/执行   选到命令后这里显示完整详情")
	}
	it := m.cur[r.ref]
	var b strings.Builder
	b.WriteString(head + "\n")

	// writeField 统一渲染「【标签】值」这类字段：首行带标签，续行按标签显示宽度对齐，
	// 值按显示宽度折行、完整保留，绝不截断丢字，也绝不出现续行顶格错位。
	writeField := func(label string, text string, style lipgloss.Style) {
		lb := kv.Render(label) + " "
		indent := strings.Repeat(" ", dispW(label)+1) // 续行缩进 = 标签显示宽度 + 1 空格
		avail := w - dispW(label) - 1
		if avail < 8 {
			avail = 8
		}
		first := true
		for _, ln := range wrapRunes(text, avail) {
			if first {
				b.WriteString(lb + style.Render(ln) + "\n")
				first = false
			} else {
				b.WriteString(indent + style.Render(ln) + "\n")
			}
		}
	}

	writeField("【标签】", it.Label, val)
	desc := it.Desc
	if strings.TrimSpace(desc) == "" {
		desc = "-"
	}
	writeField("【描述】", desc, val)
	body := strings.TrimSpace(it.Command)
	if body == "" {
		body = "-"
	}
	// 命令可多行：逐物理行折行，首物理行带【命令】标签，其余物理行及折行续行统一缩进对齐。
	cmdIndent := strings.Repeat(" ", dispW("【命令】")+1)
	avail := w - dispW("【命令】") - 1
	if avail < 8 {
		avail = 8
	}
	firstLine := true
	for _, raw := range strings.Split(body, "\n") {
		segs := wrapRunes(raw, avail)
		for j, seg := range segs {
			if firstLine && j == 0 {
				b.WriteString(kv.Render("【命令】") + " " + cmdVal.Render(seg) + "\n")
			} else {
				b.WriteString(cmdIndent + cmdVal.Render(seg) + "\n")
			}
		}
		firstLine = false
	}
	return strings.TrimRight(b.String(), "\n")
}

// renderDetailBox 渲染圆角详情框：固定内容高度 + 右侧滚动条，内容超出时按 Ctrl+U/Ctrl+F 滚动。
func (m *tuiModel) renderDetailBox(body string, contentH, boxW int) string {
	lines := strings.Split(body, "\n")
	maxStart := len(lines) - contentH
	if maxStart < 0 {
		maxStart = 0
	}
	if m.detailScroll > maxStart {
		m.detailScroll = maxStart
	}
	if m.detailScroll < 0 {
		m.detailScroll = 0
	}
	bar := scrollBar(len(lines), contentH, m.detailScroll)
	bodyW := boxW - 4
	out := make([]string, 0, contentH)
	for i := 0; i < contentH; i++ {
		line := ""
		if idx := m.detailScroll + i; idx < len(lines) {
			line = lines[idx]
		}
		line = padRight(line, bodyW)
		if i < len(bar) && bar[i] != " " {
			line += " " + lipgloss.NewStyle().Foreground(cScroll).Bold(true).Render(bar[i])
		} else {
			line += "  "
		}
		out = append(out, line)
	}
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).BorderForeground(cDetail).
		Width(boxW).
		Render(strings.Join(out, "\n"))
}

// renderInputModal 就地输入弹窗（居中 modal）：新建/改名/填参不占用顶部搜索框。
func (m *tuiModel) renderInputModal(w, h int) string {
	label := ""
	if len(m.prompts) > 0 {
		label = m.prompts[0].label
	}
	// 宽度自适应屏幕：外层 Width(outer) + 左右 border(2) = 总宽 outer+2。
	// 外层内容区 = outer - 左右 padding(4) = outer-4；内层输入框总宽 = fieldW+2 须 ≤ outer-4。
	// 取 outer = min(48, w-4)，窄屏也不溢出；所有内层宽度据此推导，杜绝边框折行。
	outer := 48
	if w-4 < outer {
		outer = w - 4
	}
	if outer < 10 {
		outer = 10
	}
	contentW := outer - 4 // 外层内容区（去掉左右 padding）
	if contentW < 4 {
		contentW = 4
	}
	title := lipgloss.NewStyle().Foreground(cWarn).Bold(true).Render("请输入")
	// label 按内容区宽度折行，长提示（如编辑命令体）在窄屏也不越界。
	var labelLines []string
	for _, ln := range strings.Split(label, "\n") {
		labelLines = append(labelLines, wrapRunes(ln, contentW)...)
	}
	var labelStr strings.Builder
	for _, ln := range labelLines {
		labelStr.WriteString(lipgloss.NewStyle().Foreground(cDir).Render(clipRunes(ln, contentW)) + "\n")
	}
	// 内层输入框总宽 = fieldW + 左右 border(2) ≤ contentW，故 fieldW = contentW - 2。
	ti := m.search
	ti.Placeholder = "" // label 已在上方显示，框内不重复
	fieldW := contentW - 2
	if fieldW < 4 {
		fieldW = 4
	}
	ti.Width = fieldW
	field := labelStr.String() +
		lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cFocus).
			Width(fieldW).Render(ti.View())
	hint := lipgloss.NewStyle().Foreground(cDesc).Render(clipRunes("回车确认 · Esc 取消", contentW))
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).BorderForeground(cWarn).
		Padding(1, 2).Width(outer).
		Render(title + "\n\n" + field + "\n\n" + hint)
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, box)
}

// cHelpColor 帮助行颜色。
func cHelpColor() lipgloss.TerminalColor { return cDesc }

// renderExecutionResult 执行结果视图（Ctrl+L，照源码 viewOutput）：
// 顶部标题 + 退出码/耗时状态栏（醒目）+ 终端输出正文（可滚动）+ 底部提示。
// 直接显示命令执行后的真实返回——成功/失败、报错、终端输出，不做成日期列表。
func (m *tuiModel) renderExecutionResult(boxW, h int) string {
	inner := boxW - 4
	if inner < 20 {
		inner = 20
	}
	// 解析日志正文：退出码、耗时、命令、标签，用于顶部状态栏。
	exitCode, cost, cmd, label := parseLogSummary(m.outputBody)

	// 顶部标题 + 退出码状态栏。
	var head strings.Builder
	head.WriteString("  " + lipgloss.NewStyle().Foreground(cTitle).Bold(true).Render(m.outputTitle) + "\n")
	status := "退出码 " + exitCode
	if exitCode == "0" {
		status += " 成功"
	} else if exitCode != "" {
		status += " 失败"
	}
	if cost != "" {
		status += "   |   耗时 " + cost
	}
	if label != "" {
		status = label + "   |   " + status
	}
	statusColor := cOK
	if exitCode != "0" && exitCode != "" {
		statusColor = cErr
	}
	head.WriteString("  " + lipgloss.NewStyle().Foreground(statusColor).Bold(true).Render(status))
	if cmd != "" {
		head.WriteString("\n  " + lipgloss.NewStyle().Foreground(cDesc).Render("命令: "+clipRunes(cmd, inner-4)))
	}
	head.WriteString("\n" + lipgloss.NewStyle().Foreground(cDesc).Render(strings.Repeat("─", inner)))

	// 正文：日志原文（===== 时间 | 标签 / 命令 / 退出码 / 输出 全在里面），按屏宽裁行、可滚动。
	body := strings.ReplaceAll(m.outputBody, "\r\n", "\n")
	lines := strings.Split(body, "\n")
	// 预留：标题行数 + 底部提示 1 行 + 上下边框。
	headLines := strings.Count(head.String(), "\n") + 1
	view := h - headLines - 3
	if view < 1 {
		view = 1
	}
	maxScroll := len(lines) - view
	if maxScroll < 0 {
		maxScroll = 0
	}
	scroll := m.outputScroll
	if scroll < 0 {
		scroll = 0
	}
	if scroll > maxScroll {
		scroll = maxScroll
	}
	end := scroll + view
	if end > len(lines) {
		end = len(lines)
	}
	var out strings.Builder
	out.WriteString(head.String())
	out.WriteString("\n")
	for _, ln := range lines[scroll:end] {
		out.WriteString("  " + clipRunes(ln, inner-4) + "\n")
	}
	// 底部提示：仿 nano 一行，切日期 + 滚动 + 返回。
	hint := "↑↓ 滚动   ^U/^F 翻页"
	if len(m.logDays) > 1 {
		hint += "   ←/→ 日期(" + itoa(m.logCursor+1) + "/" + itoa(len(m.logDays)) + ")"
	}
	hint += "   Esc 返回"
	out.WriteString(lipgloss.NewStyle().Foreground(cHelpColor()).Render("  " + clipRunes(hint, inner-4)))
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cFocus).
		Width(inner).Render(strings.TrimRight(out.String(), "\n"))
}

// parseLogSummary 从日志正文提取最近一条的退出码、耗时、命令、标签（用于状态栏）。
func parseLogSummary(body string) (exitCode, cost, cmd, label string) {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	for _, ln := range lines {
		s := strings.TrimSpace(ln)
		if strings.HasPrefix(s, "退出码:") {
			// 形如 "退出码: 0 | 耗时: 1.2s"
			rest := strings.TrimSpace(strings.TrimPrefix(s, "退出码:"))
			parts := strings.Split(rest, "|")
			exitCode = strings.TrimSpace(parts[0])
			if len(parts) > 1 {
				c := strings.TrimSpace(parts[1])
				cost = strings.TrimSpace(strings.TrimPrefix(c, "耗时:"))
			}
		} else if strings.HasPrefix(s, "命令:") {
			cmd = strings.TrimSpace(strings.TrimPrefix(s, "命令:"))
		} else if strings.HasPrefix(s, "=====") {
			// 取最后一个 ===== 头（最新一条）的标签，与退出码/命令保持一致。
			rest := strings.TrimSpace(strings.Trim(s, "="))
			if i := strings.Index(rest, "|"); i > 0 {
				label = strings.TrimSpace(rest[i+1:])
			}
		}
	}
	return
}

// renderBox 渲染一个覆盖层盒子。
func (m *tuiModel) renderBox(title, body string, innerW, h, scroll int, color lipgloss.Color) string {
	// 先把正文折行成完整的行数组（完整显示不截断），续行缩进对齐正文起点。
	boxInner := innerW - 4
	if boxInner < 8 {
		boxInner = 8
	}
	var lines []string
	for _, ln := range strings.Split(body, "\n") {
		indent := ""
		for _, r := range ln {
			if r == ' ' || r == '\t' {
				indent += string(r)
			} else {
				break
			}
		}
		wrapped := wrapRunes(ln, boxInner)
		for i, wl := range wrapped {
			if i == 0 {
				lines = append(lines, "  "+wl)
			} else {
				lines = append(lines, "  "+indent+strings.TrimLeft(wl, " \t"))
			}
		}
	}

	// 可视正文行数：框高扣除标题/分隔线/上下边框的开销。
	view := h - 4
	if view < 1 {
		view = 1
	}
	needHint := len(lines) > view
	if needHint {
		view-- // 留一行给底部滚动提示
	}
	// 夹取滚动偏移：0 .. maxScroll（保证末尾页可见）。
	maxScroll := len(lines) - view
	if maxScroll < 0 {
		maxScroll = 0
	}
	if scroll < 0 {
		scroll = 0
	}
	if scroll > maxScroll {
		scroll = maxScroll
	}
	end := scroll + view
	if end > len(lines) {
		end = len(lines)
	}

	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Foreground(color).Bold(true).Render("  " + title))
	b.WriteString("\n")
	b.WriteString(lipgloss.NewStyle().Foreground(cDesc).Render(strings.Repeat("─", innerW)))
	b.WriteString("\n")
	for _, ln := range lines[scroll:end] {
		b.WriteString(ln + "\n")
	}
	if needHint {
		pct := 0
		if maxScroll > 0 {
			pct = scroll * 100 / maxScroll
		}
		b.WriteString(lipgloss.NewStyle().Foreground(cDesc).Render(
			fmt.Sprintf("  ── %d/%d 行 · %d%% · Ctrl+U/F 滚动 · Esc 返回 ──", end, len(lines), pct)))
	} else {
		b.WriteString(lipgloss.NewStyle().Foreground(cDesc).Render("  ── Esc 返回 ──"))
	}
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).BorderForeground(color).
		Width(innerW).Render(b.String())
}

// renderRow 渲染列表一行：
//   - 目录：只显示分类名称（无图标、无编号、无计数）
//   - 命令：序号 + 标签 + 具体命令
//   - 斜杠：/cmd + 说明（无序号）
//
// 样式：选中行整行高亮背景 + 前景 + 加粗（源码同款，8色终端也醒目）；
// 未选中行按语义分段着色：序号灰、标签紫、命令蓝、目录青、斜杠青。
func (m *tuiModel) renderRow(r row, selected bool, w int) string {
	var plain string
	var segs []struct {
		text  string
		color lipgloss.TerminalColor
		bold  bool
	}
	switch r.kind {
	case "dir", "all":
		plain = r.title
		segs = []struct {
			text  string
			color lipgloss.TerminalColor
			bold  bool
		}{{r.title, cDir, false}}
	case "cmd":
		seqW, tagW := m.colWidths()
		seq := padLeft(r.num, seqW)
		name := padRight(clipRunes(r.title, tagW), tagW)
		cmdAvail := w - seqW - tagW - 4
		if cmdAvail < 8 {
			cmdAvail = 8
		}
		cmd := clipRunes(r.sub, cmdAvail)
		plain = seq + " " + name + " " + cmd
		segs = []struct {
			text  string
			color lipgloss.TerminalColor
			bold  bool
		}{{seq, cDesc, false}, {" ", cDesc, false}, {name, cLabel, true}, {" ", cDesc, false}, {cmd, cCmd, false}}
	case "slash":
		name := padRight(r.title, 5)
		plain = "  " + name + " " + r.sub
		segs = []struct {
			text  string
			color lipgloss.TerminalColor
			bold  bool
		}{{"  ", cDesc, false}, {name, cFocus, true}, {" ", cDesc, false}, {r.sub, cDesc, false}}
	}
	if selected {
		// 整行统一高亮，铺满到 w-2（源码同款：绝不用黑字）。
		line := padRight(clipRunes(plain, w-2), w-2)
		return lipgloss.NewStyle().Foreground(cSelFg).Background(cSel).Bold(true).Render(" " + line + " ")
	}
	var b strings.Builder
	for _, s := range segs {
		st := lipgloss.NewStyle().Foreground(s.color)
		if s.bold {
			st = st.Bold(true)
		}
		b.WriteString(st.Render(s.text))
	}
	return " " + b.String() + " "
}

// colWidths 按当前命令列表计算序号列、标签列宽（内容驱动，紧凑）。
func (m *tuiModel) colWidths() (seqW, tagW int) {
	seqW = len(strconv.Itoa(len(m.cur)))
	if seqW < 2 {
		seqW = 2
	}
	tagW = 6
	for _, it := range m.cur {
		if n := dispW(it.Label); n > tagW {
			tagW = n
		}
	}
	if tagW > 24 {
		tagW = 24
	}
	return seqW, tagW
}

// slashHelpText 斜杠命令帮助正文（按层列出：当前是哪层就显示哪层的操作）。
// 每行短、列对齐，窄屏由 renderBox 自动折行，完整不截断。
func slashHelpText() string {
	return strings.Join([]string{
		"执行视图 · 只检索与执行；维护请用终端 ne。",
		"",
		"启动模式",
		"  n      选中命令后终端接管执行",
		"  np     面板内捕获执行，执行完回面板可继续",
		"  p      只打印命令，不执行",
		"",
		"目录层（选中目录）",
		"  ↑↓     选目录",
		"  Enter  进入目录",
		"  Ctrl+N 进入选中目录",
		"  Ctrl+B 返回上级",
		"  打字    按目录名过滤",
		"",
		"命令层（选中命令）",
		"  ↑↓     选命令",
		"  Enter  执行/打印选中命令",
		"  Ctrl+K 复制命令体",
		"  数字    跳到该序号命令",
		"  打字    在本分类内模糊检索",
		"",
		"通用",
		"  Ctrl+L 查看执行日志（按天）",
		"  F1 /h  本帮助（Ctrl+U/F 滚动，Esc 返回）",
		"  Ctrl+Q /q 退出",
		"  Esc    清空输入/返回（软键盘）",
	}, "\n")
}

// ---- 辅助 ----

// isAllDigits 判断字符串是否全为 ASCII 数字且非空。
func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// scrollBar 生成单列滚动条：只在滑块中心行放一个 ▌（避免连成竖线，源码同款）。
func scrollBar(total, visible, start int) []string {
	out := make([]string, visible)
	for i := range out {
		out[i] = " "
	}
	if visible < 1 || total <= visible || total-visible <= 2 {
		return out
	}
	barH := visible * visible / total
	if barH < 1 {
		barH = 1
	}
	if barH > visible-1 {
		barH = visible - 1
	}
	maxStart := total - visible
	pos := 0
	if maxStart > 0 {
		pos = start * (visible - barH) / maxStart
	}
	mid := pos + barH/2
	if mid >= visible {
		mid = visible - 1
	}
	out[mid] = "▌" // 半角左块，仅此一行可见
	return out
}

// dispW 返回字符串的终端显示宽度（中文/全角占 2 列，ANSI 转义不计入）。
// 所有列宽/对齐/折行都走这里，避免中文按 rune 当 1 列导致列错位。
func dispW(s string) int { return lipgloss.Width(s) }

func clipRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if dispW(s) <= max {
		return s
	}
	// 按显示宽度截断，末尾留 1 列给省略号，绝不切出半个宽字符。
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := runewidth.RuneWidth(r)
		if w+rw > max-1 {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	return b.String() + "…"
}

// wrapRunes 按显示宽度折行，返回纯文本行（不含缩进），完整保留所有字符不截断。
// 缩进由调用方按字段前缀宽度统一控制，确保续行与字段正文严格对齐。
func wrapRunes(s string, width int) []string {
	if width <= 0 {
		width = 40
	}
	rs := []rune(s)
	if len(rs) == 0 {
		return []string{""}
	}
	out := make([]string, 0, len(rs)/width+1)
	line := make([]rune, 0, width)
	curW := 0
	for _, r := range rs {
		rw := runewidth.RuneWidth(r)
		if curW+rw > width && len(line) > 0 {
			out = append(out, string(line))
			line = line[:0]
			curW = 0
		}
		line = append(line, r)
		curW += rw
	}
	out = append(out, string(line))
	return out
}

func padRight(s string, n int) string {
	w := dispW(s)
	if w >= n {
		return s
	}
	return s + strings.Repeat(" ", n-w)
}

func padLeft(s string, n int) string {
	w := dispW(s)
	if w >= n {
		return s
	}
	return strings.Repeat(" ", n-w) + s
}
