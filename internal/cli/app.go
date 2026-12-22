package cli

import (
	"fmt"
	"strings"

	"np/internal/execx"
	"np/internal/logging"
)

const (
	detailMax = 6 // 底部详情区最大行数
	barLines  = 2 // 底部功能键条行数
)

// App 交互状态机。
type App struct {
	t           *Term
	data        *Data
	mode        Mode
	view        View
	curDir      string    // 目录视图当前所在目录 rel（"" = 根）
	dirSel      int       // 目录列表选中下标
	dirTop      int       // 目录列表窗口顶行下标
	cmdDir      string    // 命令视图显示的目录 rel
	allCmds     bool      // 命令视图是否"全库"（cmdDir="" 且 allCmds=true）
	cmdSel      int       // 命令选中下标
	cmdTop      int       // 命令列表窗口顶行下标
	filter      string    // 当前搜索框输入
	searchQuery string    // 已执行的检索词
	searchHits  []CmdItem // 模糊检索结果
	status      string    // 底部状态提示
	logger      *logging.Logger
	quit        bool
}

// Run 启动交互，mode 决定执行/打印。退出后恢复终端。
func Run(root string, mode Mode) error {
	d, err := LoadData(root)
	if err != nil {
		return err
	}
	t := NewTerm()
	if err := t.EnterRaw(); err != nil {
		return err
	}
	defer func() {
		t.clearScreen()
		t.showCursor()
		t.LeaveRaw()
	}()
	t.hideCursor()

	a := &App{
		t:      t,
		data:   d,
		mode:   mode,
		logger: logging.New(root + "/logs"),
	}
	a.status = a.modeTip()
	for !a.quit {
		a.render()
		k := t.ReadKey()
		a.handleKey(k)
	}
	return nil
}

// modeTip 返回模式提示文案。
func (a *App) modeTip() string {
	if a.mode == ModeExec {
		return "执行模式：选中命令后回车即在终端执行并记录日志"
	}
	return "打印模式：选中命令后回车只打印命令、不执行（只读）"
}

// handleKey 按键总分发。搜索框有输入时优先处理输入，否则按视图分发。
func (a *App) handleKey(k Key) {
	if k.Code == keyCtrlC {
		a.quit = true
		return
	}
	if k.Code == keyEsc {
		if a.filter != "" {
			a.filter = ""
			a.status = "已清除输入"
			return
		}
		a.goBack() // 逐级返回；在根目录返回时退出
		return
	}
	// 搜索框输入中：可打印字符/退格写入 filter，回车则应用检索。
	if a.filter != "" || (k.Code == keyOther && k.Rune != 0) {
		if k.Code == keyBackspace {
			r := []rune(a.filter)
			if len(r) > 0 {
				a.filter = string(r[:len(r)-1])
			}
			return
		}
		if k.Code == keyEnter {
			a.applyFilterOrSelect()
			return
		}
		if k.Code == keyOther && k.Rune != 0 {
			a.filter += string(k.Rune)
			return
		}
	}
	// 斜杠命令：以 / 开头进入（执行模式专属）。
	if k.Code == keyOther && k.Rune == '/' && a.mode == ModeExec {
		a.filter = "/"
		a.status = "斜杠命令：/n新建分类 /r重命名 /a新建子目录或命令 /d删目录或命令 | 命令列表 /e编辑 /f改文件"
		return
	}
	// 键盘快捷键（与斜杠命令等价）：Ctrl+字母（兼容 Alt 归一），执行模式专属。
	if (k.Code == keyCtrl || k.Code == keyAlt) && a.mode == ModeExec {
		if op := hotkeySlash(string(k.Rune)); op != "" {
			a.execSlash(op)
			return
		}
	}
	switch a.view {
	case ViewCategory:
		a.handleCatKey(k)
	case ViewCommand, ViewSearch:
		a.handleCmdKey(k)
	}
}

