# PortTunnel

PortTunnel 是一套自托管的 TCP 内网穿透与端口映射系统：客户端部署在内网，主动外连服务端建立 mTLS 隧道；服务端对外暴露代理端口，把访问流量转发到内网目标，并提供 Web 管理台、连接审计、SQL 语句审计与运行状态监控。

另外提供 **用户端（`ptunnel-user`）**：使用方在管理台被授权后，用单文件程序把服务端代理映射到本机 `127.0.0.1`，无需能访问服务端代理端口。

当前版本：**v0.5.5**

## 功能特性

- **mTLS 隧道**：强制 TLS 1.3 + 双向认证 + yamux 多路复用，客户端无需公网 IP、无需入站放行；隧道端口按 ALPN 分流，对外表现为普通 HTTP/2 长连接。
- **动态端口映射**：服务端热加载代理端口（默认 `20000-30000`），支持来源 IP 白名单、单代理连接上限与限速。
- **集中管理**：客户端注册令牌、证书签发/吊销、代理审批、启停与配置下发均可在 Web 管理台完成。
- **多用户与权限隔离**：管理台支持 `admin` / 普通用户两种角色。普通用户仅可见「仪表盘、内网客户端、用户端、端口代理」，内网客户端限自己创建或被管理员授权的，用户端与可见代理可完整管理；连接审计、SQL 审计、操作审计、用户管理、系统设置、版本管理仅管理员可用（服务端接口同步校验，越权返回 403）。管理员可新建用户、禁用账号、重置口令，并按内网客户端给用户赋权；客户端、用户端、端口代理列表均支持搜索。
- **用户端按需授权**：`ptunnel-user` 单文件程序，用户端注册后由管理员按「代理 ↔ 用户端」授权；用户端把授权代理映射到本机回环端口并**记住上次端口**（占用时自动改选并标记 `NEW`），撤销授权立即断开连接并收回本地监听；Windows 下重复启动会弹窗提示「打开控制台 / 关闭运行中的程序」。
- **在线升级**：升级包按「内网客户端 / 用户端」类型分开管理，上传各平台（amd64 / arm64 / armv7，Windows / macOS / Linux）产物与升级说明后：客户端可由管理台一键下发升级；用户端在本地控制台提示新版本并展示升级说明，点击后自动下载、校验 sha256、原地替换并重启。
- **连接审计**：记录来源 IP/端口/MAC、代理、目标地址、起止时间、双向字节与结束原因；支持 `full / sample / off`。
- **SQL 语句审计**：对绑定应用类型的代理解析明文协议，提取 MySQL/MariaDB、PostgreSQL、人大金仓 KingbaseES、SQL Server、Oracle/达梦、Redis、MongoDB 的语句或命令，按天落盘并自动压缩清理。
- **运维检测**：仪表盘展示进程 CPU、内存、线程/句柄、Goroutine、隧道会话、监听端口与所有在途转发连接（含实时上下行字节），每 5 秒刷新。
- **可观测性**：`/healthz`、Prometheus `/metrics`，可选 pprof 调试端口。
- **存储可选**：默认内嵌 SQLite，零运维；也支持 MySQL 8.0 / 5.7。

## 架构

```mermaid
flowchart LR
    U[用户 / 业务系统] -->|TCP| P[服务端代理端口<br/>20000-30000]
    P --> S[ptunnel-server<br/>隧道 8443 / 管理 9443]
    S <-->|mTLS + yamux| C[ptunnel-client<br/>部署在内网]
    C --> D[目标服务<br/>host:port]
    A[管理员浏览器] -->|HTTPS 9443| S
    US[ptunnel-user<br/>使用方本机] -->|mTLS + yamux 8443| S
    B[用户程序] -->|127.0.0.1:随机端口| US
```

