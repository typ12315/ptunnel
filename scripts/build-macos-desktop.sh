#!/usr/bin/env bash
# 构建 macOS 用户端分发包：PortTunnel.app（菜单栏外壳 + 外部 sidecar 释放逻辑）
#
# 必须在 macOS 上运行（需要 xcrun/swiftc/lipo/codesign/pkgbuild）。
# 用法：
#   scripts/build-macos-desktop.sh                # 生成 zip
#   scripts/build-macos-desktop.sh --pkg          # 同时生成 pkg
#   CODESIGN_IDENTITY="Developer ID Application: ..." scripts/build-macos-desktop.sh
#   INSTALLER_IDENTITY="Developer ID Installer: ..." scripts/build-macos-desktop.sh --pkg
#
# 产物：dist/macos/PortTunnel-<version>-macos-universal.zip
#       dist/macos/PortTunnel-<version>.pkg（可选）

set -euo pipefail

if [[ "$(uname -s)" != "Darwin" ]]; then
  echo "错误：该脚本必须在 macOS 上运行（当前系统：$(uname -s)）" >&2
  exit 1
fi

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd -- "$SCRIPT_DIR/.." && pwd)"
cd "$ROOT"

VERSION="${VERSION:-0.5.1}"
APP_NAME="PortTunnel"
SHELL_NAME="PtunnelShell"
SIDECAR_NAME="ptunnel-user"
BUNDLE_ID="com.porttunnel.shell"

DIST="$ROOT/dist/macos"
BUILD="$ROOT/build/macos"
SOURCE_DIR="$ROOT/desktop/macos"
INSTALLER_DIR="$SOURCE_DIR/installer"

MAKE_PKG="${MAKE_PKG:-0}"
for arg in "$@"; do
  case "$arg" in
    --pkg) MAKE_PKG=1 ;;
    --no-pkg) MAKE_PKG=0 ;;
    -h|--help)
      sed -n '2,20p' "$0"
      exit 0
      ;;
    *)
      echo "错误：未知参数 $arg" >&2
      exit 1
      ;;
  esac
done

if [[ ! -f "$SOURCE_DIR/Info.plist" ]]; then
  echo "错误：缺少 $SOURCE_DIR/Info.plist" >&2
  exit 1
fi

echo "==> 清理旧产物"
rm -rf -- "$DIST" "$BUILD"
mkdir -p -- "$DIST" "$BUILD"

echo "==> [1/6] 构建 Go sidecar（darwin arm64 + amd64）"
LDFLAGS="-s -w -X main.version=$VERSION"
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$LDFLAGS" \
  -o "$BUILD/$SIDECAR_NAME-arm64" ./cmd/ptunnel-user
CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags "$LDFLAGS" \
  -o "$BUILD/$SIDECAR_NAME-amd64" ./cmd/ptunnel-user
lipo -create -output "$BUILD/$SIDECAR_NAME" \
  "$BUILD/$SIDECAR_NAME-arm64" "$BUILD/$SIDECAR_NAME-amd64"

echo "==> [2/6] 编译 Swift 菜单栏外壳（arm64 + x86_64）"
SDK_PATH="$(xcrun --sdk macosx --show-sdk-path)"
SWIFT_SOURCES=(
  "$SOURCE_DIR/PtunnelShell/main.swift"
  "$SOURCE_DIR/PtunnelShell/AppDelegate.swift"
  "$SOURCE_DIR/PtunnelShell/SidecarManager.swift"
  "$SOURCE_DIR/PtunnelShell/AutoStart.swift"
)
for src in "${SWIFT_SOURCES[@]}"; do
  if [[ ! -f "$src" ]]; then
    echo "错误：缺少 Swift 源文件 $src" >&2
    exit 1
  fi
done

for arch in arm64 x86_64; do
  xcrun swiftc \
    -sdk "$SDK_PATH" \
    -target "${arch}-apple-macos12.0" \
    -O \
    -framework Cocoa \
    -o "$BUILD/$SHELL_NAME-$arch" \
    "${SWIFT_SOURCES[@]}"
done
lipo -create -output "$BUILD/$SHELL_NAME" \
  "$BUILD/$SHELL_NAME-arm64" "$BUILD/$SHELL_NAME-x86_64"

