//go:build !linux

package cli

// platformTerm · 非 Linux 平台降级 stub。
// 跨平台二进制需能编译产出；终端 raw mode / poll 依赖 Unix 终端语义，
// 非 linux 平台统一降级：raw 走行缓冲（回车提交），尺寸退回 80x24，
// byteReady 直接返回可读。核心功能在 linux 版完整可用，不受影响。

type platformTerm struct{}

func newPlatformTerm() *platformTerm { return &platformTerm{} }

// enterRaw：非 linux 降级，不切 raw（行缓冲）。

func (p *platformTerm) enterRaw(fd int) error { return nil }

// leaveRaw：无状态，空操作。
func (p *platformTerm) leaveRaw(fd int) {}

// winsize：降级取不到，回 0（上层退回 80x24）。
func (p *platformTerm) winsize(fd int) (int, int) { return 0, 0 }

// byteReady：降级为立即可读。
func (p *platformTerm) byteReady(fd int, ms int) (bool, error) { return true, nil }
