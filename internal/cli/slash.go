package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"np/internal/fsops"
)

// hotkeySlash 把 Ctrl+字母 映射为等价的斜杠命令。
// 双控制体系：每个斜杠命令都有对应键盘快捷键，两者行为完全一致。
// term.go 已把 Ctrl 字母归一为小写，这里再 ToLower 兜底 → 不分大小写。
func hotkeySlash(letter string) string {
	switch strings.ToLower(letter) {
	case "n":
		return "/n"
	case "r":
		return "/r"
	case "a":
		return "/a"
	case "d":
		return "/d"
	case "e":
		return "/e"
	case "f":
		return "/f"
	}
	return ""
}

// execSlash 处理斜杠命令。输入形如 "/n 名称" 或 "/n"（缺参数时交互提示补）。
func (a *App) execSlash(input string) {
	parts := strings.SplitN(strings.TrimSpace(input), " ", 2)
	op := strings.ToLower(parts[0]) // 斜杠命令也不分大小写
	arg := ""
	if len(parts) > 1 {
		arg = strings.TrimSpace(parts[1])
	}
	switch op {
	case "/n":
		a.slashNewCat(arg)
	case "/r":
		a.slashRename(arg)
	case "/a":
		a.slashAdd(arg)
	case "/d":
		a.slashDelete(arg)
	case "/e":
		a.slashEdit(arg)
	case "/f":
		a.slashMoveFile(arg)
	default:
		a.status = "未知斜杠命令：" + op + "（/n /r /a /d /e /f）"
	}
}

// promptLine 退出 raw，打印提示，读一行，返回后恢复 raw。
// 复用 Term.in 同一个 bufio.Reader，避免双缓冲竞争导致输入丢失。
func (a *App) promptLine(prompt string) string {
	a.t.LeaveRaw()
	fmt.Print("\n" + prompt)
	line, _ := a.t.in.ReadString('\n')
	a.t.EnterRaw()
	return strings.TrimSpace(strings.TrimRight(line, "\r\n"))
}

// promptMulti 退出 raw，读多行直到一行单独 "." 结束，返回后恢复 raw。
func (a *App) promptMulti(prompt string) string {
	a.t.LeaveRaw()
	fmt.Print("\n" + prompt + "（多行输入，单独一行 . 结束）\n")
	var lines []string
	for {
		line, err := a.t.in.ReadString('\n')
		l := strings.TrimSpace(strings.TrimRight(line, "\r\n"))
		if l == "." {
			break
		}
		lines = append(lines, l)
		if err != nil {
			break
		}
	}
	a.t.EnterRaw()
	return strings.Join(lines, "\n")
}

// confirm 退出 raw 读一个 y/N 确认。
func (a *App) confirm(prompt string) bool {
	ans := a.promptLine(prompt + " [y/N]: ")
	return strings.EqualFold(ans, "y") || strings.EqualFold(ans, "yes")
}

// revalidateNav 增删改后校验导航状态：所在目录若消失则回退到最近存在祖先或根，下标与窗口顶行都不越界。
func (a *App) revalidateNav() {
	if a.data.dirs[a.curDir] == nil {
		a.curDir = ""
	}
	if !a.allCmds && a.cmdDir != "" && a.data.dirs[a.cmdDir] == nil {
		// cmdDir 被删：逐级上溯到最近仍存在的祖先，避免幽灵目录。
		p := a.cmdDir
		for p != "" && a.data.dirs[p] == nil {
			p = parentRel(p)
		}
		a.curDir = p
		a.cmdDir = ""
		a.allCmds = false
		a.view = ViewCategory
	}
	h := a.listHeight()
	entries := a.data.dirEntries(a.curDir)
	if a.dirSel >= len(entries) {
		a.dirSel = maxInt(0, len(entries)-1)
	}
	if a.dirSel < 0 {
		a.dirSel = 0
	}
	if a.dirTop > a.dirSel {
		a.dirTop = a.dirSel
	}
	if a.dirSel >= a.dirTop+h {
		a.dirTop = a.dirSel - h + 1
	}
	list := a.currentCmds()
	if a.cmdSel >= len(list) {
		a.cmdSel = maxInt(0, len(list)-1)
	}
	if a.cmdSel < 0 {
		a.cmdSel = 0
	}
	if a.cmdTop > a.cmdSel {
		a.cmdTop = a.cmdSel
	}
	if a.cmdSel >= a.cmdTop+h {
		a.cmdTop = a.cmdSel - h + 1
	}
}