| 组件               | 作用                                               | 默认端口                     |
| ------------------ | -------------------------------------------------- | ---------------------------- |
| `ptunnel-server` | 对外暴露代理端口、隧道接入、Web 管理台             | 隧道 `8443`、管理 `9443` |
| `ptunnel-client` | 内网侧主动外连服务端并执行转发                     | 无监听端口                   |
| `ptunnel-user`   | 使用方单文件程序，把被授权的代理映射到本机回环端口 | 本地 `127.0.0.1:随机`      |

## 快速开始

### 1. 启动服务端（Linux 发布包）

```bash
mkdir -p /opt/ptunnel
tar xzf ptunnel-0.5.5-linux-amd64.tar.gz -C /opt/ptunnel --strip-components=1
cd /opt/ptunnel
chmod +x ptunnel-server ptunnel-client

export PTUNNEL_ADMIN_PASSWORD='请改成强口令'
./ptunnel-server -c server.yaml
```

首次启动会在 `data/` 生成内部 CA、隧道/管理证书与 SQLite 数据库。浏览器访问 `https://<服务器IP>:9443`，使用 `admin` 与上面设置的口令登录。

### 2. 创建客户端并注册

1. 管理台 →「内网客户端」→「新建客户端」，复制弹出的注册令牌（15 分钟有效、仅显示一次）；
2. 编辑 `client.yaml`：

```yaml
server:
  addr: <服务端地址>:8443
  enroll_token: <注册令牌>
  name: web01
tunnel:
  half_close_grace: 500ms
security:
  allow_targets:
    - 10.0.0.0/8
    - 192.168.0.0/16
```

3. 启动客户端：

```bash
./ptunnel-client -c client.yaml
```

看到 `隧道已建立` 即注册成功；证书有效期 90 天，剩余不足 30 天会自动续期。

### 3. 创建代理并访问

管理台 →「端口代理」→「新建代理」：选择客户端、填写服务端端口（如 `23306`）、转发目标（如 `10.1.2.3:3306`），保存后立即监听。之后从外部访问 `<服务端IP>:23306` 即可。

客户端本地登记的代理默认为「待审批」，管理员在「端口代理」页通过后生效。

## 客户端在线升级

管理台 →「内网客户端」→「版本管理」上传各平台的客户端二进制，填写版本号与架构；随后在客户端列表中，版本低于该平台最新包的机器会显示「可升级」标记，点「升级」即可。

服务端按客户端上报的 `os + arch` 精确匹配升级包，因此同一版本需要**按架构分别上传**（`amd64` / `arm64` / `arm`）。海光 C86 等 x86_64 兼容平台使用 `amd64` 包。内网客户端与用户端使用**不同类型的升级包**，在管理台上传时选择类型即可，互不串用。

交叉编译时**务必注入版本号**，否则客户端会以 `dev` 上报（虽仍可被升级，但无法区分先后）：

```bash
V=0.5.5
GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w -X main.version=$V" -o ptunnel-client_${V}_amd64 ./cmd/ptunnel-client
GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w -X main.version=$V" -o ptunnel-client_${V}_arm64 ./cmd/ptunnel-client
GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags "-s -w -X main.version=$V" -o ptunnel-client_${V}_armv7 ./cmd/ptunnel-client
```

升级流程与约束：

- 升级包存放在 `data/releases/`，元数据（类型/版本/平台/大小/sha256/升级说明）入库；同一 `类型 + 版本 + 系统 + 架构` 只能存在一个包，覆盖前需先删除；
- 客户端下载走隧道端口的 mTLS 接口，边下边算 sha256，与指令中的值不一致立即丢弃；
- 替换采用「同目录临时文件 → 原子 rename」，失败不影响原有二进制；替换前会保留一份 `.bak` 便于回滚；
- 替换成功后自动重启：Linux / macOS 用 `syscall.Exec` 原地重启（PID 不变），Windows 先重命名运行中的旧文件再启动新进程；由桌面外壳托管时以退出码 75 交给外壳拉起；
- 客户端二进制所在目录必须可写，否则升级失败并回报原因（列表中「升级失败」可悬停查看详情）；
- 升级期间该客户端承载的代理连接会短暂中断。

