#!/usr/bin/env bash
# np 构建脚本：六平台编译 + 源码包，产物输出到 dist/
# 用法：bash build.sh              编译全部平台并打源码包
#       bash build.sh linux arm64  只编译指定平台
set -euo pipefail
cd "$(dirname "$0")"

export GOPROXY="${GOPROXY:-https://goproxy.cn,https://mirrors.aliyun.com/goproxy/,direct}"
export GOSUMDB=off
export CGO_ENABLED=0

# 自动定位 go（不在 PATH 时兜底查找）
if ! command -v go >/dev/null 2>&1; then
  for d in /usr/local/go/bin /usr/lib/go/bin /usr/lib/go-*/bin /opt/go/bin "$HOME/go/bin" "$HOME/.go/bin" /mnt/workspace/go/bin; do
    [ -x "$d/go" ] && export PATH="$d:$PATH" && break
  done
fi
command -v go >/dev/null 2>&1 || { echo "错误：找不到 go，请安装或在 build.sh 顶部手动加 export PATH=/go所在目录/bin:\$PATH"; exit 1; }

OUT="dist"
VER="1.0.3"
NAME="np"
mkdir -p "$OUT"

build_one() {
  local bin="$OUT/${NAME}_${1}_${2}"
  [ "$1" = "windows" ] && bin="${bin}.exe"
  GOOS="$1" GOARCH="$2" go build -ldflags "-s -w" -o "$bin" ./cmd/np
}

src_pkg() {
  tar --exclude='*_test.go' --exclude="./$NAME" --exclude="./$OUT" --exclude='.git*' \
    -czf "$OUT/${NAME}-${VER}-src.tar.gz" .
}

if [ $# -eq 2 ]; then
  build_one "$1" "$2"
else
  build_one linux amd64
  build_one linux arm64
  build_one darwin amd64
  build_one darwin arm64
  build_one windows amd64
  build_one windows arm64
  src_pkg
fi

ls -lh "$OUT"
