//go:build !linux || (!amd64 && !arm64)

package cli

// embeddedNano 为 nil 表示当前平台未内嵌静态 nano（仅 linux amd64/arm64 内嵌）。
// 其它平台回退到系统 nano/vi。
var embeddedNano []byte