## 用户端（ptunnel-user）

用户端给**使用方**使用：它不监听公网、不提供目标，只把管理员授权给它的代理映射到本机 `127.0.0.1` 的随机端口，因此服务端代理端口可以不对外开放。

### 使用流程

1. 管理台 →「用户端」→「新建用户端」，把弹出的注册令牌发给使用方；
2. 管理台 →「端口代理」，在目标代理行点「授权用户」，勾选该用户端并保存；
3. 使用方运行 `ptunnel-user`（Windows 双击即可），浏览器会自动打开本地控制台；
4. 在控制台填写**服务端地址**（`host:8443`）、**注册令牌**、名称，点「保存并重连」；
5. 连接成功后「本地映射」会列出 `代理名称 → 127.0.0.1:端口`，把业务程序指向该地址即可。

### 行为说明

- 本地监听**强制绑定 `127.0.0.1`**，代码中写死，不提供配置项；
- 端口首次由系统随机分配后**写回本地配置文件**（`listen.ports` 中 `auto: true`），下次启动优先复用；端口被占用时自动改选空闲端口、更新配置，并在控制台该行显示绿色 `NEW`；
- 手工写入的固定端口（不带 `auto`）被占用时保持报错并跳过该代理，不会擅自改端口；
- 管理员增删授权后，服务端主动推送最新列表，用户端自动建立/收回本地监听，无需重启；
- **重复启动检测**：已在运行时再次双击会弹出提示框，可选择「打开 Web 控制台」或「关闭正在运行的程序」；升级重启不会误触发该提示；
- 撤销授权时立即关闭本地监听，并断开该用户对所有代理的**活动连接**（审计结束原因为 `user_revoked`）；
- 连接审计与 SQL 审计都会额外记录 `user_id / user_name`，列表中直接显示用户端名称；来源 IP 白名单、连接数上限照常生效；
- 注册令牌用后即从配置中清除；证书 90 天，剩余不足 30 天自动续期。

### 在线升级

1. 管理台 →「用户端」→「用户端版本管理」，上传对应平台的 `ptunnel-user` 产物（Windows amd64、macOS arm64/amd64 等），填写版本号与**升级说明**；
2. 用户端打开控制台会自动检查更新（之后每 5 分钟一次），有新版本时顶部显示版本对比与升级说明；
3. 使用方点「立即升级并重启」：下载 → 校验 sha256 → 原地替换 → 自动重启，页面自动刷新到新版本；
4. 支持 Windows 与 macOS；升级期间该用户的活动连接会短暂中断，失败时保留原二进制并在日志中给出原因。

### 配置与证书位置

| 平台    | 目录                                            |
| ------- | ----------------------------------------------- |
| Windows | `%APPDATA%\ptunnel-user\`                     |
| macOS   | `~/Library/Application Support/ptunnel-user/` |
| Linux   | `~/.config/ptunnel-user/`                     |

目录内包含 `config.yaml`（服务端地址、名称与本地端口记录）、`ca.pem`、`user.crt`、`user.key`。命令行参数：`-config <路径>`、`-console-addr 127.0.0.1:端口`、`-no-browser`。

### 构建

```powershell
# Windows 开发机：交叉编译 windows amd64 + macOS(arm64/amd64) + linux
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/build-user.ps1 -Version 0.5.5
```

```bash
# macOS / Linux 开发机
VERSION=0.5.5 ./scripts/build-user.sh
```

产物输出到 `dist/user/`，并生成 `checksums.txt`。程序为纯 Go 单文件（`CGO_ENABLED=0`），无需安装运行时；macOS 首次运行若被 Gatekeeper 拦截，右键「打开」或执行 `xattr -dr com.apple.quarantine <文件>`。

## Docker 部署

仓库根目录提供多阶段 [Dockerfile](Dockerfile)，运行镜像为非 root、Alpine、含健康检查。

```bash
docker build -t ptunnel-server:0.5.5 --build-arg VERSION=0.5.5 .

