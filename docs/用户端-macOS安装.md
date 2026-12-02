# 用户端 macOS 安装与升级

本文说明 PortTunnel macOS 用户端的组成、安装、升级、卸载和自行构建方式。

## 1. 组成

macOS 用户端采用“菜单栏外壳 + 外部 sidecar”的结构：

| 组件 | 位置 | 职责 |
| --- | --- | --- |
| `PortTunnel.app` | `~/Applications/PortTunnel.app` | 原生菜单栏外壳（Swift/AppKit），负责启动、守护、重启 sidecar |
| `ptunnel-user` | `~/Library/Application Support/PortTunnel/bin/` | Go 编写的隧道进程（sidecar），实际连接服务端并映射授权代理 |
| 配置与证书 | `~/Library/Application Support/ptunnel-user/` | `config.yaml`、客户端证书、`console.token` |
| 外壳日志 | `~/Library/Logs/PortTunnel/shell.log` | 外壳启动、sidecar 退出与重启记录 |
| 本地控制台 | `http://127.0.0.1:17890/?token=...` | 在默认浏览器中打开，查看状态与配置 |

关键设计：**sidecar 不在 `.app` 包内运行**。外壳每次启动时把包内的 `Contents/Resources/ptunnel-user` 复制到
`~/Library/Application Support/PortTunnel/bin/`，之后只运行这个外部副本。这样在线升级替换二进制时不会破坏
`.app` 的代码签名；外壳本身保持不动。

> 为避免每次登录把已经在线升级过的 sidecar 覆盖回旧版本，外壳只在以下情况复制：
> 外部副本不存在；或包内文件与外部副本的大小/修改时间不同，且**包内文件更新**。
> 如果外部副本比包内新，说明它刚被在线升级过，外壳会保留它。

## 2. 分发内容

构建产物：`dist/macos/PortTunnel-<版本>-macos-universal.zip`

解压后得到 `PortTunnel-<版本>/` 目录，包含：

```
PortTunnel.app        通用二进制（arm64 + x86_64）应用
install.command       per-user 安装脚本（无需管理员）
uninstall.command     卸载脚本
README.txt            英文简要说明
SHA256SUMS.txt        校验和
```

另可选生成 `PortTunnel-<版本>.pkg`（安装到 `/Applications`，需要管理员权限）。

## 3. 安装（推荐：无需管理员）

1. 解压 zip。
2. 双击 `install.command`。若提示“无法打开，因为来自身份不明的开发者”，右键选择“打开”。
3. 脚本会：
   - 用 `shasum -a 256 -c` 校验安装包；
   - 关闭正在运行的 PortTunnel；
   - 将 `PortTunnel.app` 复制到 `~/Applications/`；
   - 清除隔离属性（`xattr -dr com.apple.quarantine`）；
   - 启动应用。
4. 菜单栏出现 **PT** 图标，默认浏览器打开本地控制台。

首次使用需要在控制台里填写服务端地址和注册令牌，完成证书签发。

### Gatekeeper 提示

本项目使用自签名证书，没有 Apple Developer ID 公证。首次启动可能被 Gatekeeper 拦截：

- 打开“系统设置 > 隐私与安全性”，在底部点“仍要打开”；或
- 在 Finder 中右键应用 → “打开” → 再点“打开”。

`install.command` 已主动清除隔离属性，通常不会再弹窗；如果从聊天工具重新下载了 `.app`，需要重新执行安装脚本。

## 4. 安装（可选：pkg）

```bash
sudo installer -pkg PortTunnel-0.5.1.pkg -target /
```

pkg 只安装 `PortTunnel.app` 到 `/Applications`。首次启动时外壳会把 sidecar 复制到当前用户的
`~/Library/Application Support/PortTunnel/bin/`，因此后续在线升级仍然不需要管理员权限。

卸载 pkg 安装的版本时，可在解压目录运行 `sudo ./uninstall.command`（脚本会同时尝试删除
`/Applications/PortTunnel.app`），或手动把 `/Applications/PortTunnel.app` 移到废纸篓，并清理
`~/Library/Application Support/PortTunnel`、`~/Library/Application Support/ptunnel-user`。

## 5. 使用

菜单栏 **PT** 图标提供：

- **打开控制台**：启动 sidecar 并等待 `127.0.0.1:17890` 就绪后打开浏览器；
- **重启隧道**：结束并重新拉起 sidecar；
- **打开配置目录**：打开 `~/Library/Application Support/ptunnel-user`；
- **开机自动启动**：写入/删除 `~/Library/LaunchAgents/com.porttunnel.shell.plist`；
- **退出**：停止 sidecar 并退出外壳。

单击图标打开菜单，双击图标直接打开控制台。

sidecar 崩溃后外壳会按 2s、4s、8s……最多 30s 的间隔自动重启；稳定运行 30 秒后重置退避。

## 6. 在线升级

