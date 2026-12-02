#!/bin/bash
# PortTunnel for macOS 卸载脚本
# 默认会询问是否同时删除配置与授权证书；加 --keep-config 可保留。
# 用法：双击运行，或 ./uninstall.command --keep-config

set -euo pipefail

KEEP_CONFIG=0
for arg in "$@"; do
  case "$arg" in
    --keep-config) KEEP_CONFIG=1 ;;
    -h|--help)
      echo "用法：$0 [--keep-config]"
      exit 0
      ;;
    *)
      echo "警告：忽略未知参数 $arg" >&2
      ;;
  esac
done

pause_exit() {
  local code="$1"
  if [[ -t 0 ]]; then
    echo
    read -r -p "按回车键关闭窗口..." _ || true
  fi
  exit "$code"
}

echo "==> 关闭正在运行的 PortTunnel"
osascript -e 'tell application "PortTunnel" to quit' >/dev/null 2>&1 || true
pkill -x PtunnelShell >/dev/null 2>&1 || true
pkill -x ptunnel-user >/dev/null 2>&1 || true
sleep 1

LAUNCH_AGENT="$HOME/Library/LaunchAgents/com.porttunnel.shell.plist"
if [[ -f "$LAUNCH_AGENT" ]]; then
  echo "==> 移除开机启动项"
  /bin/launchctl unload -w "$LAUNCH_AGENT" >/dev/null 2>&1 || true
  rm -f "$LAUNCH_AGENT"
fi

echo "==> 删除应用"
rm -rf "$HOME/Applications/PortTunnel.app"
rm -f "$HOME/Applications/PortTunnel-uninstall.command"

# pkg 安装到 /Applications；普通用户可能没有写权限，提示用 sudo 重跑。
if [[ -d "/Applications/PortTunnel.app" ]]; then
  if ! rm -rf "/Applications/PortTunnel.app" 2>/dev/null; then
    echo "警告：无法删除 /Applications/PortTunnel.app，请运行：sudo rm -rf /Applications/PortTunnel.app" >&2
  fi
fi

echo "==> 删除运行时文件"
rm -rf "$HOME/Library/Application Support/PortTunnel"
rm -rf "$HOME/Library/Logs/PortTunnel"

if [[ "$KEEP_CONFIG" -eq 0 ]]; then
  if [[ -t 0 ]]; then
    echo
    echo "是否同时删除配置、证书与本地授权信息？"
    echo "配置目录：$HOME/Library/Application Support/ptunnel-user"
    read -r -p "删除请输入 y，直接回车保留 [y/N]：" answer
    case "$answer" in
      y|Y|yes|YES) KEEP_CONFIG=0 ;;
      *) KEEP_CONFIG=1 ;;
    esac
  else
    KEEP_CONFIG=1
  fi
fi

if [[ "$KEEP_CONFIG" -eq 0 ]]; then
  echo "==> 删除配置与证书"
  rm -rf "$HOME/Library/Application Support/ptunnel-user"
else
  echo "==> 已保留配置与证书：$HOME/Library/Application Support/ptunnel-user"
fi

echo
echo "卸载完成。"
pause_exit 0