docker run -d --name ptunnel-server \
  -p 8443:8443 \
  -p 9443:9443 \
  -p 23306:23306 \
  -v /opt/ptunnel/data:/opt/ptunnel/data \
  -e PTUNNEL_ADMIN_PASSWORD='请改成强口令' \
  ptunnel-server:0.5.5
```

说明：

- `8443` 为隧道端口，`9443` 为管理台；代理端口需按实际规则**逐个 `-p` 映射**（`EXPOSE 20000-30000` 仅作声明）。
- 务必挂载 `/opt/ptunnel/data`：内部 CA、证书、SQLite、SQL 审计文件都在这里；`data/ca.key` 需离线备份。
- 镜像内 Web 管理台已预构建并嵌入二进制；修改前端源码后需先 `npm run build` 再构建镜像。

## 配置说明

### server.yaml（常用项）

| 配置                              | 默认               | 说明                                                   |
| --------------------------------- | ------------------ | ------------------------------------------------------ |
| `server.tunnel_addr`            | `0.0.0.0:8443`   | 隧道接入与证书注册共用端口（ALPN 分流）                |
| `server.admin_addr`             | `0.0.0.0:9443`   | 管理台 HTTPS                                           |
| `server.port_range`             | `[20000, 30000]` | 允许映射的端口范围                                     |
| `server.pprof_addr`             | 空                 | 可选 pprof 调试地址（如 `127.0.0.1:6060`），留空关闭 |
| `storage.driver`                | `sqlite`         | `sqlite` / `mysql`                                 |
| `tunnel.max_streams_per_client` | `4096`           | 单客户端并发隧道流上限                                 |
| `tunnel.max_conns_per_proxy`    | `0`              | 单代理连接上限（0 不限）                               |
| `tunnel.half_close_grace`       | `500ms`          | 一端结束后等待另一方向收尾的时长，`0` 表示立即关闭   |
| `audit.conn_log_mode`           | `full`           | 连接审计 `full / sample / off`                       |
| `audit.sql_log_enabled`         | `true`           | 是否启用 SQL/命令审计（需代理绑定应用类型）            |

### client.yaml（常用项）

| 配置                        | 说明                               |
| --------------------------- | ---------------------------------- |
| `server.addr`             | 服务端隧道地址                     |
| `server.enroll_token`     | 一次性注册令牌，注册成功后可删除   |
| `tunnel.half_close_grace` | 客户端侧收尾等待，建议与服务端一致 |
| `security.allow_targets`  | 本地硬限制：只允许转发到这些网段   |
| `proxies[]`               | 本地登记的代理（需服务端审批）     |

## 从源码构建

依赖 Go 1.21+、Node.js（仅前端构建需要）。

```bash
# 前端（产物输出到 internal/server/web/dist，供 go:embed 使用）
cd web && npm install && npm run build && cd ..

# 服务端 / 客户端 / 用户端
go build -trimpath -ldflags "-s -w -X main.version=0.5.5" -o bin/ptunnel-server ./cmd/ptunnel-server
go build -trimpath -ldflags "-s -w -X main.version=0.5.5" -o bin/ptunnel-client ./cmd/ptunnel-client
go build -trimpath -ldflags "-s -w -X main.version=0.5.5" -o bin/ptunnel-user ./cmd/ptunnel-user

# 用户端多平台产物（windows / darwin / linux）
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/build-user.ps1 -Version 0.5.5

