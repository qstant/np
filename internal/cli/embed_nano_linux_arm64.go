//go:build linux && arm64

package cli

import _ "embed"

// embeddedNano 是随工具发布的静态 nano（linux/arm64），不依赖系统是否安装 nano。
//
//go:embed assets/nano_arm64
var embeddedNano []byte
