package cli

// 行式 REPL 交互（纯 CLI，不开全屏 TUI）：
//   打开 n/p 即见搜索框；每屏固定三段——[结果] 带编号命令 / [分类] 可进入的子目录 / [斜杠] 管理命令。
//   同一个输入行里：打字搜索、输编号执行/打印、d序号进目录、.. 返回、/斜杠命令做真实 CRUD。
//   搜索框下方始终能看到分类目录和斜杠命令，不再是"搜完只剩光秃秃的编号列表"。

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"np/internal/fsops"
	"np/internal/logging"
	"np/internal/param"
)

// repl 一次会话的可变状态。
type repl struct {
	d        *Data
	mode     Mode
	logger   *logging.Logger
	in       *bufio.Reader
	curRel   string    // 当前所在目录（相对库根，"" = 根）
	cur      []CmdItem // 当前结果区显示的命令列表
	curLabel string    // 结果区标题
	msg      string    // 上一次操作的提示（渲染在底部）
}

// RunRepl 启动行式搜索交互。seedQuery 非空时（命令行直接带词）先执行一次搜索。
func RunRepl(root string, mode Mode, seedQuery string) error {
	d, err := LoadData(root)
	if err != nil {
		return err
	}
	r := &repl{
		d:      d,
		mode:   mode,
		logger: logging.New(root + "/logs"),
		in:     bufio.NewReader(os.Stdin),
		curRel: "",
	}
	fmt.Println("============================================================")
	fmt.Printf("  np 命令管理器  1.0.0  ·  %s\n", modeText(mode))
	fmt.Printf("  命令库: %s\n", root)
	fmt.Println("  打字搜索 · d序号进目录 · .. 返回 · /斜杠命令管理 · q 退出")
	fmt.Println("============================================================")
	if strings.TrimSpace(seedQuery) != "" {
		r.search(seedQuery)
	}
	r.render()

	for {
		fmt.Print("> ")
		line, e := r.in.ReadString('\n')
		if e != nil { // EOF / Ctrl+D
			fmt.Println()
			return nil
		}
		input := strings.TrimSpace(line)
		if input == "" {
			r.render()
			continue
		}
		low := strings.ToLower(input)
		switch {
		case low == "q", low == ":q", low == "quit", low == "/q", low == "exit":
			return nil
		case low == ":help", low == "/help", low == "h", low == "?":
			printReplHelp(r.mode)
		case low == ":list", low == "/list":
			r.cur, r.curLabel = r.d.allCmds, "全部命令"
		case input == "..":
			r.goUp()
		case strings.HasPrefix(input, "/"):
			r.slash(input)
		case isDirRef(input):
			r.enterDir(dirRefNum(input))
		case isNum(input):
			r.pickNum(num(input))
		default:
			r.search(input)
		}
		r.render()
	}
}

func modeText(mode Mode) string {
	if mode == ModePrint {
		return "打印模式 [p]"
	}
	return "执行模式 [n]"
}

// render 渲染一屏：结果区 + 分类区 + 斜杠命令提示 + 底部消息 + 输入行提示。
func (r *repl) render() {
	fmt.Println("------------------------------------------------------------")
	// [结果] 区
	if len(r.cur) == 0 {
		if r.msg == "" {
			fmt.Println("[结果] （输入关键词搜索；或从下方分类进入目录）")
		}
	} else {
		fmt.Printf("[结果] %s\n", r.curLabel)
		limit := len(r.cur)
		if limit > 30 {
			limit = 30
		}
		for i := 0; i < limit; i++ {
			it := r.cur[i]
			cmdOne := strings.ReplaceAll(strings.TrimSpace(it.Command), "\n", " ⏎ ")
			runes := []rune(cmdOne)
			if len(runes) > 64 {
				cmdOne = string(runes[:64]) + "…"
			}
			mark := ""
			if len(it.Params) > 0 {
				mark = "〈参〉"
			}
			fmt.Printf("   [%d] %s%s · %s\n       %s 〔%s〕\n", i+1, mark, it.Label, it.Desc, cmdOne, it.Cat)
		}
		if len(r.cur) > limit {
			fmt.Printf("   … 另有 %d 条，输入更精确的关键词缩小范围。\n", len(r.cur)-limit)
		}
	}
	// [分类] 区：当前目录的子目录（始终可见）
	entries := r.d.dirEntries(r.curRel)
	fmt.Printf("[分类] 位置: %s （d序号进入，.. 返回）\n", r.d.dirPath(r.curRel))
	if len(entries) == 0 {
		fmt.Println("   （当前目录无子目录）")
	} else {
		limit := len(entries)
		if limit > 20 {
			limit = 20
		}
		for i := 0; i < limit; i++ {
			e := entries[i]
			tag, hint := "", ""
			if e.Global {
				tag, hint = "〔全〕", fmt.Sprintf("%d 条", e.CmdCount)
			} else if e.ChildCount > 0 {
				tag, hint = "〔目〕", fmt.Sprintf("%d 个子目录", e.ChildCount)
			} else {
				hint = fmt.Sprintf("%d 条命令", e.CmdCount)
			}
			fmt.Printf("   [d%d] %s%s  (%s)\n", i+1, tag, e.Name, hint)
		}
	}
	// [斜杠] 提示区
	fmt.Println("[斜杠] /n名建目录 /c名建文件 /r dN新名改名 /d dN删目录 /e N编辑命令 /f N文件移动 /D N删命令 /help /q")
	if r.msg != "" {
		fmt.Println("[提示] " + r.msg)
		r.msg = ""
	}
}