// curLevel 当前所在目录层级（根=0，顶层=1）。
func (a *App) curLevel() int {
	if n := a.data.dirs[a.curDir]; n != nil {
		return n.Level
	}
	return 0
}

// slashNewCat 在当前目录下新建子目录（/n）。根目录执行即新建一级分类。受 3 级上限约束。
func (a *App) slashNewCat(arg string) {
	if a.view != ViewCategory {
		a.status = "/n 需在目录浏览视图执行"
		return
	}
	if a.curLevel() >= MaxDirLevel {
		a.status = "目录最多 " + itoa(MaxDirLevel) + " 级：第 " + itoa(a.curLevel()) + " 级下不能再建子目录"
		return
	}
	if arg == "" {
		arg = a.promptLine("新建子目录名: ")
	}
	if arg == "" {
		a.status = "已取消"
		return
	}
	parent := filepath.Join(a.data.Root, filepath.FromSlash(a.curDir))
	if _, err := fsops.Mkdir(parent, arg); err != nil {
		a.status = "新建失败: " + err.Error()
		return
	}
	_ = a.data.Reload()
	a.revalidateNav()
	a.status = "已新建子目录: " + arg
}

// slashRename 重命名当前选中的子目录（/r）。
func (a *App) slashRename(arg string) {
	if a.view != ViewCategory {
		a.status = "/r 需在目录浏览视图选中一个子目录"
		return
	}
	entries := a.data.dirEntries(a.curDir)
	if a.dirSel < 0 || a.dirSel >= len(entries) {
		return
	}
	e := entries[a.dirSel]
	if e.Global {
		a.status = "/r 不能重命名「全部命令」入口"
		return
	}
	oldPath := filepath.Join(a.data.Root, filepath.FromSlash(e.Rel))
	if arg == "" {
		arg = a.promptLine("重命名「" + e.Name + "」→ 新名: ")
	}
	if arg == "" {
		a.status = "已取消"
		return
	}
	if _, err := fsops.Rename(oldPath, arg); err != nil {
		a.status = "重命名失败: " + err.Error()
		return
	}
	_ = a.data.Reload()
	a.revalidateNav()
	a.status = "已重命名为: " + arg
}

// slashAdd 新增：目录视图=新建子目录（/a，受3级限制）；命令视图=在该文件新增命令段。
func (a *App) slashAdd(arg string) {
	if a.view == ViewCategory {
		a.slashNewCat(arg) // 目录视图下 /a 与 /n 等价：都在当前目录建子目录
		return
	}
	list := a.currentCmds()
	if a.cmdSel < 0 || a.cmdSel >= len(list) {
		a.status = "请先选中一条命令（确定追加到哪个文件）"
		return
	}
	it := list[a.cmdSel]
	path := filepath.Join(a.data.Root, filepath.FromSlash(it.FileRel))
	tag := a.promptLine("新命令标签: ")
	if tag == "" {
		a.status = "已取消"
		return
	}
	desc := a.promptLine("描述: ")
	body := a.promptMulti("命令本体:")
	if strings.TrimSpace(body) == "" {
		a.status = "命令本体为空，已取消"
		return
	}
	_, err := fsops.AppendSegment(path, tag, desc, strings.Split(body, "\n"))
	if err != nil {
		a.status = "新增命令失败: " + err.Error()
		return
	}
	_ = a.data.Reload()
	a.revalidateNav()
	a.status = "已在 " + it.FileRel + " 新增命令: " + tag
}

