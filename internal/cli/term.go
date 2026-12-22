// Package cli 提供 DOS 工具箱式的纯命令行交互（无 bubbletea / 无 alt-screen）。
//
// 设计要点：
//   - 使用 raw mode 逐键读取，支持方向键 / Esc / 回车 / Ctrl+字母 / Alt+字母。
//   - 不切换 alt-screen：直接在当前终端用光标定位"原地重绘"，退出后不留残影。
//   - 屏幕自适应：通过 ioctl 拿终端行列，拿不到时退回默认值。
//
// 平台相关（raw mode / 窗口尺寸 / 带超时读）收敛到 term_linux.go 与 term_stub.go：
// linux 用真实现，其它平台降级 stub（可编译、功能降级，不影响 linux 版）。
package cli

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"sync"
)

// 按键语义常量。
const (
	keyUp = iota + 1
	keyDown
	keyLeft
	keyRight
	keyEnter
	keyEsc
	keyCtrlC
	keyBackspace
	keyOther // 普通可打印字符，值放 Key.Rune
	keyCtrl  // Ctrl+字母，值为字母小写 a-z（如 Ctrl+N → 'n'），放 Key.Rune
	keyAlt   // Alt 前缀字母键（兼容识别），值为字母小写 a-z，放 Key.Rune
)

// Key 一次按键解析结果。
type Key struct {
	Code int
	Rune rune
}

// Term 管理 raw mode 与原始终端状态。
type Term struct {
	fd         int
	drv        *platformTerm
	raw        bool
	in         *bufio.Reader
	mu         sync.Mutex
	out        *os.File
	cols, rows int
}

// NewTerm 绑定 stdin/stdout。
func NewTerm() *Term {
	return &Term{fd: int(os.Stdin.Fd()), in: bufio.NewReader(os.Stdin), out: os.Stdout, drv: newPlatformTerm()}
}

// EnterRaw 进入 raw mode。
func (t *Term) EnterRaw() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.raw {
		return nil
	}
	if err := t.drv.enterRaw(t.fd); err != nil {
		return err
	}
	t.raw = true
	t.refreshSize()
	return nil
}

// LeaveRaw 恢复原始终端。
func (t *Term) LeaveRaw() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.raw {
		return
	}
	t.drv.leaveRaw(t.fd)
	t.raw = false
}

// refreshSize 读取终端尺寸，拿不到时退回 80x24。
func (t *Term) refreshSize() {
	t.cols, t.rows = 80, 24
	if c, r := t.drv.winsize(t.fd); c > 0 && r > 0 {
		t.cols, t.rows = c, r
	}
}

// Size 返回当前列/行。
func (t *Term) Size() (int, int) {
	t.refreshSize()
	return t.cols, t.rows
}

// ReadKey 阻塞读取一个按键，把多字节转义序列解析为语义键。
func (t *Term) ReadKey() Key {
	b, err := t.in.ReadByte()
	if err != nil {
		return Key{Code: keyCtrlC}
	}
	if b != 0x1b {
		if b == '\r' || b == '\n' {
			return Key{Code: keyEnter}
		}
		if b == 0x03 { // Ctrl+C
			return Key{Code: keyCtrlC}
		}
		if b == 0x7f || b == 0x08 { // Backspace / DEL
			return Key{Code: keyBackspace}
		}
		if b >= 0x01 && b <= 0x1a { // Ctrl+A..Z → keyCtrl，值为字母
			return Key{Code: keyCtrl, Rune: rune('a' + b - 1)}
		}
		if b < 0x20 {
			return Key{Code: keyOther, Rune: rune(b)}
		}
		// UTF-8 多字节：读满后续字节再 decode。
		n := utf8Len(b)
		buf := []byte{b}
		for i := 1; i < n; i++ {
			if nb, e := t.in.ReadByte(); e == nil {
				buf = append(buf, nb)
			}
		}
		r := []rune(string(buf))
		if len(r) > 0 {
			return Key{Code: keyOther, Rune: r[0]}
		}
		return Key{Code: keyOther, Rune: rune(b)}
	}
	// 转义序列：读接下来的字节（用短超时避免裸 Esc 卡死）。
	seq, err := t.readEscSeq()
	if err != nil || len(seq) == 0 {
		return Key{Code: keyEsc}
	}
	// 识别到 Alt+字母键时归一为小写（如 Alt+N → keyAlt 语义的 'n'）。
	if len(seq) == 1 {
		c := seq[0]
		if c >= 'a' && c <= 'z' {
			return Key{Code: keyAlt, Rune: rune(c)}
		}
		if c >= 'A' && c <= 'Z' {
			return Key{Code: keyAlt, Rune: rune(c - 'A' + 'a')}
		}
	}
	switch {
	case seq == "[A":
		return Key{Code: keyUp}
	case seq == "[B":
		return Key{Code: keyDown}
	case seq == "[C":
		return Key{Code: keyRight}
	case seq == "[D":
		return Key{Code: keyLeft}
	case seq == "[3~":
		return Key{Code: keyOther, Rune: 0x7f} // Delete 键当退格用
	}
	// 未知转义序列（含旧 PgUp/PgDn/Home/End）：不误判为 Esc 退出，按无操作处理。
	return Key{Code: keyOther, Rune: 0}
}