// goBack 逐级返回：命令视图→父目录浏览；目录视图→上一级；根目录→退出。
func (a *App) goBack() {
	switch a.view {
	case ViewSearch:
		a.view = ViewCategory
		a.allCmds = false
		a.cmdDir = ""
		a.status = "退出搜索结果，返回" + a.data.dirPath(a.curDir)
		return
	case ViewCommand:
		from := a.cmdDir
		if a.allCmds {
			a.curDir = ""
			a.status = "退出全库，返回根目录"
		} else {
			parent := parentRel(from)
			if a.data.dirs[parent] == nil {
				parent = "" // 祖先已不存在 → 回退到根，避免幽灵目录
			}
			a.curDir = parent
			a.dirSel, a.dirTop = a.locateDir(parent, from)
			a.status = "返回上一级：" + a.data.dirPath(parent)
		}
		// 离开命令视图：清空命令态，避免 allCmds/cmdDir 残留污染后续视图。
		a.allCmds = false
		a.cmdDir = ""
		a.view = ViewCategory
		return
	default: // ViewCategory
		if a.curDir == "" {
			a.quit = true
			return
		}
		from := a.curDir
		parent := parentRel(from)
		if a.data.dirs[parent] == nil {
			parent = ""
		}
		a.dirSel, a.dirTop = a.locateDir(parent, from)
		a.curDir = parent
		a.status = "返回上一级：" + a.data.dirPath(parent)
	}
}

// locateDir 在 parent 的目录列表里定位 child，返回 (选中, 顶行)。
// 顶行按列表高度夹紧，避免子目录较多时选中项固定在窗口首行导致后续项不可见。
func (a *App) locateDir(parent, child string) (int, int) {
	entries := a.data.dirEntries(parent)
	for i, e := range entries {
		if e.Rel == child {
			h := a.listHeight()
			top := 0
			if i >= h {
				top = i - h + 1
			}
			if len(entries) > h && top > len(entries)-h {
				top = len(entries) - h
			}
			if top < 0 {
				top = 0
			}
			return i, top
		}
	}
	return 0, 0
}

// applyFilterOrSelect 搜索框回车：斜杠命令交给处理；否则 fzf 模糊引擎全库检索。
func (a *App) applyFilterOrSelect() {
	if strings.HasPrefix(a.filter, "/") {
		a.execSlash(a.filter)
		a.filter = ""
		return
	}
	q := strings.TrimSpace(a.filter)
	a.filter = ""
	if q == "" {
		return
	}
	hits := a.data.Search(q)
	a.searchQuery = q
	a.searchHits = hits
	a.cmdSel, a.cmdTop = 0, 0
	if len(hits) > 0 {
		a.view = ViewSearch
		a.allCmds = false
		a.status = fmt.Sprintf("检索「%s」命中 %d 条（↑↓选，回车执行/打印）", q, len(hits))
	} else {
		a.status = fmt.Sprintf("检索「%s」无命中", q)
	}
}

// handleCatKey 目录浏览视图按键：↑↓选、Enter/→下钻、←返回上一级。
func (a *App) handleCatKey(k Key) {
	entries := a.data.dirEntries(a.curDir)
	n := len(entries)
	h := a.listHeight()
	switch k.Code {
	case keyUp:
		if a.dirSel > 0 {
			a.dirSel--
			a.dirTop = a.scrollUp(a.dirSel, a.dirTop)
		}
	case keyDown:
		if a.dirSel < n-1 {
			a.dirSel++
			a.dirTop = a.scrollDown(a.dirSel, a.dirTop, n, h)
		}
	case keyRight, keyEnter:
		a.enterDir(a.dirSel)
	case keyLeft:
		a.goBack()
	}
}

// enterDir 下钻选中目录项：子目录含子目录则继续展开，叶子则进入命令列表。
func (a *App) enterDir(i int) {
	entries := a.data.dirEntries(a.curDir)
	if i < 0 || i >= len(entries) {
		return
	}
	e := entries[i]
	if e.Global {
		a.allCmds = true
		a.cmdDir = ""
		a.cmdSel, a.cmdTop = 0, 0
		a.view = ViewCommand
		a.status = fmt.Sprintf("全部命令（跨目录）共 %d 条", len(a.data.allCmds))
		return
	}
	node := a.data.dirs[e.Rel]
	if node == nil {
		return
	}
	if len(node.Children) > 0 {
		// 仍有子目录：继续下钻，只显示子目录，不显示直属文件命令。
		a.curDir = e.Rel
		a.dirSel, a.dirTop = 0, 0
		a.status = fmt.Sprintf("进入 %s（%d 个子目录，继续选择）", node.Name, len(node.Children))
		return
	}
	// 叶子目录（无子目录）：显示该目录的全部直属命令。
	a.allCmds = false
	a.cmdDir = e.Rel
	a.cmdSel, a.cmdTop = 0, 0
	a.view = ViewCommand
	a.status = fmt.Sprintf("%s：%d 条命令", node.Name, len(node.Cmds))
}