echo "==> [3/6] 组装 $APP_NAME.app"
APP="$BUILD/$APP_NAME.app"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp "$SOURCE_DIR/Info.plist" "$APP/Contents/Info.plist"
cp "$BUILD/$SHELL_NAME" "$APP/Contents/MacOS/$SHELL_NAME"
cp "$BUILD/$SIDECAR_NAME" "$APP/Contents/Resources/$SIDECAR_NAME"
chmod 0755 "$APP/Contents/MacOS/$SHELL_NAME" "$APP/Contents/Resources/$SIDECAR_NAME"

PLIST_BUDDY="/usr/libexec/PlistBuddy"
"$PLIST_BUDDY" -c "Set :CFBundleShortVersionString $VERSION" "$APP/Contents/Info.plist"
"$PLIST_BUDDY" -c "Set :CFBundleVersion $VERSION" "$APP/Contents/Info.plist"

echo "==> [4/6] 代码签名"
sign_target() {
  local target="$1"
  if [[ -n "${CODESIGN_IDENTITY:-}" ]]; then
    if codesign --force --timestamp --options runtime --sign "$CODESIGN_IDENTITY" "$target"; then
      return 0
    fi
    echo "警告：使用指定证书签名失败，回退为 ad-hoc 签名：$target" >&2
  fi
  codesign --force --sign - "$target" || echo "警告：ad-hoc 签名失败：$target" >&2
}

# 先签 app 内的 sidecar，再整体签 app；ad-hoc 签名不影响运行，只是无法通过 Gatekeeper 校验。
sign_target "$APP/Contents/Resources/$SIDECAR_NAME"
if [[ -n "${CODESIGN_IDENTITY:-}" ]]; then
  if ! codesign --force --timestamp --options runtime --deep --sign "$CODESIGN_IDENTITY" "$APP"; then
    echo "警告：使用指定证书签名 app 失败，回退为 ad-hoc 签名" >&2
    codesign --force --deep --sign - "$APP" || echo "警告：ad-hoc 签名失败：$APP" >&2
  fi
else
  codesign --force --deep --sign - "$APP" || echo "警告：ad-hoc 签名失败：$APP" >&2
fi

echo "==> [5/6] 生成分发包"
STAGE="$DIST/$APP_NAME-$VERSION"
mkdir -p "$STAGE"
cp -R "$APP" "$STAGE/"
cp "$INSTALLER_DIR/install.command" "$STAGE/"
cp "$INSTALLER_DIR/uninstall.command" "$STAGE/"
cp "$INSTALLER_DIR/README.txt" "$STAGE/"
chmod +x "$STAGE/install.command" "$STAGE/uninstall.command"

(
  cd "$STAGE"
  : > SHA256SUMS.txt
  for f in \
    "$APP_NAME.app/Contents/MacOS/$SHELL_NAME" \
    "$APP_NAME.app/Contents/Resources/$SIDECAR_NAME" \
    "install.command" \
    "uninstall.command" \
    "README.txt"; do
    shasum -a 256 "$f" >> SHA256SUMS.txt
  done
  shasum -a 256 -c SHA256SUMS.txt
)

ZIP="$DIST/$APP_NAME-$VERSION-macos-universal.zip"
ditto -c -k --sequesterRsrc --keepParent "$STAGE" "$ZIP"

PKG=""
if [[ "$MAKE_PKG" == "1" ]]; then
  echo "==> [6/6] 生成 pkg"
  PKG="$DIST/$APP_NAME-$VERSION.pkg"
  pkgbuild \
    --component "$APP" \
    --install-location /Applications \
    --identifier "$BUNDLE_ID" \
    --version "$VERSION" \
    "$PKG"
  if [[ -n "${INSTALLER_IDENTITY:-}" ]]; then
    if productsign --sign "$INSTALLER_IDENTITY" "$PKG" "$PKG.signed"; then
      mv "$PKG.signed" "$PKG"
    else
      echo "警告：pkg 签名失败，保留未签名安装包" >&2
      rm -f "$PKG.signed"
    fi
  fi
else
  echo "==> [6/6] 跳过 pkg（需要时加 --pkg）"
fi

echo
echo "构建完成："
ls -lh "$ZIP"
if [[ -n "$PKG" ]]; then ls -lh "$PKG"; fi
echo "应用：$APP"