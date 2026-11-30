# 0001. 用 MCP + Agent Skills 接入用户的 agent，不内置 agent

- 状态：已接受；写工具、App 内审批与守卫已由 [ADR 0002](0002-read-only-mcp.md) 取消
- 日期：2026-11-29
- 取代：SPEC v0.2 §4.5「AI 技能」（App 内用 Anthropic API 跑 Tool Runner 循环）

## 背景

SPEC v0.2 计划在 App 里内置 agent：用户填自己的 Anthropic API Key（BYOK），App 本地跑 Messages API + Tool Runner 循环，先生成计划，用户审批后，只有与计划逐字一致的命令才自动执行。

开工 M6 前重新评估，发现两个问题：

- **信任**：用户要把服务器交给一个陌生 App 里的 agent，还要把 API Key 交给它。会买 VPS、又会用 AI 的人，大多已经有自己信任的 agent（Claude Code、Codex 等），也有自己的权限设置。
- **工作量**：内置 agent 要做的事很多：BYOK 密钥管理、模型参数与回退、工具循环、计划格式、计划审批、fixture 录制与回放、「数据发往 Anthropic」的同意流程，还要跟着模型 API 的变化持续维护。

## 决定

- **App 不内置 agent，不调用任何 LLM API。**
- **App 托管一个 MCP server**：在本机 unix socket 上监听；App 可执行文件的 `mcp` 子命令是 stdio 转发器，供 agent 接入。
  - 只读工具运行 App 内置的固定命令。
  - 写工具（`exec`、`write_file`、`read_file`、端口操作、`watch`）**每次调用都在 App 内弹窗审批**。
- **安全边界**：从「与计划逐字一致」改为「App 内逐次审批」。守卫（硬拒绝 + 醒目提示）、脱敏、审计都保留。
- **Agent Skills**：内置技能改为标准 Agent Skills，只写给 agent 的说明（怎么用工具、装服务时的约束）。由 App 安装到用户 agent 的技能目录。
- **以后**：需要 App 内一键装服务时，用 ACP 把用户选定的 harness 接进 App，仍走同一套工具和审批关口。

## 后果

- **好处**：
  - App 不经手任何 AI API Key，也不用跟随模型 API 变化维护循环代码。
  - 用户自己选择 agent、模型，自己承担费用。
  - 原 M6 的大部分工作（Tool Runner、计划格式、fixture 录制）不用做了。
- **代价**：
  - 核心用户旅程第 3 条（在 App 里点选技能、10 分钟装好服务）只服务已经在用 agent 的用户。不会用 agent 的用户要等 ACP 阶段。
  - 审批从「审一次计划」变成「逐条审批」，装一个服务要点更多次「允许」。缓解办法：「本次连接内允许这一条」只对逐字相同的调用生效，审批弹窗显示 agent 给出的 reason。
  - App 必须在运行，agent 才能用 MCP。
  - 工具结果会进入用户 agent 的上下文，并可能发往它的模型提供方。开启 MCP 前要明示，返回结果前先脱敏。
- **里程碑**：
  - M6 改为只读 MCP。
  - M7 改为写工具、App 内审批和装服务类技能。（已由 ADR 0002 删除）