// search 全库 fzf 模糊检索。
func (r *repl) search(q string) {
	r.cur = r.d.Search(q)
	r.curLabel = fmt.Sprintf("「%s」命中 %d 条", q, len(r.cur))
	if len(r.cur) == 0 {
		r.msg = fmt.Sprintf("「%s」无命中，换个词试试", q)
	}
}

// pickNum 执行/打印结果区第 n 条（带参数先填参）。
func (r *repl) pickNum(n int) {
	if len(r.cur) == 0 {
		r.msg = "当前没有结果可选"
		return
	}
	if n < 1 || n > len(r.cur) {
		r.msg = fmt.Sprintf("编号超范围（1-%d）", len(r.cur))
		return
	}
	runItem(r.d, r.cur[n-1], r.mode, r.logger, r.in)
}

// goUp 返回上一级目录。
func (r *repl) goUp() {
	if r.curRel == "" {
		r.msg = "已在根目录"
		return
	}
	r.curRel = parentRel(r.curRel)
	r.syncCurToDir()
	r.msg = "已返回: " + r.d.dirPath(r.curRel)
}

// syncCurToDir 让结果区显示当前目录的直属命令（进入/返回目录后调用）。
func (r *repl) syncCurToDir() {
	if node := r.d.dirs[r.curRel]; node != nil {
		r.cur, r.curLabel = node.Cmds, r.d.dirPath(r.curRel)+" 直属命令"
	} else {
		r.cur, r.curLabel = nil, ""
	}
}

// enterDir 进入分类区第 n 个目录（或全库入口）。
func (r *repl) enterDir(n int) {
	entries := r.d.dirEntries(r.curRel)
	if n < 1 || n > len(entries) {
		r.msg = fmt.Sprintf("d序号超范围（d1-d%d）", len(entries))
		return
	}
	en := entries[n-1]
	if en.Global {
		r.cur, r.curLabel = r.d.allCmds, "全部命令（跨目录）"
		r.msg = "已进入全库入口，共 " + strconv.Itoa(len(r.d.allCmds)) + " 条"
		return
	}
	r.curRel = en.Rel
	r.syncCurToDir()
	if node := r.d.dirs[en.Rel]; node != nil && len(node.Children) > 0 {
		r.msg = "进入 " + en.Name + "（有子目录，见下方分类）"
	} else {
		r.msg = "进入 " + en.Name
	}
}

// slash 解析并执行斜杠命令（CRUD）。参数 dN=分类区第N项，N=结果区第N条。
func (r *repl) slash(input string) {
	parts := strings.SplitN(strings.TrimSpace(input), " ", 2)
	rawOp := parts[0] // /D 需保持大写以区别于删目录的 /d
	op := strings.ToLower(rawOp)
	arg := ""
	if len(parts) > 1 {
		arg = strings.TrimSpace(parts[1])
	}
	// /D = 删除结果区命令（大写）；其它斜杠命令大小写不敏感。
	if rawOp == "/D" {
		r.delCmd(arg)
		return
	}
	switch op {
	case "/n", "/a":
		name := arg
		if name == "" {
			name = r.ask("新建子目录名: ")
		}
		r.newDir(name)
	case "/c":
		name := arg
		if name == "" {
			name = r.ask("新建命令文件名: ")
		}
		r.newFile(name)
	case "/r":
		r.renameTarget(arg)
	case "/d":
		r.deleteTarget(arg)
	case "/e":
		r.editCmd(arg)
	case "/f":
		r.moveCmd(arg)
	default:
		r.msg = "未知斜杠命令：" + op + "（/help 查看）"
	}
}