// readEscSeq 读取 ESC 之后的转义序列内容。
//
// 关键（裸 Esc 不卡死）：ReadKey 读到 0x1b 后调用本函数。若此时没有后续字节
// （用户只是单独按了一下 Esc），绝不能用 VMIN=1 无限阻塞等待——那会让 Esc
// 清除/返回/退出全部失灵，直到用户再按任意键才被唤醒，且该键被误吞进序列。
// 因此后续字节改用 readByteTimed（poll 120ms 判可读）读取，超时即返回已读内容，
// 解析为 keyEsc；全程不改 termios，不影响 raw 主循环的阻塞读语义。
func (t *Term) readEscSeq() (string, error) {
	// 读取首字节：可能是 '['/'O'（CSI）、字母（Alt+字母），或超时（裸 Esc）。
	c, timedOut, err := t.readByteTimed()
	if err != nil || timedOut {
		return "", err // 裸 Esc：无后续字节，返回空 → ReadKey 解析为 keyEsc
	}
	var sb strings.Builder
	sb.WriteByte(c)
	if c == '[' || c == 'O' {
		// CSI：读到结束字母（@-~）为止，同样带超时防止半截序列卡死。
		for {
			b, to, e := t.readByteTimed()
			if e != nil || to {
				break
			}
			sb.WriteByte(b)
			if b >= 0x40 && b <= 0x7e {
				break
			}
		}
	}
	return sb.String(), nil
}

// readByteTimed 以短超时读取一个字节。返回 (字节, 是否超时, 错误)。
// 用平台层判断 fd 在 120ms 内是否可读：可读才调用 bufio.ReadByte（避免在
// bufio 里缓存超时错误导致后续读取全部失效），超时则返回 timedOut=true。
func (t *Term) readByteTimed() (byte, bool, error) {
	// 缓冲区里若已有缓存字节（bufio 预读），直接取，无需 poll。
	if t.in.Buffered() > 0 {
		b, e := t.in.ReadByte()
		return b, false, e
	}
	ready, e := t.drv.byteReady(t.fd, 120)
	if e != nil {
		return 0, false, e
	}
	if !ready {
		return 0, true, nil // 裸 Esc：超时无后续字节
	}
	b, e := t.in.ReadByte()
	return b, false, e
}

// utf8Len 根据首字节判断 UTF-8 序列长度。
func utf8Len(b byte) int {
	switch {
	case b < 0x80:
		return 1
	case b < 0xe0:
		return 2
	case b < 0xf0:
		return 3
	default:
		return 4
	}
}

// readOneByteBlocking 读一个字节（调用方此时可能已退出 raw，用回车继续）。
func (t *Term) readOneByteBlocking() {
	_, _ = t.in.ReadByte()
}

// 光标控制辅助（写 stdout，不经过 bufio）。
func (t *Term) hideCursor()     { fmt.Fprint(t.out, "\x1b[?25l") }
func (t *Term) showCursor()     { fmt.Fprint(t.out, "\x1b[?25h") }
func (t *Term) clearScreen()    { fmt.Fprint(t.out, "\x1b[2J\x1b[H") }
func (t *Term) moveTo(r, c int) { fmt.Fprintf(t.out, "\x1b[%d;%dH", r, c) }
func (t *Term) clearLine()      { fmt.Fprint(t.out, "\x1b[2K") }
