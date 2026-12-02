# Windows 用户端：安装、升级与卸载

PortTunnel 的 Windows 用户端由两个进程组成，均为普通用户权限，不需要管理员：

| 文件 | 作用 |
| --- | --- |
| `PtunnelShell.exe` | 托盘外壳。单实例、开机自启、启动并守护隧道进程、内置控制台窗口 |
| `ptunnel-user.exe` | 隧道引擎。由外壳拉起，不显示窗口，把授权代理映射到 `127.0.0.1` |
| `Microsoft.Web.WebView2.*.dll`、`WebView2Loader.dll` | 内置浏览器组件，用于在 C# 窗口中承载控制台 |

本地控制台固定监听 `127.0.0.1:17890`，仅回环可访问；令牌保存在
`%APPDATA%\ptunnel-user\console.token`，外壳打开控制台时会自动附带。

安装、卸载、启动和升级重启都不会弹出黑色控制台窗口：安装/卸载使用 VBS
静默启动器，外壳与引擎均编译为 Windows GUI 子系统，引擎只由外壳以隐藏窗口
方式启动。

## 分发包内容

`dist/windows/PortTunnel-<版本>-windows-x64.zip`：

```
PtunnelShell.exe
ptunnel-user.exe
Microsoft.Web.WebView2.Core.dll
Microsoft.Web.WebView2.WinForms.dll
WebView2Loader.dll
install.vbs / install.ps1
uninstall.vbs / uninstall.ps1
README.txt
SHA256SUMS.txt
```

如构建时加 `-MSI`，`dist/windows` 下还会生成 `PortTunnel-<版本>-x64.msi`（不包含在 zip 内）。

## 安装

1. 将 zip 完整解压到本地目录，**不要**在压缩包内直接运行。
2. 双击 `install.vbs`。它会在后台静默调用安装脚本，不会弹出黑框；高级用法可
   直接运行 `install.ps1`。
3. 安装器会：
   - 用 `SHA256SUMS.txt` 校验 exe 与 WebView2 组件；
   - 结束正在运行的旧进程；
   - 复制到 `%LOCALAPPDATA%\Programs\Ptunnel`；
   - 创建开始菜单快捷方式；
   - 写入 HKCU 自启项 `PortTunnel`；
   - 在“设置 → 应用”中注册卸载入口；
   - 启动托盘外壳。
4. 托盘图标出现后，双击图标或右键菜单“打开控制台”，在独立窗口中完成注册。

无需管理员权限，不会写 `Program Files`，也不会注册系统服务。

### 内置控制台依赖

控制台由 WebView2 在 C# 窗口中显示，不再跳转系统浏览器。Windows 10/11 通常已随
Edge 安装 WebView2 Runtime；若目标机器缺失或损坏，外壳会提示并自动回退为系统浏览器，
不影响隧道功能。可手动安装运行时：

<https://developer.microsoft.com/microsoft-edge/webview2/>

### 可选参数

```powershell
# 不设开机自启
wscript.exe install.vbs -NoAutoStart

# 安装后不立即启动
wscript.exe install.vbs -NoLaunch

# 安装到自定义目录（仍为当前用户）
wscript.exe install.vbs -InstallDir "D:\Tools\PortTunnel"
```

## 可选：MSI 安装（托管分发）

`dist/windows/PortTunnel-<版本>-x64.msi` 是 per-user MSI，安装到同一目录并创建
开始菜单快捷方式。它不写入自启项，也不附带 VBS/PowerShell 安装脚本
（由 MSI 自身管理安装与卸载）；需要自启时在托盘菜单中勾选。

构建：

```powershell
powershell -ExecutionPolicy Bypass -File scripts\build-windows-desktop.ps1 -MSI
```

WiX 3.14.1 优先从 NuGet CDN 获取，失败时回退 GitHub。管理员账户在提升的终端中
执行 MSI 时，卸载信息可能注册到 HKLM（卸载需管理员）；普通用户双击安装则为
当前用户安装。日常分发仍推荐 `install.vbs`。