// newDir 在当前目录建子目录（受 3 级上限约束）。
func (r *repl) newDir(name string) {
	lvl := 0
	if node := r.d.dirs[r.curRel]; node != nil {
		lvl = node.Level
	}
	if lvl >= MaxDirLevel {
		r.msg = fmt.Sprintf("目录最多 %d 级：第 %d 级下不能再建子目录", MaxDirLevel, lvl)
		return
	}
	if name == "" {
		r.msg = "已取消"
		return
	}
	parent := filepath.Join(r.d.Root, filepath.FromSlash(r.curRel))
	if _, e := fsops.Mkdir(parent, name); e != nil {
		r.msg = "新建失败: " + e.Error()
		return
	}
	_ = r.d.Reload()
	r.msg = "已新建子目录: " + name
}

// newFile 在当前目录建命令文件。
func (r *repl) newFile(name string) {
	if name == "" {
		r.msg = "已取消"
		return
	}
	parent := filepath.Join(r.d.Root, filepath.FromSlash(r.curRel))
	if _, e := fsops.CreateCmdFile(parent, name); e != nil {
		r.msg = "新建失败: " + e.Error()
		return
	}
	_ = r.d.Reload()
	r.msg = "已新建命令文件: " + name
}

// resolveDirTarget 解析 /r /d 的目标：dN → 分类区第N项；空 → 当前目录自身（根不可）。
func (r *repl) resolveDirTarget(arg string) (oldPath, label string, ok bool) {
	f := strings.Fields(arg)
	if len(f) > 0 && isDirRef(f[0]) {
		n := dirRefNum(f[0])
		entries := r.d.dirEntries(r.curRel)
		if n < 1 || n > len(entries) {
			r.msg = "d序号超范围"
			return "", "", false
		}
		e := entries[n-1]
		if e.Global {
			r.msg = "不能操作「全部命令」入口"
			return "", "", false
		}
		return filepath.Join(r.d.Root, filepath.FromSlash(e.Rel)), e.Name, true
	}
	if r.curRel == "" {
		r.msg = "当前位于根目录，请先进入一个分类目录再操作"
		return "", "", false
	}
	return filepath.Join(r.d.Root, filepath.FromSlash(r.curRel)), r.d.dirPath(r.curRel), true
}

// renameTarget 重命名目录：/r dN 新名（改子目录）；/r 新名（改当前目录）。
func (r *repl) renameTarget(arg string) {
	f := strings.Fields(arg)
	var oldPath, label, name string
	if len(f) > 0 && isDirRef(f[0]) {
		var ok bool
		oldPath, label, ok = r.resolveDirTarget(f[0])
		if !ok {
			return
		}
		name = strings.TrimSpace(strings.TrimPrefix(arg, f[0]))
	} else {
		var ok bool
		oldPath, label, ok = r.resolveDirTarget("")
		if !ok {
			return
		}
		name = arg
	}
	if name == "" {
		name = r.ask("重命名「" + label + "」→ 新名: ")
	}
	if name == "" {
		r.msg = "已取消"
		return
	}
	if _, e := fsops.Rename(oldPath, name); e != nil {
		r.msg = "重命名失败: " + e.Error()
		return
	}
	// 若改的是当前目录，同步 curRel 到新路径
	if r.curRel != "" && filepath.Clean(oldPath) == filepath.Join(r.d.Root, filepath.FromSlash(r.curRel)) {
		parent := filepath.Dir(oldPath)
		r.curRel = strings.TrimPrefix(strings.TrimPrefix(filepath.Join(parent, name), r.d.Root), string(filepath.Separator))
		r.curRel = filepath.ToSlash(r.curRel)
	}
	_ = r.d.Reload()
	r.msg = "已重命名为: " + name
}

// deleteTarget 删除目录（需确认）。
func (r *repl) deleteTarget(arg string) {
	oldPath, label, ok := r.resolveDirTarget(arg)
	if !ok {
		return
	}
	if !r.confirm("确认删除「" + label + "」及其下全部内容（不可恢复）") {
		r.msg = "已取消"
		return
	}
	if err := fsops.Delete(oldPath); err != nil {
		r.msg = "删除失败: " + err.Error()
		return
	}
	// 若删的是当前目录或其祖先，退回根
	if r.curRel != "" {
		curAbs := filepath.Join(r.d.Root, filepath.FromSlash(r.curRel))
		if curAbs == oldPath || strings.HasPrefix(curAbs, oldPath+string(filepath.Separator)) {
			r.curRel = ""
		}
	}
	_ = r.d.Reload()
	r.msg = "已删除: " + label
}

