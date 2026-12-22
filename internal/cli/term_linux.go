//go:build linux

package cli

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// platformTerm · Linux 真实现：TCGETS/TCSETS raw mode + TIOCGWINSZ + poll。
type platformTerm struct {
	old unix.Termios
}

func newPlatformTerm() *platformTerm { return &platformTerm{} }

// enterRaw 进入 raw mode（原 term.go 逻辑逐字迁移）。
func (p *platformTerm) enterRaw(fd int) error {
	old, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return fmt.Errorf("无法读取终端状态: %w", err)
	}
	p.old = *old
	raw := *old
	raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	raw.Oflag &^= unix.OPOST
	raw.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cflag &^= unix.CSIZE | unix.PARENB
	raw.Cflag |= unix.CS8
	raw.Cc[unix.VMIN] = 1
	raw.Cc[unix.VTIME] = 0
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, &raw); err != nil {
		return fmt.Errorf("无法进入 raw mode: %w", err)
	}
	return nil
}

// leaveRaw 恢复原始终端。
func (p *platformTerm) leaveRaw(fd int) {
	_ = unix.IoctlSetTermios(fd, unix.TCSETS, &p.old)
}

// winsize 读取终端行列。
func (p *platformTerm) winsize(fd int) (int, int) {
	ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	if err == nil && ws.Col > 0 && ws.Row > 0 {
		return int(ws.Col), int(ws.Row)
	}
	return 0, 0
}

// byteReady 用 poll 判断 fd 在 ms 毫秒内是否可读。
func (p *platformTerm) byteReady(fd int, ms int) (bool, error) {
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	n, e := unix.Poll(fds, ms)
	if e != nil {
		return false, e
	}
	return n > 0, nil
}
