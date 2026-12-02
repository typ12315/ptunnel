#!/bin/bash
# PortTunnel for macOS 安装脚本（无需管理员权限）
# 安装位置：~/Applications/PortTunnel.app
# 安装完成后首次启动若被 Gatekeeper 拦截，请在“系统设置 > 隐私与安全性”中点“仍要打开”，
# 或对应用右键选择“打开”。

set -euo pipefail

cd "$(dirname "$0")"

APP_NAME="PortTunnel.app"
TARGET_DIR="$HOME/Applications"
TARGET="$TARGET_DIR/$APP_NAME"

pause_exit() {
  local code="$1"
  if [[ -t 0 ]]; then
    echo
    read -r -p "按回车键关闭窗口..." _ || true
  fi
  exit "$code"
}

echo "==> 校验安装包完整性"
if [[ ! -f SHA256SUMS.txt ]]; then
  echo "错误：缺少 SHA256SUMS.txt，无法校验。" >&2
  pause_exit 1
fi
if ! shasum -a 256 -c SHA256SUMS.txt; then
  echo "错误：文件校验失败，安装包可能不完整或被修改。" >&2
  pause_exit 1
fi

echo "==> 关闭正在运行的 PortTunnel"
osascript -e 'tell application "PortTunnel" to quit' >/dev/null 2>&1 || true
pkill -x PtunnelShell >/dev/null 2>&1 || true
pkill -x ptunnel-user >/dev/null 2>&1 || true
sleep 1

echo "==> 安装到 $TARGET"
mkdir -p "$TARGET_DIR"
rm -rf "$TARGET"
ditto "$APP_NAME" "$TARGET"

# 把卸载脚本放到安装目录旁边，方便用户以后直接双击卸载。
cp uninstall.command "$TARGET_DIR/PortTunnel-uninstall.command"
chmod +x "$TARGET_DIR/PortTunnel-uninstall.command"

# 清除从浏览器/聊天工具携带的隔离属性，否则自签名应用首次启动会被 Gatekeeper 拦截。
xattr -dr com.apple.quarantine "$TARGET" >/dev/null 2>&1 || true

echo "==> 启动 PortTunnel"
open "$TARGET"

echo
echo "安装完成。"
echo "菜单栏会出现 PT 图标；控制台在默认浏览器中打开。"
echo "如需卸载，双击 $TARGET_DIR/PortTunnel-uninstall.command。"
pause_exit 0