// editCmd 编辑结果区第 N 条命令（标签/描述/命令体）。
func (r *repl) editCmd(arg string) {
	idx, e := strconv.Atoi(strings.TrimSpace(arg))
	if e != nil || idx < 1 || idx > len(r.cur) {
		r.msg = "用法: /e N（N 为结果区编号）"
		return
	}
	it := r.cur[idx-1]
	tag := r.askDef("标签（回车保留 "+it.Label+"）: ", it.Label)
	desc := r.askDef("描述（回车保留）: ", it.Desc)
	body := r.askDef("命令体（\\n 表示换行，回车保留原样）: ", strings.ReplaceAll(it.Command, "\n", "\\n"))
	body = strings.ReplaceAll(body, "\\n", "\n")
	path := filepath.Join(r.d.Root, filepath.FromSlash(it.FileRel))
	if err := fsops.ReplaceSegment(path, it.SegIdx, tag, desc, strings.Split(body, "\n")); err != nil {
		r.msg = "编辑失败: " + err.Error()
		return
	}
	_ = r.d.Reload()
	r.msg = "已编辑命令: " + tag
}

// moveCmd 把结果区第 N 条命令移到另一文件：/f N 文件名.md
func (r *repl) moveCmd(arg string) {
	f := strings.Fields(arg)
	if len(f) < 1 {
		r.msg = "用法: /f N 目标文件名.md"
		return
	}
	idx, e := strconv.Atoi(f[0])
	if e != nil || idx < 1 || idx > len(r.cur) {
		r.msg = "用法: /f N 目标文件名.md（N 为结果区编号）"
		return
	}
	it := r.cur[idx-1]
	target := ""
	if len(f) > 1 {
		target = strings.Join(f[1:], " ")
	} else {
		target = r.ask("目标文件名: ")
	}
	if target == "" {
		r.msg = "已取消"
		return
	}
	curDir := filepath.Dir(filepath.Join(r.d.Root, filepath.FromSlash(it.FileRel)))
	tag, desc, body := it.Label, it.Desc, strings.Split(it.Command, "\n")
	if _, err := os.Stat(filepath.Join(curDir, target)); err != nil {
		if _, err := fsops.CreateFileWithSegment(curDir, target, tag, desc, body); err != nil {
			r.msg = "移动失败: " + err.Error()
			return
		}
	} else {
		if _, err := fsops.AppendSegment(filepath.Join(curDir, target), tag, desc, body); err != nil {
			r.msg = "移动失败: " + err.Error()
			return
		}
	}
	if err := fsops.DeleteSegment(filepath.Join(r.d.Root, filepath.FromSlash(it.FileRel)), it.SegIdx); err != nil {
		r.msg = "从原文件移除失败: " + err.Error()
		return
	}
	_ = r.d.Reload()
	r.msg = "已把命令移到: " + target
}

// delCmd 删除结果区第 N 条命令（需确认）。
func (r *repl) delCmd(arg string) {
	idx, e := strconv.Atoi(strings.TrimSpace(arg))
	if e != nil || idx < 1 || idx > len(r.cur) {
		r.msg = "用法: /D N（N 为结果区编号）"
		return
	}
	it := r.cur[idx-1]
	if !r.confirm("确认删除命令「" + it.Label + "」") {
		r.msg = "已取消"
		return
	}
	path := filepath.Join(r.d.Root, filepath.FromSlash(it.FileRel))
	if err := fsops.DeleteSegment(path, it.SegIdx); err != nil {
		r.msg = "删除失败: " + err.Error()
		return
	}
	_ = r.d.Reload()
	r.msg = "已删除命令: " + it.Label
}