// slashDelete 删除：目录视图=删选中子目录（/d）；命令视图=删选中命令段。
func (a *App) slashDelete(arg string) {
	if a.view == ViewCategory {
		entries := a.data.dirEntries(a.curDir)
		if a.dirSel < 0 || a.dirSel >= len(entries) {
			return
		}
		e := entries[a.dirSel]
		if e.Global {
			a.status = "/d 不能删除「全部命令」入口"
			return
		}
		if !a.confirm("确认删除目录「" + e.Name + "」及其下全部内容（直接删除，不可恢复）") {
			a.status = "已取消"
			return
		}
		if err := fsops.Delete(filepath.Join(a.data.Root, filepath.FromSlash(e.Rel))); err != nil {
			a.status = "删除失败: " + err.Error()
			return
		}
		a.dirSel = maxInt(0, a.dirSel-1)
		_ = a.data.Reload()
		a.revalidateNav()
		a.status = "已删除目录: " + e.Name
		return
	}
	list := a.currentCmds()
	if a.cmdSel < 0 || a.cmdSel >= len(list) {
		return
	}
	it := list[a.cmdSel]
	if !a.confirm("确认删除命令「" + it.Label + "」") {
		a.status = "已取消"
		return
	}
	path := filepath.Join(a.data.Root, filepath.FromSlash(it.FileRel))
	if err := fsops.DeleteSegment(path, it.SegIdx); err != nil {
		a.status = "删除命令失败: " + err.Error()
		return
	}
	a.cmdSel = maxInt(0, a.cmdSel-1)
	_ = a.data.Reload()
	a.revalidateNav()
	a.status = "已删除命令: " + it.Label
}

// slashEdit 编辑选中命令段（/e）。
func (a *App) slashEdit(arg string) {
	if a.view != ViewCommand {
		a.status = "/e 需在命令列表选中一条命令"
		return
	}
	list := a.currentCmds()
	if a.cmdSel < 0 || a.cmdSel >= len(list) {
		return
	}
	it := list[a.cmdSel]
	tag := a.promptLine("标签（原 " + it.Label + "，回车不改）: ")
	if tag == "" {
		tag = it.Label
	}
	desc := a.promptLine("描述（原 " + it.Desc + "，回车不改）: ")
	if desc == "" {
		desc = it.Desc
	}
	fmt.Print("\n命令本体（原内容如下，回车保留原样；输入新内容则整体替换）:\n" + it.Command + "\n")
	body := a.promptMulti("新命令本体:")
	if strings.TrimSpace(body) == "" {
		body = it.Command
	}
	path := filepath.Join(a.data.Root, filepath.FromSlash(it.FileRel))
	if err := fsops.ReplaceSegment(path, it.SegIdx, tag, desc, strings.Split(body, "\n")); err != nil {
		a.status = "编辑失败: " + err.Error()
		return
	}
	_ = a.data.Reload()
	a.revalidateNav()
	a.status = "已编辑命令: " + tag
}

// slashMoveFile 把选中命令改到另一个文件（/f）。
func (a *App) slashMoveFile(arg string) {
	if a.view != ViewCommand {
		a.status = "/f 需在命令列表选中一条命令"
		return
	}
	list := a.currentCmds()
	if a.cmdSel < 0 || a.cmdSel >= len(list) {
		return
	}
	it := list[a.cmdSel]
	curDir := filepath.Dir(filepath.Join(a.data.Root, filepath.FromSlash(it.FileRel)))
	if arg == "" {
		arg = a.promptLine("目标文件名（同目录，如 other.md）: ")
	}
	if arg == "" {
		a.status = "已取消"
		return
	}
	if filepath.Ext(arg) == "" {
		arg += ".md"
	}
	target := filepath.Join(curDir, arg)
	tag := it.Label
	desc := it.Desc
	body := strings.Split(it.Command, "\n")
	if _, err := os.Stat(target); err != nil {
		_, err = fsops.CreateFileWithSegment(curDir, arg, tag, desc, body)
		if err != nil {
			a.status = "改文件失败: " + err.Error()
			return
		}
	} else {
		if _, err := fsops.AppendSegment(target, tag, desc, body); err != nil {
			a.status = "改文件失败: " + err.Error()
			return
		}
	}
	if err := fsops.DeleteSegment(filepath.Join(a.data.Root, filepath.FromSlash(it.FileRel)), it.SegIdx); err != nil {
		a.status = "从原文件移除失败: " + err.Error()
		return
	}
	a.cmdSel = maxInt(0, a.cmdSel-1)
	_ = a.data.Reload()
	a.revalidateNav()
	a.status = "已把命令移到: " + arg
}

func (a *App) currentPid() int  { return os.Getpid() }
func removeFile(p string) error { return os.Remove(p) }
