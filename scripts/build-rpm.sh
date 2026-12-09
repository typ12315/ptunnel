#!/usr/bin/env bash
# 构建 ptunnel-client 的 RPM 包。
# 需要在具备 rpmbuild 的 Linux 主机上执行（RHEL / CentOS / Fedora 等），
# Windows / macOS 无法直接构建 RPM，可在 Linux 构建机或容器中运行本脚本。
#
# 用法：
#   ./scripts/build-rpm.sh              # 构建 x86_64 与 armv7hl 两个包
#   ./scripts/build-rpm.sh -a amd64     # 仅 x86_64
#   ./scripts/build-rpm.sh -a arm -v 0.6.0 -o dist/rpm
set -euo pipefail

VERSION="${VERSION:-0.6.0}"
OUT_DIR="${OUT_DIR:-dist/rpm}"
ARCHS="${ARCHS:-all}"

usage() {
  cat <<'EOF'
用法: scripts/build-rpm.sh [选项]
  -v <版本>   写入二进制的版本号（默认 0.6.0）
  -a <架构>   amd64 | arm | all（默认 all）
  -o <目录>   RPM 输出目录（默认 dist/rpm）
  -h          显示帮助
EOF
}

while getopts ":v:a:o:h" opt; do
  case "$opt" in
    v) VERSION="$OPTARG" ;;
    a) ARCHS="$OPTARG" ;;
    o) OUT_DIR="$OPTARG" ;;
    h) usage; exit 0 ;;
    :) echo "选项 -$OPTARG 缺少参数" >&2; usage >&2; exit 1 ;;
    *) usage >&2; exit 1 ;;
  esac
done

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

if ! command -v rpmbuild >/dev/null 2>&1; then
  echo "未找到 rpmbuild：请在 RHEL/CentOS/Fedora 上安装 rpm-build 后重试。" >&2
  echo "Windows/macOS 无法直接构建 RPM，可在 Linux 构建机或容器中运行本脚本。" >&2
  exit 1
fi
if ! command -v go >/dev/null 2>&1; then
  echo "未找到 go 工具链。" >&2
  exit 1
fi

mkdir -p "$OUT_DIR"
OUT_DIR="$(cd "$OUT_DIR" && pwd)"

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

build_one() {
  local goarch="$1" rpmarch="$2" goarm="${3:-}"
  local top="$WORK/top-$rpmarch"
  mkdir -p "$top/BUILD" "$top/RPMS" "$top/SOURCES" "$top/SPECS" "$top/SRPMS"

  echo "==> 编译 ptunnel-client: linux/$goarch${goarm:+ (GOARM=$goarm)} version=$VERSION"
  if [ -n "$goarm" ]; then
    CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" GOARM="$goarm" \
      go build -trimpath -ldflags "-s -w -X main.version=$VERSION" \
      -o "$top/SOURCES/ptunnel-client" ./cmd/ptunnel-client
  else
    CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" \
      go build -trimpath -ldflags "-s -w -X main.version=$VERSION" \
      -o "$top/SOURCES/ptunnel-client" ./cmd/ptunnel-client
  fi

  install -m 0644 packaging/rpm/client.yaml "$top/SOURCES/client.yaml"
  install -m 0644 packaging/rpm/ptunnel-client.service "$top/SOURCES/ptunnel-client.service"
  cp packaging/rpm/ptunnel-client.spec "$top/SPECS/ptunnel-client.spec"

  echo "==> 构建 RPM: $rpmarch"
  rpmbuild -bb \
    --target "$rpmarch" \
    --define "_topdir $top" \
    --define "ptunnel_version $VERSION" \
    --define "_rpmdir $OUT_DIR" \
    "$top/SPECS/ptunnel-client.spec"

  echo "==> 产物:"
  find "$OUT_DIR/$rpmarch" -maxdepth 1 -name 'ptunnel-client-*.rpm' -print
}

case "$ARCHS" in
  all) build_one amd64 x86_64; build_one arm armv7hl 7 ;;
  amd64|x86_64|x86) build_one amd64 x86_64 ;;
  arm|armv7|armv7hl) build_one arm armv7hl 7 ;;
  *) echo "不支持的架构: $ARCHS（可选 amd64 / arm / all）" >&2; exit 1 ;;
esac

echo "全部完成，RPM 位于 $OUT_DIR"