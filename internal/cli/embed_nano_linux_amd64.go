//go:build linux && amd64

package cli

import _ "embed"

// embeddedNano 是随工具发布的静态 nano（linux/amd64），不依赖系统是否安装 nano。
// 由静态编译产物生成；go:embed 把二进制编进可执行文件。
//
//go:embed assets/nano_amd64
var embeddedNano []byte
