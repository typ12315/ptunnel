#!/usr/bin/env bash
# 构建用户端单文件程序：Windows amd64 与 macOS / Linux 多架构，可在任意开发机上交叉编译。
set -euo pipefail

VERSION="${VERSION:-dev}"
OUT_DIR="${OUT_DIR:-dist/user}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

mkdir -p "$OUT_DIR"
export CGO_ENABLED=0

build() {
  local os="$1" arch="$2" ext=""
  [ "$os" = "windows" ] && ext=".exe"
  local name="ptunnel-user-${os}-${arch}${ext}"
  local ldflags="-s -w -X main.version=${VERSION}"
  [ "$os" = "windows" ] && ldflags="-H windowsgui ${ldflags}"
  GOOS="$os" GOARCH="$arch" go build -trimpath \
    -ldflags "$ldflags" \
    -o "${OUT_DIR}/${name}" ./cmd/ptunnel-user
  echo "built ${OUT_DIR}/${name}"
}

build windows amd64
build darwin arm64
build darwin amd64
build linux amd64
build linux arm64

if command -v sha256sum >/dev/null 2>&1; then
  (cd "$OUT_DIR" && sha256sum ptunnel-user-* > checksums.txt)
elif command -v shasum >/dev/null 2>&1; then
  (cd "$OUT_DIR" && shasum -a 256 ptunnel-user-* > checksums.txt)
fi
echo "checksums written to ${OUT_DIR}/checksums.txt"