## 升级

**不要通过重新安装来升级。** 引擎收到服务端下发的升级指令后，通过已有的双向
TLS 通道下载新版本，校验 SHA-256 并原地替换，然后由托盘外壳自动拉起新进程：

1. 外壳以 `-parent-pid` 启动引擎，并设置环境变量 `PTUNNEL_SUPERVISED=1`；
2. 在线升级时引擎以退出码 `75` 退出，表示“请外壳重启我”；
3. 外壳收到 `75` 后立即启动新版本，避免出现两个引擎进程；
4. 若为普通崩溃，外壳按 2s → 4s → … → 30s 退避重启。

服务端必须存在对应 `windows/amd64` 的升级包（管理台上传时选择 Windows）。

## 卸载

- 双击 `uninstall.vbs`（静默，无黑框）；或
- Windows 设置 → 应用 → PortTunnel → 卸载。

默认同时删除 `%APPDATA%\ptunnel-user`（证书、配置、日志）。保留配置：

```powershell
wscript.exe uninstall.vbs -KeepConfig
```

## 路径与日志

| 内容 | 路径 |
| --- | --- |
| 程序 | `%LOCALAPPDATA%\Programs\Ptunnel` |
| 引擎配置与证书 | `%APPDATA%\ptunnel-user` |
| 引擎日志 | `%APPDATA%\ptunnel-user\logs\ptunnel-user-YYYYMMDD.log`（10 MiB × 7 滚动） |
| 外壳日志 | `%LOCALAPPDATA%\PtunnelShell\shell.log` |
| 控制台令牌 | `%APPDATA%\ptunnel-user\console.token` |

## 代码签名与 SmartScreen

当前构建**未签名**。通过钉钉/微信接收的 zip 会被打上 Mark-of-the-Web，
首次运行 `install.vbs` 时 Windows 可能提示脚本来源不可信：
选择“更多信息 → 仍要运行”。

正式分发时应：

1. 用企业自签代码签名证书对两个 exe 签名并加时间戳；
2. 在安装脚本中先导入自签根证书到 `TrustedPublisher`；
3. 或改用 EV 证书，彻底消除 SmartScreen 警告。

安装脚本不会自动改动机器信任设置。

## 常见问题

**控制台打不开 / 端口占用**

`17890` 被占用时引擎会启动失败。检查：

```powershell
netstat -ano | findstr :17890
```

结束占用进程，或修改外壳与引擎的 `-console-addr`（两者必须一致）。

**托盘图标消失但隧道仍可用**

外壳退出会结束子进程。重新运行开始菜单中的 PortTunnel。

**升级后仍是旧版本**

确认服务端已上传 `windows/amd64` 包，且版本号高于当前
`ptunnel-user.exe` 的版本；查看 `shell.log` 与引擎日志中的升级记录。

**卸载后残留**

`wscript.exe uninstall.vbs -KeepConfig` 会保留配置；手动删除 `%APPDATA%\ptunnel-user`
与 `%LOCALAPPDATA%\PtunnelShell` 即可彻底清理。

## 自行构建

```powershell
# 需要 Go 1.21+ 与 .NET Framework 4.x 自带的 csc，无需安装 .NET SDK。
# 首次构建会从 NuGet 下载 WebView2 SDK（约 10 MB）。
powershell -ExecutionPolicy Bypass -File scripts\build-windows-desktop.ps1

# 如需 MSI（会下载 WiX 3.14.1，约 41 MB，网络差时不要加）
powershell -ExecutionPolicy Bypass -File scripts\build-windows-desktop.ps1 -MSI
```

产物在 `dist/windows`：两个 exe、三个 WebView2 组件、安装/卸载脚本、
`SHA256SUMS.txt` 和 zip。运行环境需要 WebView2 Runtime；Windows 10/11 通常已随
Edge 提供，缺失时外壳自动回退到系统浏览器。