// handleCmdKey 命令/搜索视图按键。
func (a *App) handleCmdKey(k Key) {
	list := a.currentCmds()
	n := len(list)
	h := a.listHeight()
	switch k.Code {
	case keyUp:
		if a.cmdSel > 0 {
			a.cmdSel--
			a.cmdTop = a.scrollUp(a.cmdSel, a.cmdTop)
		}
	case keyDown:
		if a.cmdSel < n-1 {
			a.cmdSel++
			a.cmdTop = a.scrollDown(a.cmdSel, a.cmdTop, n, h)
		}
	case keyLeft:
		a.goBack()
	case keyEnter:
		if n > 0 && a.cmdSel >= 0 && a.cmdSel < n {
			a.runSelected(list[a.cmdSel])
		}
	}
}

// runSelected 执行或打印选中命令。
func (a *App) runSelected(it CmdItem) {
	// 带参数命令：执行/打印前先填参数；填完才继续，取消则中止。
	command, ok := a.fillParams(it)
	if !ok {
		return
	}
	if a.mode == ModePrint {
		a.t.LeaveRaw()
		fmt.Printf("\n===== 打印模式（不执行）=====\n标签：%s\n分类：%s\n命令：\n%s\n", it.Label, it.Cat, command)
		fmt.Print("\n[按任意键返回]")
		a.t.readOneByteBlocking()
		a.t.EnterRaw()
		a.status = "已打印命令（未执行）"
		return
	}
	a.t.LeaveRaw()
	capFile := fmt.Sprintf("%s/.np_capture_%d", a.data.Root, a.currentPid())
	cmd := execx.HandoffCmd(command, a.data.Root, capFile)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, a.t.out, a.t.out
	fmt.Printf("\n===== 执行：%s =====\n实际命令：%s\n", it.Label, command)
	runErr := cmd.Run()
	output := execx.ReadCapture(capFile)
	_ = removeFile(capFile)
	exitCode := 0
	if cmd.ProcessState != nil {
		exitCode = cmd.ProcessState.ExitCode()
	}
	if runErr != nil && cmd.ProcessState == nil {
		fmt.Printf("[执行失败] %v\n", runErr)
	}
	_ = a.logger.Log(logging.Entry{
		Label: it.Label, Command: command, ExitCode: exitCode, Output: output,
	})
	fmt.Printf("\n[执行结束 退出码=%d，按任意键返回]\n", exitCode)
	a.t.readOneByteBlocking()
	a.t.EnterRaw()
	a.status = fmt.Sprintf("已执行并记录日志（退出码 %d）", exitCode)
}

// currentCmds 返回当前视图的命令列表。
func (a *App) currentCmds() []CmdItem {
	if a.view == ViewSearch {
		return a.searchHits
	}
	if a.allCmds {
		return a.data.allCmds
	}
	if node := a.data.dirs[a.cmdDir]; node != nil {
		return node.Cmds
	}
	return nil
}

// listHeight 当前视图列表区可显示行数。
func (a *App) listHeight() int {
	_, rows := a.t.Size()
	reserved := 2 + 1 + detailMax + 2 + barLines + 1
	h := rows - reserved
	if h < 3 {
		h = 3
	}
	return h
}

func (a *App) scrollUp(sel, top int) int {
	if sel < top {
		return sel
	}
	return top
}
func (a *App) scrollDown(sel, top, n, h int) int {
	if sel >= top+h {
		return sel - h + 1
	}
	if top > n-h && n > h {
		return n - h
	}
	return top
}
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