1. 服务端上传对应 `darwin/arm64`、`darwin/amd64` 的升级包（管理台“客户端”页面上传，系统选 `darwin`）。
2. 用户端调用服务端 `GET /api/client/upgrade/check`（需要客户端证书），比较版本与 `release.IsUpgradeable`。
3. 确认有新版本后下载 `/api/client/upgrade/artifact`，校验 SHA256 与平台。
4. Go 进程用 `selfupdate` 替换 `~/Library/Application Support/PortTunnel/bin/ptunnel-user`，然后通过
   `syscall.Exec` 原地重启，**PID 不变**，外壳无感知。

升级不会修改 `~/Applications/PortTunnel.app`，所以不会破坏应用签名，也不需要重新安装。

## 7. 卸载

双击 `uninstall.command`，或在终端运行：

```bash
./uninstall.command              # 交互询问是否删除配置与证书
./uninstall.command --keep-config
```

脚本会：

- 退出应用并结束后台进程；
- 卸载并删除 LaunchAgent；
- 删除 `~/Applications/PortTunnel.app` 与 `~/Applications/PortTunnel-uninstall.command`（pkg 安装的 `/Applications/PortTunnel.app` 也会尝试删除，必要时用 sudo）；
- 删除 `~/Library/Application Support/PortTunnel` 与 `~/Library/Logs/PortTunnel`；
- 根据选择删除或保留 `~/Library/Application Support/ptunnel-user`（证书和配置）。

## 8. 路径速查

| 内容 | 路径 |
| --- | --- |
| 应用 | `~/Applications/PortTunnel.app` |
| sidecar | `~/Library/Application Support/PortTunnel/bin/ptunnel-user` |
| 外壳锁文件 | `~/Library/Application Support/PortTunnel/shell.lock` |
| 配置/证书/token | `~/Library/Application Support/ptunnel-user/` |
| 外壳日志 | `~/Library/Logs/PortTunnel/shell.log` |
| 开机启动 | `~/Library/LaunchAgents/com.porttunnel.shell.plist` |
| 控制台 | `http://127.0.0.1:17890` |

## 9. 自行构建

必须在 macOS 上构建（需要 Xcode Command Line Tools 提供的 `swiftc`、`xcrun`、`lipo`、`codesign`）：

```bash
# 只生成 zip
scripts/build-macos-desktop.sh

# 同时生成 pkg
scripts/build-macos-desktop.sh --pkg

# 指定版本号
VERSION=0.5.1 scripts/build-macos-desktop.sh
```

脚本会：

1. 交叉编译 `darwin/arm64` 与 `darwin/amd64` 的 `ptunnel-user`，用 `lipo` 合并为通用二进制；
2. 用 `swiftc` 分别编译 arm64 与 x86_64 外壳并合并；
3. 组装 `PortTunnel.app`；
4. 签名（默认 ad-hoc；设置 `CODESIGN_IDENTITY` 使用指定证书）；
5. 生成 `SHA256SUMS.txt`、zip，按需生成 pkg。

GitHub Actions 工作流 `.github/workflows/desktop-macos.yml` 会在 `macos-14` 上执行同样的构建并上传产物。

### 自签名

没有 Apple Developer ID 时，可用“钥匙串访问 > 证书助理 > 创建证书”生成代码签名证书（类型选“代码签名”），然后：

```bash
CODESIGN_IDENTITY="PortTunnel Self Signed" scripts/build-macos-desktop.sh

# 可选：给 pkg 签名（需要“安装程序证书”）
INSTALLER_IDENTITY="PortTunnel Installer" scripts/build-macos-desktop.sh --pkg
```

自签名应用无法通过 Apple 公证，分发时仍需用户手动允许首次启动。私钥只应保存在构建机或 CI Secret 中。

## 10. 常见问题

**Q：菜单栏没有图标？**
查看 `~/Library/Logs/PortTunnel/shell.log`，并确认 `PortTunnel.app` 已从 `~/Applications` 启动，而不是只解压未安装。

**Q：控制台打不开 / 连接被拒绝？**
侧车可能未启动。检查进程 `pgrep -fl ptunnel-user`，确认 17890 端口未被占用：
`lsof -nP -iTCP:17890 -sTCP:LISTEN`。也可在菜单里点“重启隧道”。

**Q：提示“控制台令牌无效”？**
控制台 URL 必须带 `?token=`，token 保存在 `~/Library/Application Support/ptunnel-user/console.token`。
通过菜单“打开控制台”会自动带上 token。

**Q：升级后仍是旧版本？**
确认服务端上传的 `darwin` 包架构（arm64/amd64）与机器匹配，并查看应用日志。外壳只会在包内 sidecar
更新时覆盖外部副本，不会把在线升级的版本降级。

**Q：需要 Apple 公证吗？**
内部使用可以自签名；若要对外分发并避免 Gatekeeper 提示，需要 Apple Developer ID Application 证书、
Hardened Runtime、`notarytool` 公证与 `stapler` 装订。