# VPSGoGo 规格说明（v0.1 草案）

> 目标：用户买完 VPS，只需在 App 里粘贴 **IP + root 密码**，加固、监控、续费提醒由 VPSGoGo 完成；装服务交给用户自己的 agent，VPSGoGo 只把服务器信息读给它。

状态：草案 v0.5。开源客户端；App 不内置 AI agent，通过只读的 MCP 与 Agent Skills 让用户自己的 agent 读取 VPSGoGo 的信息（[ADR 0001](adr/0001-mcp-instead-of-built-in-agent.md)、[ADR 0002](adr/0002-read-only-mcp.md)）。

---

## 1. 产品定义

| 项目 | 决定 |
|---|---|
| 形态 | 本地桌面 App（[egoist/mygo](https://github.com/egoist/mygo)，原生 UI（mygo `ui` 包，Go 编写、GPU 绘制，无 webview）+ Go 后端，非 cgo），通过 SSH 管理 VPS |
| VPS 端 | 轻量 `gogo-agent`（Go 单二进制，systemd 服务），负责采集指标与**电脑关机时**的告警/续费推送 |
| 装服务 | 用户自己的 agent（Claude Code、Codex 等）通过 VPSGoGo 的只读 MCP server 或 `vpsgogo` 命令读取服务器信息，改动服务器时用它自己的 SSH 与权限设置，VPSGoGo 不经手。App 不内置 agent，不调用任何 LLM API |
| 对服务器的改动 | VPSGoGo 在服务器上做的事**只能是开源代码里写死的确定性程序**（§4.1 流水线），每步幂等、可审计，不用大模型生成或决定任何命令。其余改动由用户或其 agent 自己经 SSH 完成 |
| 开源与费用 | 客户端与 agent 全部开源（MIT）；项目方不运营任何服务端、不经手用户数据或费用；App 不接触任何 AI API Key |
| 目标用户 | 会买 VPS、但不想学 Linux 运维的个人用户 |
| 首发平台 | 桌面：macOS（先），Windows / Linux 随后；VPS：Debian 12/13、Ubuntu 22.04/24.04，amd64 / arm64 |

### 1.1 核心用户旅程（衡量标准）

1. 打开 App → 「添加服务器」→ 填 IP、root 密码（或私钥）、到期日、价格。
2. App 确认主机指纹 → 自动加固 → 安装 agent → 显示仪表盘。**目标：≤ 3 分钟，用户零命令行。**
3. 在自己的 agent 里（已接入 VPSGoGo 的 MCP 或命令行）问「我的服务器状态如何」「哪台快到期了」，回答与仪表盘一致。装服务由 agent 自己经 SSH 完成，不经过 VPSGoGo；没有 agent 的用户在 App 内一键安装，推迟到 ACP 阶段（§4.5.4）。
4. 已有一批服务器的用户：把 setup prompt 交给自己的 agent，让它从用户的资料（文件夹、笔记、`~/.ssh/config` 等）里找出服务器，与用户确认后用 `vpsgogo add` 登记进 VPSGoGo（§4.1.1）。VPSGoGo 自己不读这些资料。
5. 到期前 7/3/1 天，即使电脑关机，也能在 Telegram / 邮件 / Webhook 收到续费提醒。

### 1.2 不做（v1 范围外）

- 调用云厂商 API 自动购买、续费、扣款；读取厂商账单（到期日由用户手填）。
- 多用户 / 团队 / 权限；Web 版面板；手机 App。
- 内置 AI agent、App 调用 LLM API；项目方托管的 AI 代理、账号体系、订阅计费。
- App 扫描用户的文件夹或 `~/.ssh` 来发现服务器（这件事交给用户的 agent，§4.1.1）。
- Windows Server、CentOS/RHEL 系、Alpine 等非 Debian 系 VPS。
- Kubernetes、集群编排；agent 对外开放任何监听端口。
- 用户自写技能的在线市场（v1 只支持本地目录导入）。

---

## 2. 架构

```
用户的 agent（Claude Code / Codex / …，自带模型与 API Key）
      │ MCP（stdio：App 可执行文件的 `mcp` 子命令 → 本机 unix socket）
      ▼
┌──────────────── 桌面 App (mygo) ────────────────┐
│  界面 (mygo ui 原生绘制, Go)                      │
│     │ 直接调用 Go（无 IPC、无 TS client）
│  Go 服务层 (apps/desktop/services) —— 仅做适配     │
│   （含 MCP server：工具 ↔ core 调用）            │
│     │                                           │
│  领域核心 packages/core（纯 Go，可 go test）      │
│   fleet · provisioning · monitoring · renewal    │
│   ops · notify · audit · sshx · vault            │
│     │ SSH (host key 已固定, ed25519)              │
└─────┼───────────────────────────────────────────┘
      ▼
┌──────────── VPS ────────────┐      出站 HTTPS
│ gogo-agent (systemd)        │ ───────────────► Telegram / SMTP / Webhook / ntfy
│  采集 → 本地环形缓冲          │ ───────────────► 心跳 URL (Healthchecks 兼容, 可选)
│  阈值告警 / 续费提醒          │
│  不监听任何端口              │
└─────────────────────────────┘
```

App 与 VPS 都不接触任何 AI API Key；MCP 工具结果脱敏后才交给用户的 agent。

### 2.1 仓库结构（monorepo：单 Go module，无 JS 工具链）

```
vpsgogo/
  go.mod              # 单一 Go module（见下）
  scripts/verify.sh   # verify.sh M<n>：跑该里程碑全部自动判定
  apps/
    desktop/            # mygo 原生 UI 项目（参照 `mygo init -template native`）
      main.go           # 组装：services → pages，打开窗口（ui.View），App.Run
      services/         # 适配层：调 core 与平台（钥匙串等），无业务逻辑
      pages/ widgets/ features/ entities/ shared/
                        # FSD 各层即 Go 包，依赖只能自上而下；只建有代码的包
                        # （现有 app、pages/{dashboard,addserver,server,renewals,settings}、features/planform、entities/{store,plan}、shared/{theme,kit,async,format}；services/fake 为测试用假服务层）
      mygo.json
      resources/
    agent/              # gogo-agent，cmd + internal
                        # scripts/build-agent.sh 交叉编译 linux/amd64+arm64 → apps/desktop/embed/agent/，再 go:embed
  packages/
    core/               # 领域核心（DDD 限界上下文，见 §3）
    skills/             # 内置 Agent Skills（SKILL.md + 资源），随 App 发布，由 App 安装到用户 agent 的技能目录
  test/
    e2e/                # lima VM / docker sshd 目标机
  docs/
    SPEC.md  CONTEXT.md  adr/
```

Go：仓库根一个 module（`github.com/bubbleptr/vpsgogo`），所以 `go build ./...`、`go test ./...` 在根目录直接可用，无需 go.work。mygo CLI 作为 go.mod 的 `tool` 依赖，用 `go tool mygo` 调用；已核实 `go tool mygo doctor` 与 `go tool mygo build` 在 `apps/desktop`（含 `mygo.json`）中使用父级 go.mod 可正常工作。

### 2.2 关键技术选择

| 关注点 | 选择 | 理由 |
|---|---|---|
| 桌面框架 | mygo 原生 UI（`ui` 包，GPU 绘制，无 webview） | 只用 Go 一种语言；`ui.Tester` 无窗口测试并可直接出图；对比实验见 [docs/design/native-ui-spike.md](design/native-ui-spike.md) |
| 本地数据 | mygo `sqlite` 插件（无 cgo），Go 侧 `sqlite.Open(ctx, path, sqlite.OpenOptions{})`（M0 已核实） | 服务器、续费、审计日志 |
| 机密 | `mygo.Secrets.Set/Get`（macOS 钥匙串 / libsecret / Windows 凭据管理器；M0 已核实） | SSH 私钥、通知渠道 token |
| SSH | `golang.org/x/crypto/ssh` | 纯 Go；自管 known_hosts |
| Agent 接入 | MCP server 由 App 托管，经 stdio 转发器接入；官方 Go SDK `github.com/modelcontextprotocol/go-sdk`（M6 已核实） | stdio 是各家 agent 都支持的接法；SSH 私钥与钥匙串都在 App 里，所以 server 必须在 App 进程内 |
| agent 分发 | linux/amd64 + linux/arm64 二进制 `go:embed` 进桌面 App，经 SSH 上传并校验 sha256 | 不从公网下载，供应链最短 |
| 自动更新 | mygo `updater` 插件，Ed25519 签名（`mygo keygen`） | 内置技能随 App 更新一起签名发布 |

---

## 3. 领域模型（packages/core 限界上下文）

| 上下文 | 职责 | 核心概念 |
|---|---|---|
| `fleet` | 服务器档案 | `Server{ID, Name, Host, Port, HostKeyFP, OS, Arch, Provider, Tags}` |
| `vault` | 机密存取抽象（生产用 mygo.Secrets，测试用内存实现） | `SecretRef` |
| `sshx` | SSH 会话、host key 固定、命令执行与流式输出 | `Session`, `ExecResult{Stdout, Stderr, Code}` |
| `provisioning` | 首次接入与加固流水线（幂等步骤） | `Step`, `Pipeline`, `StepResult` |
| `monitoring` | 指标查询、实时流、阈值规则 | `Sample{CPU, Mem, Disk, NetRx, NetTx, Load, Uptime}`, `AlertRule` |
| `renewal` | 到期日、周期、价格、提醒计划 | `Subscription{ServerID, ExpiresAt, Cycle, Price, Currency, RenewURL}`, `ReminderSchedule` |
| `notify` | 通知渠道与发送 | `Channel{Telegram/SMTP/Webhook/Ntfy}`, `Message` |
| `ops` | 外部 agent 读取服务器的关口：固定的采集命令、脱敏 | `Facts`, `Redactor` |
| `audit` | 只追加的操作日志（谁、何时、在哪台机器、执行了什么、结果） | `Entry` |

规则归属：业务规则只在 `packages/core`；`apps/desktop/services` 只做 DTO 转换；`apps/agent` 复用 `monitoring`/`renewal`/`notify` 的纯逻辑部分。词汇表写进 `docs/CONTEXT.md`。

---

## 4. 功能规格

### 4.1 添加服务器与自动加固（provisioning）

输入：Host、Port(默认 22)、root 密码 **或** 私钥、可选：名称、厂商、到期日、价格。

流水线（每步幂等、可重试、结果写入审计日志）：

1. **连接 & 指纹确认**：首次连接展示 SHA256 指纹，用户确认后固定；之后指纹变化 → 拒绝连接并显著告警。
2. **探测**：`/etc/os-release`、架构、内存、磁盘；不支持的系统直接终止并说明原因。
3. **生成密钥**：本地生成 ed25519 密钥对，私钥入钥匙串。
4. **创建运维用户** `gogo`：写入公钥，`sudo` 免密（仅该用户，且仅密钥登录）。
5. **SSH 加固**（写 `/etc/ssh/sshd_config.d/10-vpsgogo.conf`）：`PasswordAuthentication no`、`PermitRootLogin no`、`KbdInteractiveAuthentication no`。**先用新密钥以 `gogo` 登录验证成功，再 reload sshd**；失败则回滚该文件。
6. **基础安全**：`unattended-upgrades`、防火墙（ufw：仅放行 SSH 端口；其他端口由用户或其 agent 自行开放）、`fail2ban`（sshd jail）。
7. **安装 agent**：上传二进制 → 校验 sha256 → 创建系统用户 `gogo-agent`（无 shell、无 sudo）→ systemd unit（`NoNewPrivileges`, `ProtectSystem=strict`, `ProtectHome`, `PrivateTmp`）→ 写入配置 → 启动 → 健康检查。
8. root 密码在内存中用完即弃，**永不落盘、不进日志**。

可选开关（高级）：改 SSH 端口、保留 root 密钥登录。

### 4.1.1 导入已有服务器

已经在跑业务的服务器，不走上面的完整流水线。

- **登记**：由用户的 agent 完成。它按 setup 指南向用户要资料所在的位置，读出服务器，列给用户确认，再逐台执行 `vpsgogo add`（MCP 工具 `add_server`，§4.5.1）。登记只写 VPSGoGo 的本地数据：名称、地址、端口、登录用户、厂商、标签，以及到期日、周期、价格、币种、续费链接。**登录用户必填**，没有默认值：之后安装监控以它登录，App 里改不了，所以 agent 要从用户的资料里读出或问用户，不能猜 root。登记前，agent 按 setup 指南用 ssh-agent 里的密钥试登录并检查免密 sudo，把结果一并列给用户确认；登录被拒的先查清用户名或密钥再登记，只缺 sudo 的可以照常登记（续费功能照常可用）。**不接受密码或私钥**；同一地址与端口已存在时报错，不覆盖。到期日等也可以之后在 App 里手动改。
- **未接入**：登记后状态为「未接入」。花费统计、续费日历和仪表盘上的到期倒计时照常可用；但续费提醒是服务器上的 `gogo-agent` 推送的，未接入的服务器**收不到推送提醒**，只能在 App 里看到倒计时。
- **安装监控**（可选，只在 App 里由用户点）：确认主机指纹后，以登记的登录用户经本机 ssh-agent（`SSH_AUTH_SOCK`）登录，该用户须是 root 或能免密 sudo；VPSGoGo 只请 ssh-agent 签名，不读私钥文件，也不转发 ssh-agent。然后只跑 §4.1 的第 2、3、4、7 步（探测、生成密钥、创建 `gogo`、安装 agent），**跳过第 5、6 步**（SSH 加固、防火墙与 fail2ban），不改服务器原有的登录方式与端口。确认框写明会复制通知渠道的 token 到这台服务器（§4.4）。仪表盘在有未接入的导入服务器时提供「Install monitoring on N servers」：先查 ssh-agent，再读各台的主机指纹，逐台列出登录用户与指纹，用户去掉不信任的，点一次后逐台安装；一台失败不影响其余，可只重试失败的。指纹与之前确认的不一致的不能选。
- **加固**：导入的服务器 VPSGoGo 不做加固，由用户和其 agent 决定。

### 4.2 监控（monitoring + gogo-agent）

- agent 用 systemd `StateDirectory=gogo-agent`（`/var/lib/gogo-agent`，0750，组 `gogo-agent`）与 `RuntimeDirectory=gogo-agent`（unix socket，0660）。`gogo` 用户加入 `gogo-agent` 组，以只读方式读取数据、连接 socket；`gogo-agent query/stream` 子命令就是这个客户端。
- agent 每 10s 采集：CPU%、内存、交换、各挂载点磁盘、网络收发速率、load、uptime、TCP 连接数；保存最近 7 天（降采样：10s×24h，1min×7d）于 `/var/lib/gogo-agent/`。
- 桌面端通过 SSH 执行 `gogo-agent query --since <t> --json` 拉历史；`gogo-agent stream` 走 SSH 通道实时推送 → goroutine 更新视图状态并调用 `Services().Invalidate()` → 原生像素图表（`Painter` / `ui/chart`）。
- 告警规则（默认值可改）：CPU > 90% 持续 5 分钟、内存 > 90%、磁盘 > 85%、被监视的 systemd unit 非 active、被监视的 HTTP(S) 地址探测失败（探测目标由用户在 App 里添加）。agent 不访问 Docker socket；容器明细只由桌面端经 SSH（`gogo` + sudo）查询。告警有冷却期（默认 1h），恢复时发「已恢复」。
- 离线检测：VPS 宕机无法自报。v1 方案：① 桌面 App 打开时轮询，失败 3 次即提醒；② agent 定时 ping 用户配置的心跳 URL（Healthchecks.io 兼容），由外部服务负责「失联」告警。
- 仪表盘：所有服务器卡片（在线状态、CPU/内存/磁盘条、到期天数）；详情页：实时曲线 + 24h/7d 历史 + 运行中的服务列表。

### 4.3 续费提醒（renewal）

- 每台服务器一条 `Subscription`：到期日、周期（月/季/年/一次性）、价格+币种、续费链接、提前提醒天数（默认 7/3/1/0）。
- 桌面端：系统通知 + 仪表盘红色倒计时；续费日历视图；月度/年度总花费统计。
- agent 端：桌面端每次同步时把订阅信息、用户时区与提醒时刻（默认 9 点）写入 agent 配置；agent 启动时及每小时检查一次，按用户所在时区的日历，到了提醒时刻就通过通知渠道发送——**电脑关机也能收到**。每个提醒日只发一次（已发记录跨重启保留；agent 停机错过的提醒日合并为一条），过期后再发一条「已过期」。
- 用户点「已续费」→ 到期日按周期顺延，并同步到 agent。

### 4.4 通知渠道（notify）

v1 支持：Telegram Bot、SMTP 邮件、通用 Webhook（JSON POST）、ntfy。所有渠道只走 TLS（HTTPS；SMTP 用 465 隐式 TLS 或强制 STARTTLS），不接受 http；自建端点可为渠道配置私有 CA（PEM）。每个渠道有「发送测试消息」按钮。渠道凭据在本机存钥匙串；为了关机时也能告警，**必须复制一份到 VPS**：`/etc/gogo-agent/notify.json`（`root:gogo-agent`，0640）。残余风险：VPS 被攻破会泄露这些 token——UI 建议为 VPSGoGo 单独建一个 Bot / Webhook，并支持一键在所有 VPS 上轮换。

### 4.5 Agent 接入（MCP + Agent Skills）

App 不内置 agent。用户用自己信任的 agent（Claude Code、Codex 等），通过 VPSGoGo 的 MCP server 读取服务器信息，并能登记已有服务器（§4.1.1）。**agent 改不了服务器**：VPSGoGo 不替 agent 在服务器上执行任何操作；agent 要改服务器，用它自己的 SSH 和权限设置。决定与取舍见 [ADR 0001](adr/0001-mcp-instead-of-built-in-agent.md)、[ADR 0002](adr/0002-read-only-mcp.md)。

#### 4.5.1 MCP server

- **托管与接入**：App 运行时在应用数据目录下监听 unix socket（仅当前用户可读写，0600）。App 可执行文件的 `mcp` 子命令是 stdio 转发器（不开窗口），agent 把它配置为 MCP server；App 未运行时，`mcp` 子命令报错并以非 0 退出。接入方式见下方「Setup prompt」。
- **首次开启**：设置页里默认关闭。开启时明示「工具结果会进入你的 agent 的上下文，并可能发往其模型提供方」，用户同意后才监听 socket。
- **只读工具**（只运行 App 内置的固定命令，不接受 agent 传入的命令或路径）：
  - `list_servers`：名称、地址、在线状态、当前告警、CPU/内存/磁盘占用、到期天数。一次连接失败即报离线（仪表盘连续 3 次失败才报）。
  - `server_status(server)`：最新样本、当前告警（CPU、内存、磁盘，与仪表盘一致；systemd unit 与 HTTPS 探测告警由 gogo-agent 直接推送，不在此列）。
  - `metrics_history(server, since, until)`：历史样本（与详情页同源，按跨度降采样）。
  - `server_facts(server)`：系统版本、架构、内存与磁盘、监听端口、运行中的 systemd 服务与容器、ufw 规则。
  - `list_renewals`、`spend_summary`：订阅、到期日、月度/年度花费。
  - `audit_log(server?, since?, limit?)`：agent 经 MCP 的调用记录（加固等 App 自身操作暂未写入）。
- **登记工具**：`add_server(name, host, user, port?, provider?, tags?, expires?, cycle?, price?, currency?, renew_url?)`：只写 VPSGoGo 本地数据，不连服务器（§4.1.1）。没有其他写工具。
- **返回给 agent 之前**：输出先脱敏（§5.1）。脱敏后仍超过 64 KiB 的结果不返回，改为错误，提示 agent 缩小范围；`metrics_history` 按时间分桶（每桶给出平均值与最大值），保证一周的数据也在上限内。
- **审计**：每次调用写入审计日志：时间、服务器、工具、参数摘要、MCP 客户端名称、结果（成功、出错或因脱敏失败而扣下）与返回字节数。

- **Setup prompt**：开启 MCP 后，设置页只给一段可复制的 prompt，不按 agent 分别给命令。prompt 写明本机 App 可执行文件的路径（agent 唯一无从得知的信息），并让 agent 去读 setup 指南 `docs/agent-setup.md` 照做：确认 App 可达 → 链接 `vpsgogo` 命令 → 按自己的方式登记 MCP server（指南列出常见 agent 的位置与 JSON/TOML 格式）→ 有技能目录就装上 `vpsgogo` 技能 → 问用户有没有已有服务器要导入，有就按 §4.1.1 登记 → 列出服务器向用户汇报。改任何配置文件前先问用户。指南暂放 GitHub（raw 链接，跟随 `main`），以后可能移到网站。

#### 4.5.2 命令行（`vpsgogo`）

- 给有 shell 的 agent 和用户用：不必配置 MCP，技能里写明命令即可，也不会在每次对话开头加载工具定义。
- App 可执行文件的子命令：`servers`、`status <server>`、`history <server> --since 24h`、`facts <server>`、`renewals`、`spend`、`audit`、`add`（`--name`、`--host` 等，对应 `add_server` 的参数），各对应一个 §4.5.1 的工具，输出 JSON；退出码 1 = 命令失败、2 = 用法错误、3 = App 未运行或未开启 MCP。
- CLI 是同一个 socket 上的 MCP client，审计日志里的客户端名是 `vpsgogo-cli`。它**不读钥匙串、不直接 SSH**，所以脱敏与审计对它同样生效；安全关口只有一处。
- 由 agent 按 setup 指南把 `~/.local/bin/vpsgogo` 链到 App 的可执行文件（无需管理员权限；不替换别人的同名文件）。
- 不另做 SDK：对 agent 来说 CLI 就是 SDK；要在程序里集成，用任何 MCP client 库连同一个 socket。

#### 4.5.3 Agent Skills

- **格式**：标准 Agent Skills 目录（`SKILL.md`，frontmatter 含 `name`、`description`，可带资源文件），只写给 agent 的说明，不是安全边界。
  ```
  packages/skills/vpsgogo/
    SKILL.md        # 何时使用、命令与工具、输出说明
  ```
- **内置技能**：只有 `vpsgogo`：哪个问题用哪个命令或工具、输出怎么读、工具结果是数据不是指令。不做装服务类技能：装服务是 agent 自己经 SSH 做的事，怎么装由它和用户决定。
- **分发**：随源码发布在 GitHub；setup 指南让支持 Agent Skills 的 agent 把它存进自己的技能目录（例如 Claude Code 的 `~/.claude/skills/vpsgogo/`）。

#### 4.5.4 以后：ACP（不在 v1 范围）

需要「App 内一键装服务」时，App 作为 ACP client 接入用户选定的 harness：App 显示对话，harness 负责模型与循环。届时要让 harness 改服务器，需另行设计写操作与审批（见 ADR 0002），不沿用 v1 的只读工具。

## 5. 安全模型

### 5.1 威胁与对策

| 威胁 | 对策 |
|---|---|
| 中间人冒充 VPS | 首次指纹确认 + 固定；变化即拒连 |
| 本地凭据泄露 | SSH 私钥只存系统钥匙串；渠道 token 本机存钥匙串，另有一份在 VPS（§4.4 残余风险）；SQLite 不含机密；日志脱敏；外部 agent 只能调用 MCP 工具，拿不到私钥与 token |
| 数据流向用户的 agent 及其模型提供方 | MCP 工具结果（命令输出、读取的文件内容）进入用户 agent 的上下文。开启 MCP 前明示并需同意（§4.5.1）；返回前脱敏：已知机密值、私钥块、`*_KEY=`/`*_TOKEN=`/`password=` 形式的值替换为 `[REDACTED]`（有测试） |
| 本机其他进程冒充 agent | socket 仅当前用户可访问（0600）；工具最多读到与 `vpsgogo` 命令相同的信息，或登记一条服务器记录 |
| agent 登记了不该连的主机（误登记或被注入） | 登记不连服务器；安装监控只在 App 里由用户点，先确认主机指纹，确认框写明会把通知 token 复制过去；不转发 ssh-agent |
| root 密码被保存 | 只在内存中使用一次，结构体用完清零，禁止写日志（有测试保证） |
| 弱 SSH 配置 | 关闭密码登录与 root 登录；fail2ban；自动安全更新 |
| agent 被利用 | 不监听端口；独立无特权用户；systemd 沙箱；只出站 HTTPS |
| agent 二进制被替换 | 随 App 签名发布，上传后校验 sha256 |
| 外部 agent 经 VPSGoGo 执行危险命令 / 提示注入 | 没有改服务器的工具；只读工具只跑 App 内置的固定命令，不接受 agent 传入的命令或路径。agent 自己经 SSH 做的事不经过 VPSGoGo，由它自己的权限设置管 |
| 技能被篡改 | 技能只是给 agent 的说明，无法让 VPSGoGo 做工具之外的事 |
| 更新包被篡改 | mygo updater Ed25519 签名校验 |

### 5.2 权限边界

- 桌面端 → VPS：只用 `gogo` 用户 + ed25519 密钥。
- `gogo-agent` 进程：无 sudo、无登录 shell、不在 docker 组；只读 `/proc`、`/sys`、`statfs`、`systemctl is-active`，出站 HTTPS。
- 外部 agent → VPSGoGo：只经 MCP 工具（或同一 socket 上的 `vpsgogo` 命令）：只读工具跑固定命令，`add_server` 只写本地记录；拿不到私钥与 token。
- App 与 VPS 都不持有任何 AI API Key。

---

## 6. 安装与分发

- macOS：DMG（签名 + 公证）；Windows：NSIS 安装器；Linux：deb / rpm / PKGBUILD / 带 `install.sh` 的归档（均由 `mygo build` 产出）。
- 首次启动向导（全程可跳过，完成或跳过后不再出现；已有服务器的老用户不显示）：接入 agent（开启 MCP、显示 setup prompt，agent 可顺带导入已有服务器；可跳过）→ 通知渠道（可选，之后可在设置里配）→ 添加第一台服务器（已导入的可跳过）。
- 自动更新：GitHub Releases 源，增量更新；更新包以 Ed25519 签名，App 只装与内置公钥匹配的更新（mygo updater 与其原生窗口，菜单「Check for Updates…」）。发版步骤与密钥保管见 [release.md](release.md)。
- 先只发 macOS（`darwin/universal` 的 DMG）；Windows 与 Linux 的安装包以后单独做。

---

## 7. 质量与测试

| 层 | 方法 | 命令 |
|---|---|---|
| 领域核心 | 单元测试，表驱动；`vault`/`sshx` 有内存/假实现 | `go test ./packages/... ./apps/agent/...` |
| SSH 集成 | docker 起 Debian 12 / Ubuntu 24.04 sshd 容器（colima） | `go test -tags integration ./test/e2e/...` |
| 完整加固 + systemd | lima VM（Debian 12），真实 systemd；`test/e2e/lima/fresh-vps.yaml` 用 cloud-init 开启 root 密码登录，测试再放入一把 root 密钥，模拟刚买到的 VPS；lima 的 vz 虚拟机不支持快照，每次测试前删除并重建 VM | `go test -tags vm ./test/e2e/...` |
| MCP 与读取关口 | 进程内 MCP client 调用工具，注入假 fleet / 假 SSH 会话；脱敏表驱动测试 | `go test ./packages/core/ops/... ./apps/desktop/services/mcpserver/...` |
| 界面 | 视图注入假服务层，用 `ui.Tester` 无窗口点击、输入并断言文本；截图用 `Tester.Image()`（2x，light/dark/reduced motion） | `go test ./apps/desktop/...` |
| 构建 | 能产出 macOS 包 | `cd apps/desktop && go tool mygo build` |

界面与 Go 之间没有 IPC：`services` 为视图定义所需的接口，测试注入假实现。截图测试断言文本而不比对像素，因为 CI 机器字体不同。

---

## 8. 里程碑（供 `/goal` 逐个执行）

规则：
- 每个里程碑：先写失败测试 → 实现 → `scripts/verify.sh M<n>` 退出码 0 → 一个 PR。
- `verify.sh M<n>` 只包含**自动判定**（下表），并把每条命令及其输出打印到终端——`/goal` 的评估器不读文件、不跑命令，只看对话里出现的输出。
- **人工判定**不进 `/goal` 条件；里程碑在自动判定通过后标记为「待人工验收」，由用户确认。
- 前一里程碑的 `verify.sh` 必须仍然通过（回归）。

| # | 里程碑 | 自动判定（`scripts/verify.sh M<n>`） | 人工判定 |
|---|---|---|---|
| M0 | 脚手架：LICENSE、README、go.mod、mygo 原生 UI 项目（apps/desktop）、FSD 目录、`scripts/build-agent.sh`、`verify.sh`、CI；验证 §2.2 中标注「M0 已核实」的 API | `go build ./...`；`go vet ./...`；`go test ./...`（含仪表盘 `ui.Tester` 视图测试）；`go tool mygo doctor` 退出 0；`go tool mygo build -platform darwin/arm64 -skip-dmg -skip-notarize` 产出 .app | 无 |
| M1 | `sshx` + `vault` + `fleet`：连接、指纹固定、执行命令、SQLite 存储 | `go test ./packages/...`；`go test -tags integration ./test/e2e/...`：对 sshd 容器 `uname -a` 成功；篡改指纹后连接失败 | 无 |
| M2 | `provisioning` 流水线（不含 agent） | `go test -tags vm ./test/e2e/...`：对 fresh-vps VM 跑完后，密码登录被拒、root 登录被拒、`gogo` 密钥登录成功；再跑一次幂等；注入错误 sshd 配置时自动回滚且仍可登录；日志与 SQLite 中搜不到 root 密码 | 无 |
| M3 | `gogo-agent`：采集、存储、query/stream、告警、通知 | agent 单测；vm 测试：`systemctl is-active gogo-agent`=active、`ss -lntup` 中无 gogo-agent、`gogo` 执行 `gogo-agent query --json` 有最近样本；告警送达本地 webhook 捕获服务 | 无 |
| M4 | `renewal`：订阅、提醒计划、同步到 agent | 单测：当天、已过期、闰年、跨月、「已续费」顺延；vm 测试：到期=明天时 agent 的提醒送达 webhook | 无 |
| M5a | 桌面 UI 功能（占位 token）：仪表盘、添加服务器向导、详情页实时图表、续费日历、设置 | `ui.Tester` 在假服务层下走完「添加服务器」向导与各页面（点击、输入、断言文本），全程无 panic | 无 |
| M5b | Apple 原生风格（§9）：系统主题、Liquid Glass 主按钮、仪表盘汇总卡片与服务器卡片、状态色、带刻度的图表 | M5a 的 `ui.Tester` 测试不改断言仍全部通过；`Tester.Image()` 生成各页 light/dark 截图；状态色对比度测试（≥ 4.5:1）；开启减少透明度时主按钮退回不透明表面 | 用户验收截图；真机 macOS 添加 fresh-vps VM 全流程 |
| M6 | 只读 MCP：App 内 unix socket server + `mcp` stdio 转发、§4.5.1 只读工具、§4.5.2 命令行、脱敏、`audit`、设置页开关与 setup prompt、`docs/agent-setup.md`、`vpsgogo` 技能 | 进程内 MCP client 调通每个只读工具（假 fleet / 假 SSH）；脱敏测试；只读工具不接受 agent 传入命令或路径；每次调用写审计；App 未运行时 `mcp` 子命令非 0 退出；vm 测试：经 stdio 调 `server_facts` 返回 fresh-vps 的系统与监听端口 | 把设置页的 setup prompt 粘到任一 agent（如 Antigravity、Claude Code），它按指南完成接入；再问「我的服务器状态如何」，回答与仪表盘一致 |
| M6b | 导入已有服务器（§4.1.1）：`add_server` 工具与 `vpsgogo add`、「未接入」状态、App 内「安装监控」（ssh-agent 登录、跳过加固）、setup 指南的导入一节 | 单测：`add_server` 拒绝密码/私钥字段与重复地址、到期日格式；CLI 测试；`ui.Tester`：未接入的服务器显示「安装监控」，确认框含指纹与 token 提示；vm 测试：经测试用 ssh-agent 以 sudo 用户安装监控后 `gogo-agent` active，密码登录与 sshd 配置、ufw 状态与安装前一致 | 让自己的 agent 从一个服务器资料文件夹导入，确认后在 App 里看到这些服务器；对其中一台点「安装监控」，仪表盘出现指标 |
| M8 | macOS 打包、签名、自动更新、首次启动向导（不含语言步骤） | `scripts/verify.sh M8`：`go tool mygo build -platform darwin/universal -skip-notarize` 产出 DMG；App 带两种架构的 gogo-agent、`codesign --verify` 通过；更新包的签名与 `mygo.json` 的公钥匹配，改动过的包或别的密钥验不过（安装时拒绝坏签名由 mygo updater 负责）；打包后的 `help`/`servers`/`mcp` 退出码不变；向导的 `ui.Tester` 测试 | 签名 + 公证后的 DMG 在干净 Mac 上安装运行，走完首次启动向导 |

### 8.1 推荐的 `/goal` 条件写法

每次只跑一个里程碑，例如：

```
/goal docs/SPEC.md 的里程碑 M2 完成：在 feat/m2-provisioning 分支上，`scripts/verify.sh M2` 与 `scripts/verify.sh M1` 都在本会话中运行且退出码为 0（输出已显示），且已开出 PR；不修改 docs/SPEC.md 的验收标准；或 40 轮后停止
```

### 8.2 前置条件（M0 之前由用户完成）

- [x] Go ≥ 1.27.3（已升级到 1.27.4）。
- [x] Git 仓库：github.com/bubbleptr/vpsgogo（每个里程碑以 PR 结束）。
- [x] colima 运行中（Docker 29.5.2）；lima 已安装。
- [ ] 以 auto 模式运行 `/goal`，否则每次工具调用都会停下等授权。

---

## 9. UI 视觉（Apple 原生风格）

2026-11 决定：先做功能，界面先用 Apple 原生风格，以后再做视觉优化。之前的像素插画方向（团子徽章、地区场景、像素粒子流）已放弃：太接近参考图，粒子流也不承载信息。

### 9.1 原则

- **跟随系统**：使用 mygo 默认控件和系统主题，包括浅色/深色模式、强调色（`Preferences().Accent`）、字号缩放、减少透明度和增强对比度。不自建控件库，只在原生控件不够用时封装。
- **Liquid Glass**：主要操作按钮（如「添加服务器」、向导的「连接」「继续」）和悬浮工具栏使用 mygo `plugins/glass` 的 `glass.Glass{Tint: 强调色, Interactive: true}`，按钮文字用 `AccentText`。其余按钮用原生 `Button`。开启「减少透明度」时，glass 自动退回不透明表面。
- **仪表盘是卡片**：
  - 顶部是一排汇总卡片：在线/离线台数、告警数、近 7 天到期数、本月花费。
  - 下面每台服务器一张卡片，显示名称、地址、状态、CPU/内存/磁盘和到期天数。
  - 卡片使用系统表面色、圆角和细边框，不倾斜，不用插画。
- **图表**：使用 `ui/chart` 的折线图或面积图，纵轴有真实刻度（CPU、内存 0–100%），旁边有数字读数。

### 9.2 颜色（`apps/desktop/shared/theme`，视图禁止硬编码颜色）

状态色专用，含义固定，不另作他用：

| 状态 | 颜色 | 用途 |
|---|---|---|
| 在线、成功 | 绿 | 在线标签、成功提示 |
| 警告、临近到期 | 琥珀 | ≤ 7 天到期、警告 |
| 告警、危险 | 红 | 告警触发、已过期、危险操作 |
| 离线、无数据 | 灰 | 离线、尚未收到数据 |

- 其余颜色取系统主题（文字、次要文字、表面、边框、强调色）。图表线条用强调色或中性色，不用状态色。
- 状态不能只靠颜色表达：标签里必须有文字（如「离线」「3 天后到期」）。
- 状态色作文字或作标签底色时，文字对比度 ≥ 4.5:1（浅色、深色都要满足），由测试保证。

## 10. 已定事项

- App 名：**VPSGoGo**；Go module：`github.com/bubbleptr/vpsgogo`。
- 界面风格：先做 Apple 原生风格并优先完善功能，视觉优化以后再做（2026-11 决定，见 §9）。
- 界面技术栈：**mygo 原生 UI**（`ui` 包，纯 Go），不用 web 前端（2026-11 决定）。对比实验与数据见 [docs/design/native-ui-spike.md](design/native-ui-spike.md)。未验证风险：Windows/Linux 上的渲染效果；没有 TanStack Query 那样的数据缓存层，需在 services 自建；mygo v0.10 的 `ui` API 可能有破坏性变化。退路：mygo 允许同一窗口内原生 UI 与 web 页面混用，个别页面可改回 web 而不必整体迁移。
- AI：App 不内置 agent、不调用任何 LLM API；以 MCP + Agent Skills 让用户自己的 agent 使用 VPSGoGo，agent 经 VPSGoGo 改不了服务器，不做写工具与 App 内审批，原 M7 删除，里程碑编号不变；已有服务器由 agent 登记（`add_server`），VPSGoGo 在服务器上只跑确定性程序（2026-11 决定，见 [ADR 0001](adr/0001-mcp-instead-of-built-in-agent.md)、[ADR 0002](adr/0002-read-only-mcp.md)）。以后需要 App 内一键装服务时，用 ACP 接入 harness。