# 或使用 Makefile
make web build
make test
```

Linux 交叉编译（amd64 / arm64 / armv7）：

```bash
GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w -X main.version=0.5.5" -o dist/amd64/ptunnel-server ./cmd/ptunnel-server
GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w -X main.version=0.5.5" -o dist/arm64/ptunnel-server ./cmd/ptunnel-server
GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags "-s -w -X main.version=0.5.5" -o dist/armv7/ptunnel-server ./cmd/ptunnel-server
```

## 目录结构

```text
cmd/                服务端 / 客户端 / 用户端入口
internal/agent/     客户端：注册、隧道维持、转发
internal/selfupdate/ 跨平台自更新：下载校验、原子替换、重启
internal/useragent/ 用户端：注册、授权热更新、本地回环端口映射与端口记忆
internal/userconsole/ 用户端内置本地控制台（单文件 HTML，go:embed）
internal/server/    服务端：API、Web、隧道会话、端口监听、代理转发
internal/audit/     连接审计（异步批量落库、MAC 解析）
internal/sqllog/    SQL 审计文件写入（按天分割、gzip、保留清理）
internal/sqlparse/  MySQL/PostgreSQL/金仓/TDS/Redis/MongoDB 等协议解析
internal/release/   升级包落盘、校验、版本比较与按类型/平台选包
internal/store/     SQLite / MySQL 存储与迁移
internal/ops/       进程 CPU/内存/线程/句柄采集（Windows/Linux）
internal/tunnel/    TLS + yamux 隧道协议
desktop/            Windows 托盘外壳与 macOS 菜单栏外壳（可选）
scripts/            用户端多平台构建脚本（PowerShell / Shell）
web/                Vue 3 + Element Plus + ECharts 管理台
docs/               设计、选型、使用手册、问题处理、压测报告
packaging/systemd/  systemd 单元示例
Dockerfile          服务端镜像
```

## 监控与运维

| 接口                        | 说明                                                                            |
| --------------------------- | ------------------------------------------------------------------------------- |
| `GET /healthz`            | 数据库、在线客户端数、监听数、运行时长、审计队列                                |
| `GET /metrics`            | Prometheus 文本指标（在线客户端、监听器、活跃连接、字节数、拒绝数、审计丢弃等） |
| `GET /api/system/runtime` | 需登录。进程 CPU/内存/线程/句柄、Go 运行时、隧道会话、监听端口、在途连接明细    |
| `server.pprof_addr`       | 可选 pprof 端口，默认关闭且未鉴权，仅建议内网/本机开放                          |

## 安全建议

1. 管理台不要直接暴露公网，使用安全组/防火墙限制来源；
2. 隧道端口只放行客户端出口 IP；
3. 代理规则尽量配置来源 IP 白名单；
4. 客户端 `allow_targets` 收紧到实际需要的网段，防止横向扩散；
5. `data/ca.key` 保持 `0600` 并离线备份，不要提交到代码仓库。

## 已知限制

- 仅支持 TCP 转发，暂不支持 UDP；
- 用户端只支持 TCP 代理；本地端口会被记忆并优先复用，占用时自动改选并在控制台标记 `NEW`（手工固定的端口除外，占用时报错）；
- 用户端与客户端均支持在线升级（Linux / macOS / Windows），升级期间承载的连接会短暂中断；
- 不支持 HTTP 域名/路径级路由；
- 单机部署（SQLite / MySQL），无多节点高可用；
- MAC 地址仅在客户端/访问者与服务端同二层时可得；
- 管理台与隧道证书默认自签，生产环境建议使用可信证书；
- 短连接吞吐受客户端操作系统 TIME_WAIT 端口预算限制，短连接占比高时可调小 `half_close_grace` 或使用连接池；
- 明文数据库协议才能提取 SQL，启用 TLS 的数据库连接仅保留连接审计。

## 文档

- [总体设计](docs/01-总体设计.md)
- [技术栈选型](docs/02-技术栈选型.md)
- [使用手册](docs/03-使用手册.md)
- [问题处理](docs/04-问题处理.md)
- [压测报告](docs/05-压测报告.md)
- [用户端设计与使用](docs/06-用户端设计.md)

## 许可证

当前仓库未附带开源许可证文件；如需对外分发，请先补充合适的 LICENSE。