// runItem 执行或打印一条命令；带参数先逐项填写；执行全量记日志。
func runItem(d *Data, it CmdItem, mode Mode, logger *logging.Logger, in *bufio.Reader) {
	command, ok := fillParamsLine(it, in)
	if !ok {
		return
	}
	if mode == ModePrint {
		fmt.Println("----- 打印模式（不执行）-----")
		fmt.Printf("标签: %s\n分类: %s\n命令:\n%s\n", it.Label, it.Cat, command)
		fmt.Println("----- 未执行 -----")
		return
	}
	fmt.Printf("----- 执行: %s -----\n实际命令: %s\n", it.Label, command)
	name, prefix := shellPrefix()
	args := append(append([]string{}, prefix...), command)
	c := exec.Command(name, args...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	runErr := c.Run()
	exitCode := 0
	if c.ProcessState != nil {
		exitCode = c.ProcessState.ExitCode()
	}
	if runErr != nil && c.ProcessState == nil {
		fmt.Printf("[执行失败] %v\n", runErr)
	}
	_ = logger.Log(logging.Entry{Label: it.Label, Command: command, ExitCode: exitCode, Output: ""})
	fmt.Printf("----- 执行结束（退出码 %d），已记日志 -----\n", exitCode)
}

// fillParamsLine 行式填参：提示逐项填写，空值取消；相同提示只问一次。
func fillParamsLine(it CmdItem, in *bufio.Reader) (string, bool) {
	prompts := param.Prompts(it.Command)
	if len(prompts) == 0 {
		return it.Command, true
	}
	vals := make(map[string]string, len(prompts))
	for _, p := range prompts {
		if _, seen := vals[p]; seen {
			continue
		}
		fmt.Printf("  请填写【%s】（直接回车 = 取消）: ", p)
		line, e := in.ReadString('\n')
		if e != nil {
			return "", false
		}
		ans := strings.TrimSpace(line)
		if ans == "" {
			fmt.Println("  已取消：参数未填写，命令未执行")
			return "", false
		}
		vals[p] = ans
	}
	return param.Fill(it.Command, vals), true
}

func shellPrefix() (string, []string) {
	if runtime.GOOS == "windows" {
		return "cmd", []string{"/C"}
	}
	return "sh", []string{"-c"}
}

// 行式输入辅助。
func (r *repl) ask(prompt string) string { return r.askDef(prompt, "") }

func (r *repl) askDef(prompt, def string) string {
	fmt.Print("  " + prompt)
	line, e := r.in.ReadString('\n')
	if e != nil {
		return def
	}
	v := strings.TrimSpace(line)
	if v == "" {
		return def
	}
	return v
}

func (r *repl) confirm(prompt string) bool {
	fmt.Printf("  %s [y/N]: ", prompt)
	line, e := r.in.ReadString('\n')
	if e != nil {
		return false
	}
	a := strings.ToLower(strings.TrimSpace(line))
	return a == "y" || a == "yes"
}

func isNum(s string) bool {
	_, e := strconv.Atoi(s)
	return e == nil
}

func num(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// isDirRef: 形如 dN / DN（d 后紧接数字）。
func isDirRef(s string) bool {
	if len(s) < 2 {
		return false
	}
	c := s[0]
	if c != 'd' && c != 'D' {
		return false
	}
	return isNum(s[1:])
}

func dirRefNum(s string) int { return num(s[1:]) }

// printReplHelp 打印行式交互帮助。
func printReplHelp(mode Mode) {
	fmt.Println("----- 行式搜索帮助（纯 CLI，不开全屏 TUI）-----")
	fmt.Println("  关键词         全库 fzf 模糊检索（多关键字空格分隔，不联网、不调模型）")
	fmt.Println("  编号           执行/打印结果区第 N 条（带参数先填参）")
	fmt.Println("  d序号          进入分类区第 N 个子目录；.. 返回上一级")
	fmt.Println("  /n [名称]      在当前目录新建子目录（最多 3 级）")
	fmt.Println("  /c [名称]      在当前目录新建命令文件(.md)")
	fmt.Println("  /r dN 新名     重命名分类区第 N 个子目录；/r 新名 改当前目录")
	fmt.Println("  /d dN          删除分类区第 N 个子目录（需确认）")
	fmt.Println("  /e N           编辑结果区第 N 条命令（标签/描述/命令体）")
	fmt.Println("  /f N 文件名     把结果区第 N 条命令移到另一文件")
	fmt.Println("  /D N           删除结果区第 N 条命令（需确认）")
	fmt.Println("  :list          列出全部命令")
	fmt.Println("  /help          显示本帮助；q 退出")
	if mode == ModeExec {
		fmt.Println("  当前: 执行模式 [n] —— 选中命令真实执行并记日志")
	} else {
		fmt.Println("  当前: 打印模式 [p] —— 只打印命令，绝不执行")
	}
	fmt.Println("------------------------")
}
