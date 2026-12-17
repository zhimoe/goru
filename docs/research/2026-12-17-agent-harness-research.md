# Codex、Claude Code、Agy 深度调研：Harness 与 TUI 对标及 Mote 演进建议

> 调研日期：2026-12-17。目标不是复刻任何一家产品，而是回答两个问题：**成熟的终端 Agent Harness 到底由哪些机制构成？Mote 下一步最值得投入什么、又应该主动避开什么？**
>
> 本文建立在三份调研记录和 Mote 当前 `main`（`ed3a2c5`）源码之上。涉及已定取舍（例如 Mote 只有 `auto` / `yolo` 两种审批模式、Windows 原生 OS 沙箱不做、LSP 暂缓）的内容不重新论证，只讨论增量演进。

## 0. 结论先行

1. **三种产品代表三条路线。**
   - **Codex** 把 Agent 做成“协议服务”：TUI 和 `exec` 都已经是 app-server 客户端，线程、轮次、审批、队列、工具编排与持久化收在一套协议之后。最值得学的是**统一会话契约**，最需要警惕的是体量与协议膨胀（177 个 workspace crate、Rust 代码约 270 万行、199 类 ClientRequest、255 个 feature flag）。
   - **Claude Code** 把“交互与自愈”做到极致：显式 `State + transition` 循环、流式工具执行、多层压缩与 Prompt Cache 工程、细粒度权限和 27 种 Hook。最值得学的是**失败恢复不变量、上下文工程和可控的交互细节**；代价是 51 万行 TypeScript、巨型单文件、全局可变状态和强 Provider 绑定。
   - **Agy** 用单个 Go 二进制覆盖 TUI、print/stream-json、ACP、本地 Web Hub、Remote Control 与远端 Agent，并出现了独特的 **规划模型 / 执行模型双角色交接协议**、文件式记忆和完整生命周期 Hooks。最值得学的是**包装形态、角色协议和交互完成度**；它同时说明功能无节制扩张和命名漂移会反噬体验。
2. **Mote 不缺“大方向”，缺的是把已有能力变成稳定契约。** Mote 已经拥有分层清晰的 Go 内核、SQLite 分支与回滚快照、OS 沙箱与污点审批、多传输面与 SDK、MCP OAuth、worktree 子代理审查合并、办公文档与网关等多数组件没有的能力。真正的短板集中在五处：
   - 提交 / 插话 / 排队 / 中断的语义分散在 TUI、HTTP、WS、RPC 各自实现；
   - TUI 的队列、历史、阅读态、外部编辑器和设置入口不完整；
   - Agent 循环的恢复路径偏少，上下文管理只有“单层摘要”，Prompt 前缀稳定性还有明显优化空间；
   - 工具执行要等完整模型响应结束，扩展生命周期只有 4 个 Hook；
   - TUI / headless / ACP 与 HTTP / RPC 的会话契约并不完全同源。
3. **建议的投入顺序是“契约 → 可控性 → 韧性 → 扩展与规模”。**
   - **P0**：统一输入提交与队列契约；补齐 TUI 最小交互集（可编辑队列、持久历史、外部编辑器、设置）；加固上下文压缩、恢复状态机与缓存前缀。
   - **P1**：流式工具执行与工具级并发能力；Hook 生命周期；协议 / 会话面一致性；TUI 控制器分层与键位表；子代理指挥中心与批量委派。
   - **P2**：规划 / 执行双模型角色、显式记忆、审批规则记忆、`/btw` 旁路提问与会话维护。
4. **最应该克制的地方**：不引入更多审批模式或概率型“安全审查器”，不把 Provider 专属 beta 能力写进内核，不把 UI 渲染方法塞进工具契约，不为了协议完整而复制上百个 RPC 方法，不为“生态”先造一个巨型插件市场。

## 1. 调研范围、版本与证据约定

| 对象 | 调研快照 | 读取方式 | 证据边界 |
|---|---|---|---|
| **Codex** | `openai/codex` 提交 `9b107f26aeb75ac36e4f0447c7f657e84b34d617`（2026-12-17），从 GitHub 克隆 | 直接阅读 Rust 源码、配置与文档 | 本机 `codex-cli 0.174.0` 与源码 HEAD 不同线，以源码为准；仅在核对 CLI 表面时参考本机帮助 |
| **Claude Code** | `/Users/zhimoe/code/cc-src/claude-code-src`（v2.1.87，npm source map 还原，约 1,900 个 TS/TSX 文件、51.3 万行） | 源码交叉验证；只把旧分析当线索 | 打包产物有 187 个缺失模块和 94 个编译期 flag；**源码里存在不等于发布构建可用**。当前安装版本为 2.1.347，具体文案与键位需按现版复核 |
| **Agy** | 本机 `/Users/zhimoe/.local/bin/agy`，`1.5.32`，约 287 MB 的 macOS arm64 Go 二进制 | `--help`、子命令帮助、内嵌 changelog、定向 `strings`、构建信息、只读配置目录与 SQLite schema | 闭源二进制，无法获得完整源码；未执行 prompt、未登录、未实机走查 TUI。文中以“高 / 中 / 低”标注置信度，推断不当作事实 |
| **Mote** | 当前 `main`：`ed3a2c5` | 直接阅读 `docs/` 与 `internal/` 源码 | 行号与行为以该提交为准；与既有[路线图](../runtime-roadmap.md)和设计决定保持一致 |

**引用约定**：外部源码写成 `` `codex-rs/...` L123 `` 或 `` `screens/REPL.tsx` L123 ``，路径相对于对应参考树；Mote 源码使用可直接跳转的仓库相对链接。Agy 除帮助文本与 changelog 外，均视为二进制证据。

## 2. 定位与架构全景

### 2.1 一句话定位与工程取向

| 产品 | 本质 | 典型用户诉求 | 工程取向 |
|---|---|---|---|
| **Codex** | 以 app-server 协议为中心的多前端 Agent 工作台 | 我要在终端、IDE、桌面、云端使用同一个线程，并能恢复、排队、审查与远程接管 | 统一协议、强安全编排、持久化与可扩展性优先；接受极大的 Rust 工作区与复杂度 |
| **Claude Code** | 对交互体验与模型调用细节打磨到极致的终端编码 Agent | 我要在终端里获得最顺手、最可控、最懂上下文的结对编程体验 | 状态编排、上下文与缓存工程、权限与 Hook 生态优先；接受单体与 Provider 耦合 |
| **Agy** | 单二进制、多入口的 Google Antigravity 平台客户端 | 我要一个命令覆盖终端、Web、远端、插件与多模型 | 包装与入口铺开、角色化模型、平台集成优先；接受闭源、云绑定与功能膨胀 |
| **Mote** | Go 原生、可嵌入的双模 Agent Runtime（Coding + 业务 / 办公 / Web） | 我要在终端、Web、编辑器、SDK 与多租户网关里复用同一套工具、审批与会话 | 内核轻量、边界清晰、可部署与安全可审计优先；需要在交互与韧性上补齐成熟度 |

### 2.2 架构对照

| 维度 | Codex | Claude Code | Agy（含推断） | Mote |
|---|---|---|---|---|
| **实现栈** | Rust；`ratatui` + `crossterm`，自研终端层 | TypeScript / Bun；React + 深度定制 Ink、纯 TS Yoga、整数池屏幕 | Go 1.28；内嵌 Web UI、`ultraviolet` / `chroma` 等终端依赖（高） | Go；Bubble Tea v2 + lipgloss / glamour |
| **交互入口** | TUI、`exec`、app-server（stdio / UDS / WebSocket / in-process）、Desktop / Cloud | REPL、print、SDK / stream-json、`claude mcp serve`、IDE 集成（条件启用远程 / Bridge） | TUI、print / stream-json、ACP stdio、Web Hub、Remote Control、remote-agent、内置 `agentapi` sidecar（高） | TUI、headless、ACP、JSON-RPC stdio、HTTP/SSE/WS、Web Terminal、Go/Python/TS SDK |
| **核心抽象** | `Session` / `ActiveTurn` / `SessionTask`；线程存储 `ThreadStore` | 每会话 `QueryEngine` + 单轮 `query()` 状态机 + `AppState` | Cascade/Trajectory + Step；LocalHarness 工具 / 策略 / Hooks / Prompt 装配（中高） | `Runtime` 组装 + `Engine.RunTurn` 显式循环 + 共享 `protocol` 事件 |
| **统一契约** | **TUI 与 exec 都消费 app-server JSON-RPC**，进程内也走同一客户端 | REPL 直接调 `query()`；headless / SDK 走 `QueryEngine`，两条路径存在重复 | TUI / print / ACP / Hub / Remote 共用引擎（高），但入口协议不一 | 多传输面共享 `protocol` 事件与 `Runtime`；TUI / headless / ACP 直接消费引擎事件，HTTP / RPC 有 seq 与重放 |
| **持久化** | append-only JSONL rollout + SQLite 元数据镜像 + 存储中立 `ThreadStore` / `QueueStore` | 每会话 JSONL（`parentUuid` 链 + sidechain），文件历史快照，JSONL 历史搜索 | 每会话 SQLite 轨迹库 + `conversation_summaries.db` FTS5 + `brain/<id>` 工件与日志（高） | SQLite：会话树、消息、文件快照、trace、事件、队列、FTS5；支持按分支搜索 |
| **安全层** | `ToolOrchestrator`：审批 → 沙箱选择 → 执行 → 拒绝识别 → 授权重试；`execpolicy`、MITM 网络代理、Guardian | 10 步权限管线、复合命令解析、Bypass-Immune `safetyCheck`、外置 sandbox-runtime、反自动分类器 | 模式 + 规则 + Hooks + 确定性 pre-check + LLM Guardian/Proctor + 受保护路径 + 可选 OS 沙箱（高 / 中） | 确定性策略引擎 + OS 沙箱（macOS Seatbelt / Linux bwrap）+ 污点审批 + 受保护路径 + 脱敏与审计 |
| **扩展** | 14 类 Hook、插件 / skills / MCP / memories / V8 code-mode、多代理 v1/v2 | 27 种 Hook × 4 执行器、skills 预算与 `context:fork`、插件市场、MCP 多传输 + OAuth/XAA、ToolSearch | hooks.json、技能 / 规则、插件（可导入 Claude/Gemini）、MCP、子代理 / workflow / swarm、文件式记忆（高） | 4 个 JS Hook、skills、MoeJS 插件、MCP（含 OAuth 2.1）、codemode、延迟工具、worktree 子代理 |
| **代码体量** | `codex-rs` 177 个 workspace 成员、约 270 万行 Rust（含约 73 万行测试）；`tui/src` 65.2 万行、`core/src` 31.3 万行 | 约 51.3 万行 TS/TSX；`REPL.tsx` 5,005 行、`main.tsx` 4,683 行、`query.ts` 1,729 行 | 287 MB 二进制；可见约 76 万行 `strings`、1,807 行 changelog | Go 代码约 5.3 万行（含测试），`tui.go` 2,479 行 |

### 2.3 四条架构路线的关键事实

#### Codex：协议即内核边界

- **TUI 和 `exec` 已经是 app-server 客户端。** 默认通过 `InProcessAppServerClient` 在进程内启动完整 app-server，也可连接本机 daemon 或远程 `ws://` / `unix://` 端点；请求统一经强类型 JSON-RPC 发出，线程、轮次、审批、队列、配置都走同一契约（`codex-rs/tui/src/lib.rs` L316–L371；`codex-rs/exec/src/lib.rs` L20–L33）。
- **多前端不会各自发明执行语义。** in-process 模式仍然保留协议边界，使 CLI、TUI、Desktop、SDK 的差异只在投影层；代价是协议面很大（199 类 ClientRequest、8 类 ServerRequest、89 类 ServerNotification，见 `app-server-protocol/src/protocol/common.rs`）。
- **会话与队列可重建。** rollout JSONL 保存完整轨迹，SQLite 做元数据镜像；`ThreadStore` / `QueueStore` 抽象出分页、搜索、归档、fork、队列重排等操作，为 daemon 重启和多客户端共享状态提供基础。
- **安全是集中编排而非散落判断。** `ToolOrchestrator` 把审批、沙箱、拒绝识别和升级重试收在一处；`ToolExposure` 区分 Direct / Deferred / CodeModeOnly / Hidden（`codex-rs/tools/src/tool_executor.rs`）。这也是为什么 Codex 没有内置 `read_file` / `grep` 仍能保持工具安全：文件读取走 shell / MCP，文件修改走自定义 `apply_patch`。
- **代价同样明显**：`tui/src` 单目录 65 万行，`app_event.rs` 2,357 行、`event_dispatch.rs` 5,000+ 行，`select!` 主循环数千行；255 个 Feature 加上多层配置与遗留迁移项，使行为越来越难穷举。Mote 应吸收其“契约边界”而不是复制其规模。

#### Claude Code：状态机驱动的交互产品

- **两个执行入口并存。** `QueryEngine` 是 SDK / headless 的每会话壳体，持有消息、费用、读文件缓存等长期状态；交互 REPL 直接在 `query()` 的 `while (true)` 状态机里跑单轮 agentic 循环（`query.ts` L204–L219；`QueryEngine.ts` L184–L200）。两者都维护系统提示、消息规范和快照逻辑，已经出现漂移注释，是典型的重复路径债务。
- **恢复被当作一等公民。** 每次 `continue` 都显式构造新 `State` 并附 `transition` 标签：`collapse_drain_retry`、`reactive_compact_retry`、`max_output_tokens_escalate`、`max_output_tokens_recovery`、`stop_hook_blocking`、`token_budget_continuation`、`next_turn`（`query.ts` L1109–L1340、L1725）。出现模型降级时用 tombstone 删除半截消息；中断时为每个 `tool_use` 补合成 `tool_result`，保证配对不变量。
- **交互层是“状态编排”，不只是渲染。** `REPL.tsx` 同时承担双屏（prompt / transcript）、模态优先级队列、命令队列、流式事件投影与消息渲染；队列逻辑不在 React state 中，而是模块级单例 + `useSyncExternalStore`，以避免批处理延迟导致漏通知（`hooks/useQueueProcessor.ts` L28–L68）。
- **代价是耦合与不可移植性。** `Tool` 契约直接带 10+ React 渲染方法，`ToolUseContext` 携带 `setToolJSX`、`sendOSNotification` 等 UI 回调；`bootstrap/state.ts`、`messageQueueManager.ts` 是进程级单例，多会话 / 多租户难以复用。大量能力依赖 Anthropic 服务端字段（`cache_edits`、`tool_reference`、服务端精简上下文）和云端分类器。
- **反编译事实提醒**：`contextCollapse`、`snipCompact`、`proactive`、`assistant` 等实现模块缺失，`feature('...')` 为 false 的分支被裁剪；`auto` 权限模式在外部构建中默认编译关闭。因此本文只把能在源码中连成完整调用链的能力列为“可见主干”，其余明确标注为 flag / 缺失。

#### Agy：单二进制、多入口与角色化模型协议

- **分发与入口最“开箱即用”。** 一个 Go 二进制同时提供交互 TUI、print 与 stream-json、ACP stdio、本地 Web Hub（`--hub`，默认 4400）、Remote Control、remote-agent、插件 / MCP / 子代理 / workflow 等；构建信息显示 `include_agyhub_bundle`，说明 Web UI 资源直接内嵌（高）。这为 Mote 的“单二进制 + 多前端”路线提供了很直接的现实参照。
- **双模型规划 / 执行交接是最有辨识度的设计。** 二进制字符串与 changelog 显示：planning model 通过 `exit_plan_mode` 把包含步骤、文件与验证方式的计划交给更便宜的 execution model；执行模型遇到计划失效、步骤连续失败两次或需要设计决策时，通过 `enter_plan_mode` 携带状态报告交回；`plan_mode_gate` 在交接前拒绝编辑工具，`plan_mode_review` 与 `[plan review due]` 驱动周期复核（高置信存在，具体调度为中）。这比“只读 plan 模式 + 同一模型继续执行”多了一层**成本与能力分工**。
- **安全策略分层但带概率组件。** 除模式 / 规则 / Hooks / 受保护路径 / 可选 OS 沙箱外，还包含 `PolicyGuardian` 与 `Proctor` 两套 LLM 审查；changelog 记录过多次权限绕过修复（环境变量注入放宽前缀匹配、通配符过度授权等）。这提醒 Mote：**确定性规则必须先于模型判断，持久授权必须精确匹配**。
- **会话与记忆做成可维护的数据资产。** 每会话 SQLite 轨迹库、跨会话 `conversation_summaries.db` FTS5、`brain/<id>` 工件目录、`conversations list/clean/compact`（支持 dry-run 与备份回滚）；记忆由内置插件管理，采用 `MEMORY.md`（≤150 行 / 6 KiB）、`preferences.md`（≤60 行 / 3 KiB）、`topics/<slug>.md`（≤300 行 / 12 KiB）等硬预算，并有 consolidation 的 anti-wipeout 保护（二进制字符串与文档，高）。
- **风险**：287 MB 单体、闭源、Google 账号 / 云强依赖、入口 help 与命名不一致（`--mode` 写 `accept-edits|auto|plan`，TUI 文案又出现 `default`）；100+ slash 命令与大量内部实验 prompt 让行为难以推理。

#### Mote：克制的 Go 运行时

- **架构本身是资产。** 分层为 Provider（`internal/llm`）→ 协议与配置（`internal/protocol`、`internal/config`）→ 引擎（`internal/core/engine`）→ 组装（`internal/core/runtime`）→ 传输（`internal/transport/*`）→ 组合根与独立网关，并由 [依赖测试](../../internal/architecture/dependencies_test.go) 在 `go test ./...` 中守护（[架构文档](../architecture.md)）。
- **安全边界确定性更强。** `auto` / `yolo` + `plan` 硬只读边界，保护路径、敏感文件与凭据命令在 `yolo` 下仍拦截；[污点机制](../configuration.md)会在消费不可信输出后，对后续执行 / 外部调用重新要求审批。与 Claude / Agy 的分类器或 Guardian 相比，这套模型更可预测，也更适合多租户。
- **已有领先或差异化能力**：worktree 子代理的 diff 审查与 digest 合并（[agents.md](../agents.md)）、MCP OAuth 2.1（含 PKCE / 发现 / 刷新）、远程 MCP 与延迟工具、`tool_search` / `codemode`、SQLite 分支与文件快照、HTTP / RPC 事件重放、Go / Python / TS SDK、多租户网关、办公产物交付。
- **当前约束**：TUI、headless、ACP 直接消费引擎事件，没有与 HTTP / RPC 同等的持久重放；队列、审批、工具编排在多个传输层都有入口逻辑；引擎循环仍以单个 `for` 为主，恢复路径较少。

### 2.4 四条路线背后的共同骨架

抛开语言和产品包装，成熟 Harness 都在回答同样七个问题：

1. **会话权威**：谁持有线程 / 会话状态，断线或重启后如何重建？
2. **输入语义**：一次用户输入是“开新轮、插话、排队、拒绝还是打断”？
3. **工具管线**：工具能力、并发、流式执行、审批、沙箱与结果预算在哪里统一编排？
4. **上下文管理**：何时裁剪、何时摘要、如何重注任务状态、如何保住缓存前缀？
5. **权限来源**：规则、模式、沙箱、Hook 与人工审批的优先级和 provenance 是什么？
6. **持久化与协议**：事件、队列、审批、恢复状态如何跨客户端与重启保持一致？
7. **扩展接缝**：Hooks、Skills、Plugins、MCP 与子代理如何在不污染内核的前提下接入？

Codex 把第 1、2、6 做成了显式协议；Claude Code 把第 3、4、5 的细节和 TUI 投影打磨得最深；Agy 把第 7 的广度与角色协议铺得最开。**Mote 下一步最该加强的，是第 1、2、4、5 的契约与不变量，同时保持第 3、7 的轻量实现。**

## 3. 功能清单对照

> Agy 列中带 `*` 的条目来自 `--help`、内嵌 changelog、二进制字符串或只读 schema，未经真实 TUI 实机验证；标 `?` 表示证据不足。Claude Code 列只统计在 v2.1.87 源码中存在完整调用链的可见主干，编译期 / 灰度 flag 与缺失模块不计入“有”。

### 3.1 交互入口与会话

| 能力 | Codex | Claude Code | Agy | Mote |
|---|---|---|---|---|
| 交互 TUI | 有；app-server 客户端，ratatui，owned / 终端 scrollback 双模式 | 有；自研 Ink + React，prompt / transcript 双屏 | 有*；全屏与 inline、自定义 statusLine、Vim | 有；Bubble Tea v2 + viewport + textarea |
| Headless / 脚本 | 有；`codex exec` | 有；`-p` / `--print` | 有*；`-p` / `--print`，带超时 | 有；`-p` / `run` / `exec` |
| 结构化输出 | JSONL 事件、`--output-schema`、最后一条消息文件 | `text / json / stream-json`、`--json-schema` | `text / json / stream-json`、`--json-schema` | `text / json / stream-json`、`--output-schema`、原子输出文件 |
| 流式输入 / 嵌入 | app-server 双向 JSON-RPC（stdio / UDS / WS） | `--input-format stream-json`；SDK 控制协议 | `--input-format stream-json`；ACP stdio；内置 `agentapi`* | JSON-RPC stdio `rpc`；无 stream-json 输入循环 |
| 编辑器 / ACP | 无 ACP；app-server 供 IDE / Desktop / SDK 使用 | 无 ACP；SDK / stream-json 控制协议、IDE MCP 通道 | 有*；ACP 支持 load / resume / fork、权限、命令广播等（changelog） | 有；ACP 支持 new / list / load / resume / prompt / cancel / set_mode / set_config_option，缺失部分扩展 |
| Web / 远端 | TUI `--remote` 连 daemon / WS；Cloud / Desktop；app-server-daemon | Remote / Bridge / SSH / Direct Connect 多为内部或 flag；无本地 Web UI 主干 | `--hub` 本地 Web UI*；Remote Control 守护进程*；remote-agent* | `serve` 内嵌 Web Terminal、HTTP/SSE/WS；独立多租户 gateway；无远端 TUI 接管 |
| 恢复 / fork / 回退 | resume / fork / archive / delete；thread-store 支持 revert | `--resume`、`--fork-session`、`/branch`、`/rewind`；JSONL 父链 + 文件快照 | resume / fork / rewind / archive；每会话 SQLite + 汇总 FTS* | resume / fork / rewind；SQLite 分支树 + 文件快照 + 分支 FTS |
| 队列 / 插话 | Enter 提交、Tab 排队；`turn/steer`；队列编辑；持久队列可重排 | 忙时提交入队；优先级 `now > next > later`；Esc 弹出可编辑队列；插话在工具批次后注入 | 排队消息可编辑、`Send Now`、steering、取消处理* | 持久 steer / followup 后端；TUI 忙时 Enter=steer、Tab=queue，仅显示计数 |
| 计划 / 审查 | plan mode；Review 为独立 `ReviewTask`；`/review` | 计划保存为文件；`EnterPlanMode` / `ExitPlanModeV2`；`/review` 等 | plan mode + 双模型交接*；`/diff`、`/artifact` 审查* | `/plan` 只读 + 步骤清单 + `/plan approve`；`/review` 只读审查；单模型 |
| 后台任务 | unified exec 后台终端、`/ps`、`/stop` | 统一 `Task` 抽象（shell / agent / remote / 队友等）；输出落盘；界面 `Ctrl+T` | `manage_task` / `schedule` / `Ctrl+B` / `/tasks`* | `/tasks` 管理后台 shell / PTY；后台子代理；无定时调度 |
| 子代理 / 协作 | v1 / v2 两套多代理工具、`AgentRegistry`、message board、agents overview | 同步 / 异步 / worktree / 条件 fork/remote；teams/swarm 为 opt-in | `define/invoke_subagent`、通信 / inbox、workflow、swarm、best-of-N* | `spawn_agent` / list / wait / answer / send / cancel；同步与后台，费用 / 并发共享；批量委派待做 |
| Worktree | `--worktree`、fork 带 worktree、TUI agents overview `w` 新建；绑定 thread | `--worktree`、`EnterWorktree` / `ExitWorktree`、子代理独立 worktree | fork workspace / 子代理工作区* | 可写后台子代理自动创建 detached worktree；显式 diff → digest 校验 → merge / discard；重启后隔离目录不恢复 |

### 3.2 工具、上下文与记忆

| 能力 | Codex | Claude Code | Agy* | Mote |
|---|---|---|---|---|
| 内置文件工具 | 无 `read_file` / `grep`；阅读靠 shell / MCP；修改走 `apply_patch` | 有 `FileRead` / `Edit` / `Write` / `Glob` / `Grep` 等富工具集 | 有 `view_file` / `write_to_file` / `edit_file` / `grep_search` / `find_by_name` 等（高） | 有 read / write / edit / delete / move / list / glob / grep + 延迟 `apply_patch` |
| Shell / PTY | `unified_exec`：PTY、yield 250ms–30s、最多 64 后台进程、1 MiB / 10k tokens 输出上限、`write_stdin` | `Bash` / `PowerShell`、后台任务、输出文件与停滞检测 | `run_command`、后台、PTY、`command_status` / `send_command_input`（高） | `run_command`、`bash_output` / `kill_shell` / `write_stdin`、Unix PTY、分页日志、超时与取消 |
| 流式工具执行 | 有；流式 item 用有序 future 处理并执行工具 | 有；`StreamingToolExecutor`（受灰度门控），完整 tool_use 即入队 | 未验证 / 取决于实现（?） | 无；模型流结束后再整批执行 |
| 并行工具 | 工具声明并行能力，`RwLock` 读写门；`exec_command` / `write_stdin` 可并行，MCP 条件并行，`apply_patch` 独占 | 按 `isConcurrencySafe(input)` 分区，默认并发 10；连续安全块并发、其余串行 | 未验证（?） | 连续的只读且 `ParallelSafe` 工具并发，默认上限 4；写工具串行 |
| 延迟工具 / 搜索 | `ToolExposure` 六类暴露面 + tool search + namespaces | `shouldDefer` + `ToolSearchTool`，MCP 默认按需展开（`defer_loading` / `tool_reference`） | `tool_search_config`、MCP 懒加载 `call_mcp_tool`、eager 配置（高） | active / deferred 两类 + `tool_search` 按轮激活 + `codemode` 内调用工具 |
| 工具结果预算 | 截断与持久化机制内嵌执行层 | 每工具 `maxResultSizeChars` + 持久化预览；聚合预算 + `ContentReplacementRecord` 随会话持久化 | 有截断 / 输出上限字符串，细节未知（中） | 全局 30 KiB 落盘 + 头尾预览；未按工具或每轮聚合设预算 |
| 上下文压缩 | pre-sampling 自动压缩 + 手动；窗口跟踪；保留 pending input / 目标 / 最近结果；支持服务端 remote compaction v2 fallback | 5–6 层：结果预算 → snip → microcompact → collapse → session memory / 全量摘要 → blocking limit；连续失败 3 次熔断；压缩后重注文件 / plan / tasks / skills | 自动 / 手动 `/compact`，checkpoint 摘要，旧步骤可回放；具体裁剪未知（中高） | 单层摘要（输入尾部约 24k 字符，输出 1024 token）；保留原任务与最近完整 exchange；自动 / 紧急各一次 |
| Prompt 缓存 | 强依赖 Responses API 的 WS 预取、sticky routing、previous_response_id 等 Provider 能力 | 系统提示静态 / 动态边界、内置工具连续前缀、单消息级缓存断点、TTL 锁存、字节不可变、击穿检测、fork 共享前缀 | 未验证（?） | 请求确定性序列化；Anthropic 顶层 `cache_control: ephemeral`；动态段与工具前缀未分层 |
| 跨会话记忆 | 两阶段 memories 流水线：rollout 抽取 → state DB → 整合到 `~/.codex/memories` | `memdir`：4 类记忆，`MEMORY.md` ≤200 行 / 25 KB；后台提取 + Dream 整合；按需预取 | 内置 memory 插件：`MEMORY.md` / `preferences.md` / `topics/*.md` 严格限额 + etag + 防擦除整理（高） | 无自动记忆；项目指令 MOTE / AGENTS / CLAUDE.md + skills；路线图列为待评估 |
| 技能 | `SKILL.md` + built-in `.system`，`$` mention，按需加载 | 列表预算为上下文 1%，正文懒加载；`allowed-tools` / `model` / `effort` / `context:fork` | `SKILL.md` 渐进加载、`/<skill>` 触发、预加载与预算裁剪（高） | `load_skill` / `read_skill_resource`，系统提示仅摘要；资源 128 KiB 上限 |
| 代码模式 / 浏览器 | V8 code-mode host（仅暴露 `exec` / `wait`）；提供 `web_search`、`view_image` 等原生工具，浏览器 / 外部应用主要经连接器或 MCP | 无通用 JS code-mode；`WebFetch` / `WebSearch`、Chrome / 浏览器工具受配置与 flag 控制 | 浏览器子代理与独立沙箱、`generate_image`、workflow 脚本（高） | MoeJS `codemode`（可调用任意已允许工具，走同一门控）；agent-browser 会话隔离 + 产物交付 |

### 3.3 安全、审批与扩展

| 能力 | Codex | Claude Code | Agy* | Mote |
|---|---|---|---|---|
| 审批模式 | `AskForApproval`：OnRequest / Never / Granular 等 + 三档 sandbox | 外部 5 模式（default / acceptEdits / plan / dontAsk / bypassPermissions）；`auto` 与 `bubble` 为内部 / flag | CLI 暴露 `accept-edits` / `auto` / `plan`；二进制还出现 default/ask，命名不一致（高） | 刻意收敛为 `auto` / `yolo` + `plan` 只读边界 |
| 审批决策模型 | 一次 / 会话 / execpolicy 前缀 / 网络主机规则 / MCP 策略修订 / 拒绝 / 取消 | 每工具专属对话框；“don't ask again”按规则作用域保存；接受 / 拒绝均可带反馈；`Ctrl+E` 解释规则 | 一次 / 本会话 / 持久允许 / 持久拒绝；可编辑权限字符串；headless 默认软拒绝 | `y` 一次、`a` 相同工具 + 参数本会话、`n` / `Esc` 拒绝、`f` 拒绝并反馈；策略命中原因与 diff 展示 |
| 权限管线段数 | 工具分发 + 策略 + execpolicy + Guardian；`ToolOrchestrator` 统一重试 | 10 步：deny → ask → 工具检查 → 强制询问 → 内容级 ask → bypass-immune `safetyCheck` → bypass → allow → 默认 ask；无头与子代理后处理 | 模式 → 规则 → Hooks → 确定性 pre-check / 受保护路径 → 可选 LLM Guardian / Proctor → 审批；顺序为中 | 保护路径 → 灾难命令 → deny → plan 硬边界 → ask → 敏感路径 / 凭据命令 → 破坏性命令 → 浏览器 eval → allow → 模式策略 |
| Shell 安全 | `execpolicy` 前缀 / 规则文件 + 沙箱 + 拒绝后升级重试 | tree-sitter / legacy 解析复合命令，逐子命令检查规则与沙箱排除；解析超时 fail-closed；只读验证驱动并发判定 | 命令正则 / 启发式 + PolicyGuardian 预检；changelog 显示多次修复绕过 | `splitCommandSegments` 做危险 / 凭据命令分类；命令 glob 规则；普通命令在 `auto` 下放行、由 OS 沙箱约束，`yolo` 跳过常规审批 |
| OS 沙箱 | macOS Seatbelt、Linux bwrap + Landlock/seccomp、Windows RestrictedToken / MXC | 外置 `@anthropic-ai/sandbox-runtime` 适配层；文件系统 / 网络策略配置 | 可选 `--sandbox`；macOS `sandbox-exec` / exebox、bwrap 字符串（高 / 中） | macOS Seatbelt、Linux bwrap + prlimit；默认 `workspace-write` + `require=true`；Windows 明确非目标 |
| 网络 / 污点 | 独立 MITM 网络代理、域名策略与凭据代理 | 域名权限对话框、沙箱网络策略、WebFetch 规则 | URL 策略、浏览器沙箱、`untrusted_page_content` 标签 | 出口 allow / deny、重定向检查、浏览器出口隔离声明；工具输出污点后重新审批执行 / 外部调用 |
| Hooks | 14 事件；command / MCP runner；matcher；trust；可参与 PermissionRequest / Pre/PostToolUse | 27 事件 × 4 执行器（command / http / prompt / agent）；异步 Hook；启动配置快照；HTTP SSRF 防护 | hooks.json：SessionStart / PreToolUse / PostToolUse / PreInvocation / PostInvocation / Stop 等；支持 deny / ask / force_ask / overwriteResult 与 fail-open/closed（高） | 4 事件：`user_prompt`、`before_tool`、`after_tool`、`stop`；JS/TS 插件内同步执行，超时 / 内存隔离 |
| 插件 / 扩展市场 | 插件 manifest（skills / MCP / apps / hooks）+ 市场 + 专用 plugin-host | 完整插件包（commands / skills / agents / hooks / MCP / LSP）+ 市场与依赖解析 | plugin install / import（Gemini、Claude）/ validate / link / 市场 + sidecar（高） | MoeJS JS/TS 插件（工具 / 命令 / Hooks），热重载失败保留旧版；清单与权限管理待做 |
| MCP | stdio / streamable HTTP、OAuth、elicitation、资源缓存、策略修订 | 9 种传输、OAuth 2.1 / XAA、elicitation、按需 ToolSearch、通道通知 | stdio / HTTP、OAuth、elicitation、懒加载（高） | stdio / HTTP / SSE、OAuth 2.1（发现 / PKCE / 刷新 / 撤销）、延迟工具与资源支持 |
| 多模型 / 配额 | 以 OpenAI 为主，支持 OSS provider；云任务与配额 | 主要为 Anthropic / Bedrock / Vertex / Azure；用量与成本追踪完整 | Gemini 4 / Orchestrator / Claude 5.5 等 20 个模型；配额 / credits 面板（高） | DeepSeek / OpenAI / Anthropic / 兼容端点；预算上限与按会话用量，无官方配额体系 |

## 4. TUI 交互逻辑

TUI 的差异不只是“好不好看”。真正决定可用性的是四件事：**输入如何被提交和打断、运行态如何被投影、模态如何排队、历史会话如何被重新进入**。这一节按“事件流 → 输入 / 队列 → 模态 / 权限 → 阅读 / 会话 → 终端集成”拆解三家实现，再与 Mote 对照。

### 4.1 Codex：BottomPane 视图栈 + app-server 事件投影

**事件与渲染**

- 终端层事件只有 `Key / Paste / Mouse / Resize / Draw / Resume / FocusGained / FocusLost`（`codex-rs/tui/src/tui.rs` L678–L701）；app-server 通知经事件分发转成 `AppEvent`，注入单个 `tokio::select!` 主循环，处理后统一重绘（`tui/src/app/startup.rs` L1933 起）。重绘由 `FrameRequester` 合并请求，避免事件风暴下反复刷新。
- 渲染使用 ratatui + crossterm，但**已定稿历史不是每帧重画**：`insert_history_lines` 用转义序列把 cell 写到终端 scrollback 上方（`tui/src/insert_history.rs`）。因此同一套代码支持两种模式：TUI 自己拥有 transcript 的 alt-screen 模式，以及使用终端原生 scrollback 的 inline 模式（`tui/src/transcript_mode.rs`；CLI `--no-alt-screen`）。
- 所有底部交互走 `BottomPaneView` trait 与 `ViewStack`：composer、斜杠 / 文件 / 技能弹窗、审批、MCP elicitation、结构化提问表单共享一个“栈顶接收输入”的模型；`ViewPresentation::Inline / Centered` 决定弹层是内联还是居中并保留下层背景。

**输入、命令与队列**

- `Enter` 提交；任务运行时 `Tab` 请求排队，空闲时 `Tab` 等同提交；不能立即提交时（例如图片准备中）暂存到 `queued_user_messages`，不会静默丢输入（`tui/src/bottom_pane/chat_composer.rs` 文档与提交逻辑）。
- 队列是一个显式状态对象：`queued_user_messages`、`pending_steers`、`rejected_steers_queue`、提交中消息、中断后待提交 steer 等分开维护（`tui/src/chatwidget/input_queue.rs`）。`Shift+Left` / `Alt+Up` 可编辑排队消息，`Shift+Right` / `Alt+Down` 回退 prompt stack（`tui/src/keymap.rs` L2116–L2121）。
- `@` 打开统一 mention 弹窗（文件 / 插件 / 技能），`$` 绑定技能 / 插件，`!` 进入 shell 模式；单独的 `paste_burst` 状态机处理 Windows 等终端把粘贴拆成 `key + Enter/Tab` 的情况。
- `SlashCommand` 按展示频率手排，并声明“任务运行中是否可用”“侧对话是否可用”“断线时能否本地执行”等元数据（`tui/src/slash_command.rs`）。这让 `/model`、`/plan`、`/agents` 等命令不会在错误时机出现或失效，而不是简单按字母列出全部命令。

**审批与关键 UX**

- 审批弹窗的选项直接映射后端决策：`y` 批准、`a` 本会话批准、`p` 按前缀 / execpolicy 批准、`d` 拒绝并让模型继续、`n` / `Esc` 取消，`Ctrl+A` 全屏查看、`o` 打开来源线程。选项不是写死的按钮，而是与 `ReviewDecision` 一一对应。
- 快捷键可配置并做冲突校验；特别禁止同意 / 拒绝类动作绑定非 ASCII 字符，避免输入法或键盘布局误批准（`tui/src/keymap.rs` L2435–L2520）。`/vim` 提供 composer Vim 模式。
- 额外但有启发性的设计：`/side`（别名 `/btw`）会 fork 当前线程，加入隐藏 developer 边界提示，把继承历史标记为“仅参考”，父线程需要审批 / 输入时在侧栏提示；`/agents` 总览让用户用单键完成 resume、fork、新建任务、worktree、停止、归档、重命名。

### 4.2 Claude Code：双屏 + 模态优先级队列 + 可编辑命令队列

**事件流**

```text
stdin 字节
  → ink parse-keypress（bracketed paste / CSI u / modifyOtherKeys）
  → KeybindingProvider（上下文 + chord + stopImmediatePropagation）
  → PromptInput（编辑 / 粘贴占位 / 图片引用 / Vim / 历史搜索 / ! 模式）
  → REPL.onSubmit（立即型命令 → remote 分支 → handlePromptSubmit）
  → QueryGuard 忙则入队，否则 executeUserInput → query() 状态机
  → 事件：handleMessageFromStream → 本地 state / streamingText / streamingToolUses
  → Messages / VirtualMessageList，权限请求进入工具专属对话框队列
```

（主要锚点：`screens/REPL.tsx` L571–L572、L2584–L2803；`utils/handlePromptSubmit.ts` L120–L387；`utils/QueryGuard.ts`。）

- **双屏**：`screen` 只有 `prompt | transcript`。`Ctrl+O` 在两者间切换，transcript 是冻结快照，不走实时流，因此可以稳定滚动、搜索与复制；`Ctrl+C` / `Esc` / `q` 退出。这比“把长会话放在不断追加的同一个 viewport 里”更不容易被流式输出顶走位置。
- **模态优先级队列**：`getFocusedInputDialog()` 按固定顺序选择当前模态：退出 → message selector → 权限 / 提问 / 其他对话框，而且**用户正在输入时会抑制打断类对话框**（`REPL.tsx` L2015–L2068）；每类模态各有自己的待决队列（工具权限、AskUserQuestion、sandbox、elicitation、计划）。
- **输入细节密度高**：
  - `PromptInput` 支持 `prompt` / `bash` 模式（`!` 前缀）、`[Pasted text #N]` 长文本占位、`[Image #N]` 图片引用、stash（`Ctrl+S`）、外部编辑器（`Ctrl+G` / `Ctrl+X Ctrl+E`）、历史上下键、slash / `@` 文件 / shell 历史 / MCP 资源 / Agent 类型统一补全、Vim 输入状态机。
  - 默认键位：`Ctrl+R` 增量反向搜索 JSONL 历史；`Ctrl+O` 切 transcript；`Ctrl+T` 在任务 / 队友视图间切换；`Shift+Tab` 循环权限模式；`Meta+P` 选模型；`Alt/Shift+Down/Up` 调 reasoning effort（`keybindings/defaultBindings.ts`）。
  - **双击安全**：空闲且有可编辑排队输入时按 `Esc` 把队列弹回输入框继续编辑；输入非空时双击 `Esc` 清空；空输入双击 `Esc` 打开 rewind 的 `MessageSelector`（约 800ms 窗口）。`Ctrl+C` 忙时取消，空闲双击退出；有选区时优先复制。
- **排队 / 插话 / 中断的明确区分**：
  - 忙时提交**默认入队**，不抢断模型流；队列有 `now > next > later` 优先级。`now` 到达会触发 `abort('interrupt')`；`next/later` 在工具批次结束后由 `queryLoop` 消费，作为 `queued_command` attachment 在下一轮模型请求前注入（`query.ts` L1570–L1641）。
  - 如果当前工具声明可中断（`interruptBehavior: 'cancel'`，如 Sleep），提交会直接打断；不可中断的写工具继续执行，避免半途破坏状态。
  - `user-cancel` 会保留已流式输出的部分文本为 assistant 消息并补中断标记；`interrupt`（已有新用户消息接续）不额外追加中断文本。所有中断 / 降级都为未完成的 `tool_use` 生成合成 `tool_result`，保持配对不变量（`query.ts` L1015–L1051、L1495–L1512）。
- **权限对话框按工具定制**：`PermissionRequest` 为 Bash、Edit / Write、WebFetch、ExitPlanMode、Skill、AskUserQuestion 等选择专属组件，展示命令 / diff / 域名 / 计划；支持 `Ctrl+E` 查看权限解释、拒绝并附反馈、`Yes, and don't ask again` 写入规则；批准后立即重新评估同队列的其他待决请求（`REPL.tsx` L2362–L2375）。
- **终端集成**：`StatusLine` 可配置命令；终端标题动画；OSC 9;4 进度；OSC 21337 标签页状态（idle / busy / waiting）；iTerm2 / Kitty / Ghostty / Bell 通知，并经 `wrapForMultiplexer` 适配 tmux；权限弹窗等待过久会推送系统通知。
- **代价**：`REPL.tsx` 5,005 行、约 30 个本地 `useState`，与全局 `AppState`、模块级命令队列并存；`Tool` 契约夹带 UI 渲染方法，使 headless 复用需要大量 stub。这些正是 Mote 应避免的部分。

### 4.3 Agy：高密度终端工作台（基于帮助、字符串与 changelog 的还原）

> 以下多为高置信字符串 / changelog 证据，未逐项在真实 TUI 中验证；布局细节为低置信，不据此下精确结论。

- **模式与提交**：`Shift+Tab` 循环执行模式（字符串提示 `default, accept-edits, plan`，同时存在 `auto`；与顶层 `--mode accept-edits|auto|plan` 命名不一致）。`Enter` 发送，`Esc` / `Ctrl+C` 中断，输入法或附件未就绪时提交会等待。
- **队列与后台化**：运行中继续输入会排队，显示 Queued Messages；字符串 `Press %s to edit queued messages` 与网页侧 `Send Now` 表明队列可编辑、可立即发送；取消 turn 后队列曾卡住并已在 changelog 中修复。`Ctrl+B` 将长任务送到后台，`/tasks` 打开后台任务、子代理与 workflow 列表。
- **阅读态**：full-screen 下空 prompt 连按两次 `Esc` 进入 transcript 浏览；支持 `/` 搜索、`[` / `]` 跳转用户 prompt、`r` 把历史 prompt 载回输入框重发（不改文件）、`c` 复制、`f` 查看完整 diff。工具与思考默认折叠，`Ctrl+O` 展开 / 收起。
- **编辑与输入**：`Ctrl+G` 外部编辑器；`Ctrl+R` 审查待处理 artifacts；`Ctrl+L` 清屏并保留底部 prompt；`/` 自动补全命令与技能；`@` 提及文件 / 会话 / 项目；`!` shell 模式；Vim 模式（Normal / Insert / Visual）；`/keybindings`、`/theme`、`/config`、`/settings` 面板。
- **审批与审查**：文件编辑确认可 `f` 看完整 diff；选项包含一次 / 本会话 / 持久允许、持久拒绝；`/diff` 支持 All Changes / Per Turn 与行内评论；`/artifact` 审查产物；子代理 / workflow 的审批会转发到父会话。
- **会话浏览器与状态**：`/resume` 按 workspace 分组，显示 ID / 标题 / 预览 / 步数 / 时间 / 磁盘占用，`Ctrl+F` 临时切换视图；自定义 `statusLine` 命令接收含 context 百分比、工具确认状态、子代理状态的 JSON；`/btw` 提供旁路提问；`/rewind` 默认只回退对话、不改文件（与 Mote 的文件 + 消息回退语义不同）。

### 4.4 交互能力对照

| 维度 | Codex | Claude Code | Agy | Mote 当前 |
|---|---|---|---|---|
| **渲染与布局** | ratatui + scrollback 写入；alt-screen / inline 双模式；`ViewStack` 弹层栈 | 自研 Ink + Yoga + 整数池屏幕；prompt / transcript 双屏 | Go + 终端渲染依赖；全屏 / inline；可配置 statusLine | Bubble Tea viewport + 全屏 alt-screen；输入 dock；无独立 transcript 屏 |
| **状态来源** | app-server 通知 → `AppEvent` → 主循环 → 重绘 | 本地 `useState` + `AppState` + 模块级队列 + `QueryGuard` | 会话引擎事件（推断） | `Runtime` 事件 → `handleEvent` → `entries` / viewport |
| **提交与排队** | Enter 提交 / Tab 排队；队列可编辑；prompt stack | 忙时入队；优先级 `now/next/later`；Esc 弹出编辑；可中断工具例外 | 排队可编辑、`Send Now`、steering | 忙时 Enter=steer、Tab=queue；`/queue` 只查数量，无列表 / 编辑 |
| **中断语义** | Esc 中断 turn；取消令牌贯穿采样 / 工具 | Esc / Ctrl+C；区分 `interrupt` / `user-cancel`；保留部分文本；合成 tool_result | Esc / Ctrl+C；取消期间新输入进入队列 | Esc / Ctrl+C 取消整个 turn；缺少“仅取消当前可中断步骤” |
| **历史与搜索** | Ctrl+R 历史搜索、F3 transcript 搜索、Ctrl+G 外部编辑器 | Ctrl+R 流式历史搜索、Ctrl+G 外部编辑器、Ctrl+O transcript、Vim / stash | Ctrl+R artifacts、Ctrl+G 编辑器、transcript 搜索 / 跳转 / 重发、Vim | 仅进程内 history；`/search` 搜会话；`Ctrl+O` 展开最近输出；无外部编辑器 |
| **审批呈现** | 选项映射审批决策；全屏；来源线程 | 每工具专属对话框、解释、反馈、持久规则 | 专属预览、持久允许 / 拒绝、diff 查看 | 统一模态：diff / JSON、原因、`y/a/n/f`；无全屏细节 / 规则解释 |
| **任务 / 子代理** | agents overview 单键操作；`/ps` `/stop` | `Ctrl+T` 任务 / 队友视图；底部状态胶囊 | `/tasks` 托盘；子代理详情 | `/tasks`、`/agents` picker + 底部计数 + 实时步骤清单；入口较分散 |
| **会话浏览** | resume / fork picker，支持分页、过滤、预览 | `ResumeConversation` / `LogSelector`；MessageSelector rewind | `/resume` 分组 / 搜索 / 视图切换 | `/resume` 当前 workspace picker，含首条 prompt 预览、元数据、过滤 |
| **键位与终端集成** | 可配置 keymap + Vim；ASCII 审批键校验；statusline / title 扩展 | 上下文 + chord + 用户覆盖；OSC 9;4、21337、标题、通知 | `/keybindings`、主题、statusLine JSON、通知 | 固定快捷键表；主题 dark / light；OSC 7501 状态、OSC52、鼠标选区 |

### 4.5 三条产品线的收敛信号与 Mote 的直接启示

三款产品独立演化出高度重合的交互模式，这比“某一家这么做”更有参考价值：

| 收敛的交互模式 | Codex | Claude Code | Agy | Mote | 判断 |
|---|---|---|---|---|---|
| 可编辑的排队消息 | 有（Shift+Left / Alt+Up） | 有（Esc 弹出） | 有（编辑键 + Send Now） | 队列后端有，TUI 无 | **P0：补齐 `/queue` 列表 / 编辑 / 撤回 / 清空** |
| 外部编辑器编辑长 prompt | Ctrl+G | Ctrl+G / Ctrl+X Ctrl+E | Ctrl+G | 无 | **P0：低风险、高感知** |
| 历史搜索 / 可回溯输入 | Ctrl+R + prompt stack | Ctrl+R 流式历史 | transcript 历史重发 | 仅进程内上下键 | **P0/P1：先持久历史 + Ctrl+R，再做 transcript 屏** |
| 独立 transcript 阅读态 | Ctrl+T / F3 | Ctrl+O 冻结屏 | Esc Esc | `/search` + 展开，无独立屏 | **P1：复用已有 search / entries，避免重写搜索** |
| 剪切 / 暂存 / 双击保护 | 可配置 keymap | stash、双击清空 / 退出 / rewind | 双击退出、Vim | Ctrl+C 双击退出已具备 | **P1：优先做键位表与审批键校验，Vim 可选** |
| 上下文与费用可见 | 状态栏 + `/status` | 状态栏 + `/context` + `/cost` | statusLine JSON + `/context` | `/status` + `/context` + footer | **保持现有简洁展示，补缓存命中率即可** |
| 旁路提问 `/btw` | `/side` / `/btw` | `/btw` | `/btw` | 无（计划中待评估） | **P2：适合复用前缀缓存的轻量能力** |
| 双模型规划 / 执行 | 无直接对应 | 由子代理 / model 切换组合 | **显式 plan 交接协议** | 单模型 plan | **P2：有价值的差异化选项，不必做成新权限模式** |

**Mote 当前最值得保留的 TUI 特征**：`/help` 分组与单一命令表（`internal/transport/tui/help.go`）、步骤清单、思考 + 工具活动摘要、OSC 7501 状态、resume 的 prompt 预览、与 `--mode` 一致的双审批模式。这些已经接近甚至超过部分竞品的可读性，下一步应优先补“可控性”而不是再增加命令数量。

## 5. Harness 深挖：循环、工具、上下文、权限与持久化

### 5.1 Agent 循环与失败恢复

| 产品 | 循环骨架 | 恢复 / 中断能力 | 关键不变量 |
|---|---|---|---|
| **Codex** | `SessionTask`（Regular / Review / Compact）→ `run_turn` 多步循环；`ActiveTurn` / `TurnState` / `RunningTask` 分离；`turn_input.rs` 是决定“开新轮 / steer / 拒绝”的唯一入口 | 流式采样支持中断与 drain；工具检查取消令牌；采样失败重试 / 降级由 ModelClient 封装；任务切换时 `abort_all_tasks(Replaced)` | 输入判定、持久化、hooks、采样分阶段；队列与 steer 都进入同一 `TurnInput` 通道 |
| **Claude Code** | `query()` 内 `while (true)`；每轮显式构造 `State` 并附 `transition`；`QueryEngine` 单独承担 headless / SDK 会话壳体 | 模型降级 tombstone；413 暂扣后先 collapse 再 reactive compact；max output 升级或最多 3 次续写；Stop hook 阻断与防死循环；token budget 续跑；中断时补齐合成 `tool_result` | `tool_use` / `tool_result` 必须成对；不原地修改历史消息；API 错误不走 Stop hook；每类重试有次数上限或状态守卫 |
| **Agy** | Step / Trajectory 模型；工具调用 → 策略 / Hooks / 审批 → 沙箱执行 → 结果写回 step → 继续（高，细节为中） | 取消传播到工具 / 子代理；队列取消修复；plan 交接 gate 与周期 review（高） | 计划模型与执行模型通过显式工具与隐藏消息交接；未完成计划前编辑工具被 gate 拒绝 |
| **Mote** | `Engine.RunTurn` 单循环：构建上下文 → 压缩检查 → 模型流 → 执行工具批次 → 写回消息；最多 50 步 | 无效工具 JSON 重试 2 次；413 紧急压缩 1 次；连续 4 次相同工具调用停止；取消 / 预算 / 最大步数；`paired()` 修复残缺工具对 | 工具调用与结果始终持久化配对；所有工具经 `ExecuteToolGate`；turn 有持久化 trace 与终态 |

**Mote 的具体差距**（[run.go](../../internal/core/engine/run.go)）：

- 恢复分支写在主循环的 `if err` 内，缺少统一的 `transition_reason` / 可测试状态；没有针对 `max_output_tokens` 截断的自动续写或输出上限升级。
- 自动压缩与紧急压缩都直接调用同一个 `compact()`（[context.go](../../internal/core/engine/context.go) L93–L170）；没有连续失败熔断，也没有把“本轮为何重试 / 压缩”暴露到 trace 供诊断。
- 循环检测按“相同工具 + 参数 + 结果”的签名重复 4 次触发，只覆盖无进展场景；对“反复改同一文件但没有验证”“plan 与实际执行不一致”这类语义循环没有约束。

**建议**：不必照搬 Claude 的庞大状态机，但应把 `RunTurn` 中的继续原因收敛成一个小的、显式的枚举（`next_turn`、`overflow_compact_retry`、`invalid_tool_args_retry`、`max_output_continuation`、`stop_hook_continue` 等），并让三件事成为可测试不变量：**每个 `tool_use` 必有结果、每个重试有上限、每个结束原因都写入 trace 与事件**。

### 5.2 工具执行管线

- **Codex**：工具分为 `ToolSpec`、`ToolExecutor` 与 `ToolExposure`；每步由 `ToolRouter` 构建模型可见工具。并行能力由工具自身声明，`ToolCallRuntime` 用 `RwLock` 区分并行读锁与独占写锁；`exec_command` / `write_stdin` 声明可并行，MCP 仅服务器声明或只读注解时并行，`apply_patch` 独占。`unified_exec` 管理 PTY 进程池、后台终端、yield 窗口与输出上限。`ToolOrchestrator` 统一处理审批、沙箱、沙箱拒绝识别与升级重试。
- **Claude Code**：`buildTool` 的默认值全部 fail-closed（非并发安全、非只读、破坏性默认 false、权限交给通用层）。`StreamingToolExecutor` 在模型仍流式输出时，完整收到一个 `tool_use` 就入队；连续 `isConcurrencySafe(input)` 的工具可并行，非安全工具独占且阻断后续结果。结果按原始调用顺序输出，进度可即时回放。**只有 Bash 失败会触发 sibling abort**，避免一个普通工具失败误杀同批任务；每个工具还可声明 `interruptBehavior: 'cancel' | 'block'`。
- **Agy**：工具面与 Codex / Claude 类似（专用文件工具、命令、后台任务、子代理、MCP、技能、记忆、浏览器子代理），并存在 `tool_search` 与 MCP 懒加载；缺少源码，无法验证其并发与流式实现。
- **Mote**：`Tool` 契约包含 `RiskLevel`、`ParallelSafe`、权限与分派；`executeToolBatch` 将**连续的只读且 `ParallelSafe`** 工具以默认 4 并发执行，其余严格串行（[gate.go](../../internal/core/engine/gate.go) L273–L329）。工具输出超过 30 KiB 会落盘并返回头尾预览（[registry.go](../../internal/tools/registry.go) L359–L395）；所有调用经过策略、插件 hooks、审批、审计与脱敏，这是很好的基础。

**差距与建议**：

1. **执行时机**：Mote 的 `llm.Provider.Stream` 只在流结束后返回完整 `Response`，`RunTurn` 随后才调用 `executeToolBatch`；多工具回合的首个工具启动时间等于整段模型生成时间。可评估以下增量路径：
   - 为 Provider 增加可选的事件化接口（解析出完整 `tool_call` 即回调），不破坏现有 `Provider` 接口；
   - 由引擎内的 `StreamingToolExecutor` 在流未结束时启动**只读且并发安全**的工具，结果仍按调用顺序落库与发事件；
   - 写工具仍在完整响应后执行；需要审批的调用进入现有审批流程，只在获批后执行。这样既能降低首工具延迟，又不改变写操作的回滚边界。
2. **并发安全应由输入决定，而非只靠静态标记**：Mote 已有 `ParallelSafe`，可以进一步允许工具声明 `ConcurrencySafe(args)`（例如只读 Git 命令与写 Git 命令），同时保留“默认不安全”的契约。
3. **中断粒度**：为耗时可取消的工具（后台等待、sleep、长只读命令）声明 `InterruptBehavior`，让“插话 / 取消可中断步骤”不必等待整批工具结束；写工具默认 `block`，避免半途破坏文件。
4. **结果预算分层**：在保留 30 KiB 落盘的基础上，允许每个工具声明上限，并在每轮请求前做一次聚合预算，避免多个 20 KiB 结果叠加把上下文推过压缩阈值；被替换 / 落盘的记录需要随分支持久化，重启和 fork 后保持一致。

**不建议学**：Codex 没有结构化文件工具而让读文件依赖 shell，提高了权限边界的模糊度；Mote 保留 `read_file` / `grep` / `glob` 等结构化工具是正确的。Claude 把 React 渲染方法塞进 `Tool` 契约，导致 headless / SDK 复用大量 stub；Mote 应保持工具契约纯 Go、事件与渲染分离。

### 5.3 上下文、压缩与 Prompt 缓存

#### 压缩策略对照

- **Codex**：`ContextManager` 管理历史与 token 估算；每步采样前检查自动压缩窗口；内联摘要与 remote compaction v2 并存（后者依赖服务端能力）；压缩后保留 pending input、当前目标与最近工具结果。`AGENTS.md` 沿项目根到 cwd 合并，受字节预算与超时约束。
- **Claude Code**：每轮请求前按序执行多层管线：
  1. 聚合工具结果预算 + 落盘预览；
  2. Snip（flag）裁剪旧片段；
  3. Microcompact 将旧的 Read / Bash / Grep 等输出替换为已清理标记（`CACHED_MICROCOMPACT` 依赖服务端 `cache_edits`，不可移植）；
  4. Context collapse（flag，读时投影）；
  5. Session memory 压缩或全量 LLM 摘要，阈值约为“有效上下文 − 13,000”，连续失败 3 次熔断；
  6. 压缩后重注：最近文件、plan / 任务状态、已加载技能、延迟工具与 MCP 指令增量、SessionStart hooks 等（`services/compact/compact.ts`、`autoCompact.ts`）。
- **Agy**：自动 / 手动 `/compact` 生成 checkpoint 摘要，旧步骤保留在磁盘并支持回放 / rewind；浏览器子代理有确定性压缩提示；具体裁剪算法未知（中）。
- **Mote**：`compact()` 把当前上下文压成一条 `kind=compaction` 消息，读取历史时保留 **压缩摘要 + 原始任务 + 最近的 steer / assistant / 工具结果 + 压缩后的消息**（[context.go](../../internal/core/engine/context.go) L16–L75）。这个“永不丢失原始任务和最近完整 exchange”的约束非常值得保留，也是 Mote 相较许多简单摘要实现的优势。

#### Mote 的三个具体问题

1. **摘要预算过小**：`compact()` 的摘要调用固定 `MaxTokens: 1024`（[context.go](../../internal/core/engine/context.go) L143），输入只取最后 24k 字符。长会话中，关键文件、决策与未完成事项容易被截掉。建议将摘要改为结构化模板（目标 / 已完成 / 修改文件 / 待验证 / 阻塞 / 未完成任务）并采用可配置预算（例如 2k–4k tokens 起），同时限制输入与输出的比例。
2. **Token 估算过粗**：`estimateTokens` 用字节数 `/4`（[context.go](../../internal/core/engine/context.go) L174–L198）。中文、日文等 CJK 内容会明显低估，图片则把 base64 长度计入而高估。Mote 的用户与办公场景多语言内容占比高，应至少改为按 rune / 内容类型估算，并用每轮 provider 返回的真实 `input_tokens` 对估算值做滑动校准（Mote 已有 `previousInput`）。
3. **Prompt 前缀稳定性不足**：
   - `runtimePromptBlock()`（[run.go](../../internal/core/engine/run.go) L555 起）把当前模式、沙箱、只读状态追加在系统提示末尾；`SystemExtra`、输出 Schema、项目指令与技能摘要也都进入同一个 `System` 字符串，切换模式、启用技能或 `tool_search` 激活工具都会改变系统提示前缀。
   - `SpecsFor()` 把 active 与 activated 的 deferred 工具合并后统一按名字排序（[registry.go](../../internal/tools/registry.go) L249–L281）；激活一个 deferred 工具会把新工具插入排序中间，导致工具 schema 前缀大段失效。
   - Anthropic 适配器只在请求顶层放一个 `cache_control: {"type":"ephemeral"}`（[anthropic.go](../../internal/llm/anthropic.go) L189），没有显式的稳定/动态边界。

**建议（不引入服务端专属协议）**：

- 将 System / 上下文拆成**稳定前缀**（身份、工作方式、工具规范、输出要求）与**动态块**（模式 / 沙箱、计划、项目指令、技能摘要、MCP 提示），动态块放在稳定前缀之后，或转换为消息级上下文。
- 工具池按“内置工具稳定排序为连续前缀 + deferred / 插件 / MCP 工具稳定排序为后缀”组装；激活新工具只追加后缀，不重排已有前缀。
- 在 trace 中记录 `cache_read / cache_creation`、系统提示与工具列表摘要（prefix digest）及变化原因；Claude 的 `promptCacheBreakDetection` 说明“可观测的缓存击穿”本身就是重要基础设施，但 Mote 只需轻量版本。
- 压缩采用“工具结果预算 → 旧工具输出清理 → 摘要”的阶梯；连续摘要失败达到阈值时停止自动重试并返回明确错误，而不是反复消耗模型调用。清理旧结果时保留原始 spill 文件指针与会话记录，确保 fork / resume 后一致。

### 5.4 权限、安全与审批哲学

| 维度 | Codex | Claude Code | Agy | Mote |
|---|---|---|---|---|
| **模式哲学** | 审批策略（何时问）与沙箱（能做什么）正交，支持细粒度 Granular | 模式最多：外部 5 种 + 内部 auto / bubble；能力与风险由模式切换 | 模式 + 规则 + Tool Permission（strict / default / always-proceed） | 刻意只有 `auto` / `yolo`，`plan` 是只读边界而非审批模式 |
| **确定性边界** | 策略 + execpolicy + 沙箱；审批结果可记为本会话 / 前缀 / 主机规则 | 10 步管线；内容级 ask 与 `safetyCheck` 优先于 bypass；解析失败 fail-closed | 规则 + 确定性 pre-check + 受保护路径；另有 LLM Guardian / Proctor | 规则（deny > ask > allow）+ plan 硬边界 + 受保护 / 敏感路径在 yolo 下仍拦截 + 污点审批 |
| **模型参与审批** | Guardian 自动审阅（可配置、可 shadow），但保留人工检查点 | `auto` 分类器为内部 / 灰度能力，连续拒绝有熔断 | PolicyGuardian / Proctor 作为额外安全层 | 不把模型判断作为放行条件 |
| **审批记忆粒度** | 一次 / 会话 / 前缀规则 / 网络主机 / MCP 策略 | 一次 / 规则作用域持久化；批准后重评估同队列 | 一次 / 会话 / 持久允许 / 持久拒绝；权限字符串可编辑 | 一次 / 本会话且参数完全相同 |
| **可解释性** | 决策类型映射到弹窗选项；来源线程可查看 | 专属对话框、规则解释、调试信息 | diff 预览、权限编辑 | 展示原因、diff / JSON；尚无“命中哪条规则 / 决策阶段”的结构化字段 |

**对 Mote 的判断**：

- **不要新增第 3、4 种常规审批模式，也不要引入概率型自动放行器。** Claude 的 7 种模式已被证明需要大量解释、循环逻辑和边界测试；Agy 的 changelog 反复出现前缀授权被环境变量注入绕过的修复。Mote 目前的“双模式 + plan + 确定性策略 + taint”更容易解释和审计，是优势而非短板。
- **值得补的是“可解释的 provenance”**：在决策结果与审批事件中携带阶段（如 `protected_path` / `sensitive_path` / `deny_rule` / `ask_rule` / `mode_default` / `session_grant`）与命中的规则文本。这样审批弹窗、审计、ACP `request_permission` 和 Web UI 都能展示“为什么弹窗”，而不只是“需要审批”。
- **前缀 / 主机规则的“可记忆审批”值得评估，但必须先做安全设计**：如果未来提供“本会话允许此后同类命令”，必须像 Claude 的 1g `safetyCheck` 一样保留 bypass-immune 类别，解析复合命令并剥离 `PATH`、`LD_*`、`BASH_ENV`、`NODE_OPTIONS` 等可改变语义的环境变量（Agy 的绕过记录正是反例）。在此之前，保持“相同参数本会话”已经足够安全。
- **Mote 的污点机制应继续强化而不是弱化**：当工具输出被标为不可信后，后续执行 / 外部调用重新审批，这种“数据流敏感”的约束比单纯的模式更接近真实风险。

### 5.5 会话持久化、协议与嵌入

| 维度 | Codex | Claude Code | Agy | Mote |
|---|---|---|---|---|
| **事实存储** | append-only rollout JSONL + SQLite 元数据镜像；`ThreadStore` 可替换 | 每会话 JSONL，`parentUuid` 父链 + sidechain；`ContentReplacementRecord` 等元数据 entry | 每会话 SQLite 轨迹库 + 汇总库 FTS5 + `brain/<id>` 工件 / transcript 日志 | SQLite 会话树 + 消息 + 文件快照 + trace + 事件 + 队列 + FTS5 |
| **恢复 / 分支** | resume / fork / archive / delete；thread-store revert；分页与搜索 | resume / `--fork-session` / `/branch` / `/rewind`；文件快照最多 100 个滑动窗口 | resume / fork / rewind / archive；`conversations clean/compact` 带备份与 undo | resume / fork / rewind；文件快照按消息恢复并检测外部修改；子代理独立会话 |
| **对外协议** | app-server JSON-RPC：约 200 个请求、8 类 ServerRequest、89 类通知；stdio / UDS / WS / in-process；per-scope 串行化 | SDK / stream-json 控制 schema（initialize、interrupt、can_use_tool、set_mode、rewind_files 等）；无 app-server 同等的统一协议 | ACP stdio（含 fork / 权限 / 命令广播 / 上下文用量等）；AgentAPI sidecar 与 Web Hub 另有接口 | 共享 `protocol` 事件；HTTP/SSE/WS 与 RPC 有 seq 与持久重放；desktop host API 已有 capabilities / state / queue / diff 等；TUI / headless / ACP 直接消费引擎事件 |
| **一致性风险** | 协议面膨胀、实验方法多、旧客户端兼容；但单一契约降低了语义漂移 | SDK / REPL 两条执行路径重复；JSONL 格式缺少显式 schema，迁移靠代码 | 多入口协议（ACP / Hub / Remote / AgentAPI）与命名漂移 | 同一操作在不同传输上的入口逻辑与默认策略不同；TUI / headless / ACP 没有会话内重放；部分保留事件尚未实时发送 |

**对 Mote 的具体建议**：

1. **先有一个共享的 `SessionService`（或 `SessionClient`）门面，再谈是否真的走 RPC。** 它统一承载：提交输入（含模式选择）、取消、队列操作、审批 / 提问回复、读取会话状态与分页历史、fork / rewind 预检。TUI / headless / ACP 可以继续进程内调用，但不再各自实现“忙时该做什么”“什么时候写用户消息”“如何清理待决交互”。HTTP / RPC 则在此之上做 seq、重放和幂等。
2. **协议类型单一来源。** Mote 已有 Go 结构体、Python / TS SDK 和跨客户端测试；下一步应从同一 schema 生成 JSON Schema / TS 类型与协议 fixture，至少覆盖事件、队列项、审批、Ask、错误与 capabilities。Codex 的 `app-server-protocol` 导出和 Claude 的 `controlSchemas` 都说明：**客户端一多，手写同步必然漂移**。
3. **补齐会话内重放与保留事件。** [架构文档](../architecture.md)已明确 TUI / headless / ACP 不提供 HTTP / RPC 同等的会话内重放；`protocol.go` 中 `tool_call_progress`、`subagent_update`、`audit` 仍标为 wire 兼容保留。建议按价值逐步启用：先让 subagent / 后台任务状态与审计成为所有面的实时事件，再决定是否为 ACP 增加持久游标；不要一次性加几十个 RPC。
4. **ACP 补齐与一致性**：Mote 当前有 `session/new / list / load / resume / set_mode / set_config_option / prompt / cancel` 和图片块，但未见 `session/fork`、`available_commands_update`、上下文用量与子代理审批转发。Agy 的 ACP 覆盖面说明编辑器集成用户会期待这些能力，可按真实需求逐项补齐。

### 5.6 扩展、Hooks 与多代理

- **Hooks 的数量不是目标，契约才是。** Codex 有 14 类事件、Claude 有 27 类事件且支持 command / http / prompt / agent 四种执行器与异步 Hook、Agy 的 `hooks.json` 支持 allow / deny / ask / force_ask 与 `overwriteResult`。Mote 目前只有 `user_prompt`、`before_tool`、`after_tool`、`stop` 四个同步事件。建议优先补生命周期事件和明确的失败策略，而不是立刻做四种执行器。
- **Skills 需要预算与运行时约束。** Claude 把技能列表限制在上下文 1%，正文懒加载，并真正执行 `allowed-tools` / `model` / `effort` / `context:fork`；Agy 有 rules / skills / workflows / MCP 共享预算与截断指针。Mote 已有 `load_skill` 与 `read_skill_resource`，但 front matter 只解析 name / description，尚无 `allowed-tools` 等运行时约束；可按需求补技能列表预算、正文懒加载与工具收窄。
- **MCP 生态 Mote 不落后。** Mote 的 OAuth 2.1（发现、PKCE、资源绑定、刷新、撤销）和工具延迟加载已经比较完整；下一步可借鉴 Claude 的 `tools/list_changed` 刷新、连接 / 鉴权失败的“可操作状态”以及 MCP elicitation 向 TUI / Web / ACP 的统一交互事件。
- **多代理路线应坚持 Mote 的“审查后合并”。** Codex 有 AgentRegistry、消息队列与 message board；Claude 有统一 `Task` 抽象、worktree、异步通知、文件邮箱与可选 teams。Mote 的 worktree 子代理从已提交 HEAD 创建、以 diff 摘要校验后再合并，在多租户和不可信内容场景下更安全。应补的是**指挥中心与批量委派**，不是自动合并或 swarm 分屏。
- **避免多版本工具并存。** Codex 同时存在多代理 v1 / v2 工具名与消息格式，Claude 也存在 V1 / V2 任务面板与计划工具；迁移期拉长后测试与文档负担很重。Mote 新增接口应一次定型，旧接口通过兼容层收敛而非长期并存。

### 5.7 Harness 骨架对照

| 骨架 | Codex | Claude Code | Agy | Mote 当前 | Mote 方向 |
|---|---|---|---|---|---|
| **会话权威** | ThreadStore / rollout + SQLite | JSONL 父链 + 内存状态 | Trajectory SQLite + 汇总库 | SQLite 分支树 + trace + 快照 | 保持，补事件日志统一与恢复元数据 |
| **提交语义** | `turn_input.rs` 单一入口 | `QueryGuard` + 优先级命令队列 | 队列 / steer 统一概念 | 传输层各自判断 | **P0：`SessionService.SubmitInput`** |
| **工具编排** | 统一 ToolOrchestrator + 读写门 | 流式执行 + 元数据并发 | 未验证 | 批次后只读并行 + 统一 gate | **P1：流式 + 输入级并发 / 中断能力** |
| **上下文** | 自动压缩窗口 + remote fallback | 多层压缩 + 缓存工程 | checkpoint + 记忆预算 | 单层摘要 + 任务 / exchange 保留 | **P0：阶梯压缩 + 缓存前缀** |
| **权限** | 正交沙箱 / 审批 + 细粒度决策 | 10 步 + 安全底线 + 分类器 | 分层 + LLM Guardian | 确定性策略 + taint + OS 沙箱 | 保持确定性；补 provenance 与精细 UX |
| **持久化 / 协议** | 统一 app-server + 存储抽象 | SDK 控制协议 + JSONL | 多入口协议 | 强 transport + 有 replay 缺口 | **P1：单一 schema + 会话面收口** |
| **扩展** | 14 Hook + 插件 / MCP | 27 Hook + 技能 / 插件 / MCP | hooks / 插件 / 技能 / swarm | 4 Hook + JS 插件 + MCP | **P1：Hook 生命周期；控制数量** |

## 6. 亮点、缺点、优势与反模式

### 6.1 Codex

**亮点与优势**

- **统一状态机**：TUI / `exec` / Desktop / SDK 都经 app-server，线程、轮次、队列与审批语义不容易分叉；in-process 模式保留同样契约，这是多前端产品最值得学的一点。
- **安全与工具编排集中**：审批、沙箱、拒绝识别、升级重试、execpolicy 与工具暴露面集中管理，便于审计与平台化。
- **持久化工程化**：rollout + SQLite 镜像 + `ThreadStore` 抽象，支持多客户端、分页、搜索、重启恢复与队列持久化。
- **进度可见、终端体验扎实**：双 transcript 模式、可编辑队列、可配置 keymap、审批弹窗直接映射决策、agents overview、snapshot 测试。

**缺点与风险**

- **规模与认知负担**：177 个 crate、270 万行 Rust、65 万行 TUI；`AppEvent`、`event_dispatch`、`select!` 主循环都是数千行，改一个交互往往跨多个大文件。
- **协议与 Feature 膨胀**：近 200 个请求、89 类通知、255 个 feature flag，加多层配置与遗留迁移项；组合路径很难穷举。
- **Provider 强耦合**：对 Responses API 的 WebSocket 预取、sticky routing、服务端压缩、加密参数等有大量依赖，换端点需要大量 fallback。
- **安全复杂度本身成为风险**：Guardian、execpolicy、网络代理、hooks、审批缓存叠加，优先级与绕过条件是长期测试负担。

### 6.2 Claude Code

**亮点与优势**

- **失败恢复与并发正确性**：显式状态机、事务式消息配对、tombstone、合成 tool_result、中断分类与熔断，覆盖了大量真实长任务故障。
- **上下文与缓存工程**：多层压缩、压缩后重注、静态 / 动态提示边界、工具前缀排序、缓存击穿检测，是把“便宜且稳定地跑长会话”做成工程学的范本。
- **交互细节完成度**：提示词编辑器、可编辑队列、双击保护、专属审批对话框、历史反搜、Vim、终端进度 / 标签 / 通知；每项都围绕“让用户随时知道发生了什么并能接管”。
- **生态成熟**：27 种 Hook、4 种执行器、预算化 Skills、插件市场、MCP 多传输 / OAuth / elicitation / ToolSearch。

**缺点与风险**

- **单体与耦合**：巨型文件、UI 回调进入工具契约、全局可变单例、REPL 与 QueryEngine 双路径，使其难以嵌入多会话 / 多租户运行时。
- **可移植性弱**：大量 Anthropic 专属字段、服务端分类器与 GrowthBook；外部构建中很多能力被裁剪或不可用。
- **行为难判定**：94 个编译期 flag、292 处 GrowthBook、473 个环境变量名；同一版本的实际行为取决于账号、平台、设置和灰度组合。
- **文档之外的反编译限制**：缺失模块使一些“看起来存在”的机制无法验证；不应把调用点当成已交付能力。

### 6.3 Agy

**亮点与优势**

- **单二进制的多入口覆盖**：TUI、print、stream-json、ACP、本地 Web Hub、Remote Control、远端 Agent、插件与 MCP，在一个 Go 程序内交付，部署与分发的用户体验极强。
- **规划 / 执行双角色协议**：把 plan 从“只读锁”提升成“规划模型 → 计划产物 → 执行模型”的显式交接，并把执行中交回规划者也设计成协议的一部分，兼顾成本与计划质量。
- **交互密度高**：transcript 阅读态、可编辑队列、外部编辑器、后台化、`/tasks`、diff / artifact 审查、statusLine JSON、可配置键位与主题。
- **运维与记忆有硬预算**：会话 SQLite + 汇总 FTS + clean / compact / undo；记忆文件有明确行数、字节限制和防擦除检查。

**缺点与风险**

- **封闭与强绑定**：闭源、287 MB 单体、Google 账号 / 云接口 / 企业策略耦合；大量行为只能从二进制推断。
- **功能膨胀与命名不一致**：100+ slash 命令、多种模式命名、多层实验 prompt、嵌套 help 不稳定；用户与维护者都要承担复杂度税。
- **概率型安全层的代价**：PolicyGuardian / Proctor 带来额外风险与不确定性，changelog 中的绕过修复说明安全边界不能依赖模型判断来兜底。
- **状态分散**：`~/.gemini/antigravity-cli`、`~/.gemini/config`、`~/Library/Application Support/antigravity`、keychain、多个 SQLite / JSON / proto 文件；排查与备份成本高。

### 6.4 Mote 的相对优势与短板

**相对优势**

- **内核轻且边界清晰**：单 Go 代码库、架构导入测试、Provider 与工具解耦，适合嵌入与多租户部署；这是 Codex / Claude / Agy 都没有的轻量性。
- **确定性安全模型**：OS 沙箱 + 策略 + 污点审批 + 审计，不依赖云端分类器；在不可信内容和团队环境中更可解释。
- **传输面完整**：TUI、headless、ACP、JSON-RPC、HTTP/SSE/WS、Web Terminal、SDK 与独立网关在同一个仓库内维护，且已经有 capabilities 与部分事件重放。
- **高价值差异化**：worktree 子代理审查合并、MCP OAuth 2.1、`tool_search` / `codemode`、SQLite 分支 / 回滚、办公文档与 Web 产物交付、多租户网关。
- **已吸收 Agy 的界面优点**：思考活动摘要、步骤清单、输入 dock、主题、OSC 7501、resume 预览等已经落地，不需要从零追赶视觉细节。

**相对短板**

- 循环韧性与上下文工程仍处早期：恢复分支少、压缩只有一层、token 估算粗糙、缓存前缀未分层。
- 交互的“可控性”不完整：队列只能看到数量、历史不持久、没有外部编辑器 / 独立阅读态 / 设置入口。
- 扩展生命周期薄：4 个同步 Hook，缺少压缩 / 会话 / 子代理 / 审批等关键事件。
- 多入口语义与协议有分叉：提交 / 队列 / 中断逻辑分散，TUI / headless / ACP 缺会话内重放，ACP 尚未覆盖部分常用能力。
- 多代理批量委派、子代理指挥中心与记忆仍是待办；这些应在核心契约稳定后再做。

### 6.5 明确不要学

1. **模式动物园**：不要为了对齐竞品重新增加 `acceptEdits` / `dontAsk` / `auto classifier` 等模式；Mote 已经做出的简化是正确的。
2. **把 UI / 渲染写进工具契约**：保持 `Tool` 纯 Go 接口与独立事件映射，否则 headless / SDK 会被迫依赖 UI。
3. **巨型单文件与全局可变状态**：`REPL.tsx`、`main.tsx` 与进程级队列/状态说明“先堆功能、后补性能”不可持续；Mote 应继续拆分并用测试守住边界。
4. **Provider 专属机制散落内核**：`cache_edits`、`tool_reference`、服务端压缩、云端分类器只能作为可选 capability，不要进入通用协议。
5. **Feature flag 与协议方法无节制扩张**：255 个 flag、199 个 RPC、100+ slash 命令说明“先加再说”的代价。Mote 应保持少而可审计的开关与事件。
6. **概率型安全审查替代确定性规则**：最多作为额外建议层，绝不能成为放行依据；保护路径与危险操作必须由确定性策略兜底。
7. **自动、不可见、无预算的记忆写入**：记忆应显式、可审阅、有严格预算；不要先做后台 Dream / 自动抽取流水线。
8. **把“提交即排队”当成中断语义的替代品**：必须清晰区分 `start`、`steer`、`queue`、`interrupt`、`cancel`，并为每种写不变量测试。

## 7. Mote 现状审计

### 7.1 已经做对、应当继续保护的部分

- **分层边界**：[架构文档](../architecture.md)定义了 Provider / 协议 / 引擎 / 运行时 / 传输 / 组合根的依赖方向，并由 [dependencies_test.go](../../internal/architecture/dependencies_test.go) 守护；这比 Claude 的全局单例和 Codex 的超大工作区更适合小团队长期维护。
- **会话与回滚**：SQLite 会话树支持 fork、rewind、trace、文件快照与 FTS 搜索（[sqlite.go](../../internal/store/sqlite.go)、[context.go](../../internal/core/engine/context.go)）；`paired()` 在构造历史时补齐残缺工具对，压缩保留原始任务与最近完整 exchange。
- **确定性安全**：策略引擎、OS 沙箱、污点审批、敏感路径、脱敏与审计在 [policy.go](../../internal/security/policy.go)、[sandbox](../../internal/sandbox/sandbox.go) 与引擎 gate 中统一执行；`plan` 是硬只读边界，`yolo` 仍保留保护路径与敏感操作约束。
- **扩展与集成**：MCP OAuth 2.1、延迟工具与 `tool_search`、MoeJS 插件、`codemode`、skills 资源读取已在 [docs/plugins.md](../plugins.md) 与 [docs/codemode.md](../codemode.md) 中定义；Mote 的 MCP OAuth 与网关能力不落后于三家。
- **多前端与嵌入**：HTTP / SSE / WS、JSON-RPC、ACP、headless 与三种 SDK 共享 [protocol.go](../../internal/protocol/protocol.go)；desktop host API 已带来 capabilities、状态快照、队列与审批代理，且已有 HTTP / RPC 事件重放。
- **子代理隔离**：可写后台任务自动进入 detached worktree，先审查 diff 与摘要，再显式 merge / discard（[worktree.go](../../internal/core/runtime/worktree.go)、[agents.md](../agents.md)）；这是比“自动合并”更可信的协作模型。
- **TUI 已具备的审美与可读性**：命令分组帮助（[help.go](../../internal/transport/tui/help.go)）、实时步骤清单、思考活动摘要、主题、OSC 7501、resume 首条 prompt 预览均已落地，视觉与可读性不必再从零补课。

### 7.2 差距清单

| 编号 | 现状 | 证据 | 影响 | 对应工作包 |
|---|---|---|---|---|
| **G1 提交 / 队列语义分裂且 TUI 不可管理** | TUI 忙时 Enter 直接 `Engine.Steer`，Tab 入队；HTTP prompt 默认忙时 409，`queue_mode` 可选 enqueue / steer；旧 WS 默认忙时插话；RPC 有独立的 steer / followup / queue 方法。队列后端已有 list / remove / clear，但无编辑 / 重排；TUI `/queue` 只显示数量 | [tui.go](../../internal/transport/tui/tui.go) L1210–L1236、L1872–L1878；[runtime/queue.go](../../internal/core/runtime/queue.go)；[web-api.md](../web-api.md) | 同一操作在不同入口表现不同；用户无法查看 / 修改排队内容；并发提交和中断边界容易漏测 | **M1** |
| **G2 输入历史与阅读体验不完整** | 历史仅存进程内 `history []string`；无历史搜索、外部编辑器、独立 transcript 阅读态；`/settings` 仍是路线图 P1；`Ctrl+O` 被用于展开最近输出 | [tui.go](../../internal/transport/tui/tui.go) L125、L1290；[tui-commands.md](../tui-commands.md)；[runtime-roadmap.md](../runtime-roadmap.md) | 重启后丢历史；长 prompt 只能在终端内编辑；长会话回看与复制效率低 | **M2** |
| **G3 上下文与恢复偏薄** | 自动 / 紧急压缩共用单次摘要；摘要输出固定 1024 tokens；token 估算 `bytes/4`；仅无效工具参数与 413 两类恢复；无 max output 续写；无压缩失败熔断 | [run.go](../../internal/core/engine/run.go) L284、L350–L367；[context.go](../../internal/core/engine/context.go) L139–L145、L174–L198 | 长任务摘要质量不稳；中文 / 图片上下文估算失真；反复失败时缺少可预期停止 | **M3** |
| **G4 Prompt 前缀稳定性不足** | 动态模式 / 沙箱 / 输出 Schema 追加到 System 末尾；工具池把激活的 deferred 工具合并后统一排序；Anthropic 仅顶层 cache_control | [run.go](../../internal/core/engine/run.go) L555；[runtime.go](../../internal/core/runtime/runtime.go) L598；[registry.go](../../internal/tools/registry.go) L249–L281；[anthropic.go](../../internal/llm/anthropic.go) L189 | 模式切换、技能摘要或 `tool_search` 可能击穿 Provider 前缀缓存，成本与首 token 延迟上升 | **M3** |
| **G5 工具执行非流式** | `Provider.Stream` 结束后才返回完整 `Response`；`executeToolBatch` 在完整响应之后执行；并发只覆盖连续只读工具 | [provider.go](../../internal/llm/provider.go)；[run.go](../../internal/core/engine/run.go) 模型调用后工具批次；[gate.go](../../internal/core/engine/gate.go) L273–L329 | 多工具回合的首个工具启动延迟等于整段模型生成时间；取消粒度只能到整批 / 整轮 | **M4** |
| **G6 扩展生命周期事件过少** | 仅 `user_prompt`、`before_tool`、`after_tool`、`stop` 四个同步 Hook；没有会话、压缩、子代理、审批事件与启动配置快照 | [plugins.md](../plugins.md) 事件表；[manager.go](../../internal/plugins/manager.go) L376；[run.go](../../internal/core/engine/run.go) L195、L476；[gate.go](../../internal/core/engine/gate.go) L65、L262 | 插件无法在压缩 / 会话 / 子代理生命周期插入策略或观测；组织级治理能力弱 | **M5** |
| **G7 传输面会话契约不统一** | TUI / headless / ACP 直接消费引擎事件，无 HTTP / RPC 同等的会话内重放；`tool_call_progress` / `subagent_update` / `audit` 保留未全面实时；ACP 未见 fork、命令广播、上下文用量等 | [architecture.md](../architecture.md) L17；[protocol.go](../../internal/protocol/protocol.go) L16–L36；[acp.go](../../internal/transport/acp/acp.go) L158–L243 | 不同前端看到的状态和恢复能力不同；SDK 契约容易漂移；编辑器体验不完整 | **M6** |
| **G8 TUI 控制器与运行时直连** | `tui.go` 2,479 行；提交、批准、异步命令、任务轮询与渲染共处一个 model；直接调用 `Runtime` / `Engine`；快捷键硬编码 | [tui.go](../../internal/transport/tui/tui.go) L50–L160、L1419–L1475；[help.go](../../internal/transport/tui/help.go) | 每加一个交互都要改巨型方法；难做远程 TUI、模拟测试与键位配置 | **M7** |
| **G9 多代理指挥与批量委派未完成** | 已有单任务 worktree 审查合并与 `/agents` 命令，但批量委派仍在路线图；独立 worktree 与待答问题不跨重启恢复；队列、任务、子代理、问题分散在不同入口 | [agents.md](../agents.md)；[runtime-roadmap.md](../runtime-roadmap.md) 批量委派 | 并行任务规模上不去；用户需要记住多个 slash 命令；重启后需手工找 worktree | **M8** |
| **G10 角色化模型、记忆与旁路能力缺失** | `/plan` 与执行共用同一模型；无显式记忆；无 `/btw` 旁路提问；审批仅“本会话相同参数” | [runtime.go](../../internal/core/runtime/runtime.go) L598；[runtime-roadmap.md](../runtime-roadmap.md) 未排期项 | 规划质量 / 成本无法分工；跨会话偏好只能靠手工指令文件；临时问题会污染主上下文 | **M9 / M10** |

### 7.3 明确不是差距的部分

- **审批模式数量**：Mote 的 `auto` / `yolo` + `plan` 是刻意收敛。竞品模式更多不代表体验更好；不建议重新增加常规审批模式。
- **Windows 原生 OS 沙箱**：明确非目标；继续依靠策略、审批、Job Object 进程清理，并如实上报 `backend=none`。
- **LSP、语音、桌面宠物、插件市场、swarm 分屏**：在当前阶段不是 Mote 的核心差异化；不要因竞品功能多而立项。
- **超大规模协议**：Mote 的传输面已经足够宽，缺的是同一语义在各面上的可靠性，而不是再多 100 个方法。

## 8. Mote 演进路线

### 8.1 五条原则

1. **契约先于界面**：先统一提交、队列、审批与会话读取语义，再做任何新的 TUI 面板；否则只是把分叉复制到更多前端。
2. **确定性安全不下放**：审批与沙箱仍由策略引擎和 OS 沙箱兜底；模型分类器、Guardian、Hook 都不能成为放行依据。
3. **以“可控、可审阅、可恢复”为体验目标**：用户应随时能暂停、改写、撤回、回看、回退；功能数量不是目标。
4. **复杂度预算**：新增 feature flag / 协议方法 / 审批模式 / 工具名都要说明删除路径；保持单二进制与小内核。
5. **每个工作包都有不变量与回归**：沿用 Mote 的工程习惯，用表驱动契约测试、确定性模拟 Provider 和终端帧测试验证，而不是只写文档。

### 8.2 工作包总览

| 编号 | 优先级 | 工作包 | 规模 | 主要参考 | 直接收益 |
|---|---|---|---|---|---|
| **M1** | **P0** | 统一提交 / 队列契约与 TUI 队列管理 | M | Codex `turn_input`、Claude 优先级队列与可编辑队列、Agy 队列 / steer | 各入口行为一致；用户可查看、编辑、撤回、清空排队消息；可测的中断不变量 |
| **M2** | **P0** | TUI 最小交互集：持久历史、外部编辑器、`/settings`、transcript 入口 | S–M | 三家共同实践 + Mote S04 | 重启不丢历史；长 prompt 易编辑；设置可发现、可取消 |
| **M3** | **P0** | 上下文阶梯、Token 估算、恢复状态与 Prompt 缓存前缀 | M | Claude 多层压缩 / 缓存工程、Codex 压缩窗口、Mote 现有任务保留 | 长任务更稳；减少无效压缩与缓存击穿；中文 / 图片估算更准 |
| **M4** | **P1** | 流式工具执行与工具级中断 / 并发能力 | L | Claude `StreamingToolExecutor`、Codex 流式 item 执行 | 多工具回合更早开始执行；插话 / 取消更细粒度（实验性、可降级） |
| **M5** | **P1** | Hook 生命周期契约 | M | Codex 14 事件、Claude 27 事件 / 执行器、Agy hooks.json | 插件可覆盖会话 / 压缩 / 子代理 / 审批生命周期，形成扩展护城河 |
| **M6** | **P1** | 协议、会话面一致性与 ACP 补齐 | M | Codex app-server、Claude 控制 schema、Agy ACP | 各前端看到同一状态；恢复与 SDK 契约稳定 |
| **M7** | **P1** | TUI 控制器分层与键位表 | M | Codex `ViewStack` / keymap、Claude keybinding context | 降低 TUI 演进成本，使 M2 / M8 更易实现，支持模拟与未来的远端 TUI |
| **M8** | **P1** | 子代理指挥中心与批量委派 | M–L | Codex agents overview / AgentRegistry、Claude Task 框架 | 把路线图“批量委派”落成可审查流程；重启可找回工作树 |
| **M9** | **P2** | Planner / Executor 双角色模型 | M | Agy `enter/exit_plan_mode` 交接协议 | 规划质量与执行成本解耦，不增加新的审批模式 |
| **M10** | **P2** | 显式记忆（按需） | S–M | Claude memdir、Agy 文件式记忆预算、Codex memories 流程 | 跨会话保留用户偏好与项目约定；必须可审阅、可删除、可关闭 |

> 规模为相对估算：S ≈ 数天到一周，M ≈ 一到数周，L ≈ 数周且需要灰度和回归基线；具体排期取决于现有团队节奏。

### 8.3 P0 工作包

#### M1. 统一提交 / 队列契约与可编辑队列

**问题**

- 忙时提交语义在 TUI、HTTP、旧 WS 与 RPC 中由各传输层自行决定，且已经有不同默认值；新增客户端时必须重新理解一遍规则。
- 队列后端具备 `ListQueue` / `RemoveQueued` / `ClearQueue`，但 TUI 没有列出、编辑、撤回入口，也没有重排 / 更新队列项的能力。
- 中断发生在流式输出中途或工具批次中途时，缺少“已输出文本保留、未完成工具补结果、steer 注入边界”的统一测试。

**参考**

- Codex：`session/turn_input.rs` 是决定“开新轮 / steer / 拒绝”的唯一位置；`QueueStore` 维护 revision、变更通知与重排；TUI 用 `Shift+Left` / `Alt+Up` 编辑排队消息。
- Claude Code：命令队列以 `now > next > later` 区分优先级，`next/later` 在工具批次结束后注入；Esc 可把可编辑队列弹回输入框。
- Agy：队列消息可编辑、可 `Send Now`，取消后的队列处理有专门修复记录。

**建议设计**

1. 在 Runtime 增加唯一的提交入口：
   ```go
   type SubmitMode string // "start_or_reject" | "start_or_steer" | "start_or_queue" | "start_or_steer_or_reject"（由客户端策略选择）
   type SubmitInput struct {
       SessionID    string
       Text         string
       Images       []protocol.ImageAttachment
       Mode         SubmitMode
       ExpectedTurn string // 可选：防止 stale steer / cancel
       IdempotencyKey string
   }
   type SubmitDecision struct {
       Outcome string // "started" | "steered" | "queued" | "rejected"
       TurnID  string
       QueueID string
       Reason  string
   }
   ```
   传输层只选择策略与构造输入，**忙碌判定、入队 / 插话、事件发布、幂等与错误原因全部在这一处完成**。保留现有 HTTP `queue_mode` 与 RPC 方法作为薄包装，不破坏客户端。
2. 扩展队列存储：支持编辑文本 / 图片、至少支持移除与清空，重排可按需要增加 revision；所有变更发布 `queue_update` 并可在重连后读取。steer / cancel / 编辑请求携带 `expected_turn_id` 或队列 revision，过期操作返回明确冲突。
3. 明确并测试三条不变量：
   - `steer` 只能注入在工具结果落库之后、下一轮模型请求之前，不能插在 `tool_call` 与 `tool_result` 之间；
   - 取消必须保留已流式输出的 assistant 文本，并为尚未完成的每个 `tool_use` 补一个合成 `tool_result`；
   - 明确并统一 follow-up 消费策略：当前 TUI 只在上一轮成功结束时自动消费队列，失败 / 取消后保留队列；让其他入口与测试遵循同一明确规则，并在 UI 中提示。
4. TUI：`/queue` 无参数打开 picker（显示 kind、文本预览、入队时间、ID），支持查看 / 编辑 / 撤回 / 清空；`/queue <text>` 保持当前语义。不要在未评估前占用 `Esc` 等高频键；先通过命令 + picker 提供完整能力，再考虑快捷编辑键。

**验收**

- 同一组「空闲 / 运行中 / 有审批 / 取消中」状态矩阵在 TUI、RPC、HTTP、WS 上得到一致且显式记录的结果；不同默认策略在测试中列明。
- 编辑 / 撤回 / 清空 / 队列重排（若做）在重启后保持正确，且 `queue_update` 事件在所有订阅端一致。
- 中断、steer 与快速连续提交下，不存在缺失或重复的 `tool_result`；并发提交只启动一个 turn。

#### M2. TUI 最小交互集

**问题**：Mote 的视觉层已经不错，但用户完成“长 prompt 编辑、查历史、回看会话、改设置”仍依赖临时技巧；这是竞品共识度最高的差距。

**建议设计**

1. **持久输入历史**：在数据目录按 workspace 保存有限历史（按条数与总字节设上限，权限 0600），只记录成功提交的 prompt；提供 `/settings` 清空或关闭。历史可能含敏感内容，沿用“敏感数据按本地文件管理”的文档说明，不写入审计与日志。
2. **`Ctrl+R` 历史搜索**：增量反向匹配，保留当前草稿；Esc 恢复原输入。历史读取走流式 / 分块，避免大历史卡顿。`Ctrl+P` / `Ctrl+N` 保持现有上下键行为。
3. **`Ctrl+G` 外部编辑器**：把当前草稿写入临时文件，调用 `$VISUAL` / `$EDITOR`（无则明确提示），返回后替换草稿；编辑器非零退出不丢草稿。这是 Codex、Claude、Agy 全部提供的低风险高价值功能。
4. **独立 transcript 阅读态**：Mote 的 `Ctrl+O` 已用于展开 / 收起最近输出，不应直接抢占。新增 `/transcript`（或未来可配置键）打开冻结视图，复用已有 `/search`、entries 渲染与复制能力，支持跳转到用户消息和复制代码块；不要重写搜索。先做只读阅读态，重发 / rewind 操作与 `/rewind` 保持单一入口。
5. **`/settings`（S04）**：按已有计划集中展示模型、推理强度、审批模式与当前值、折叠偏好、主题、历史开关 / 清除；显示作用范围与生效时间，取消不写入。所有修改复用现有运行时方法，不引入第二套配置。
6. **审批细节增强**：在现有模态上增加全屏查看（长 diff / 长命令）与“为什么需要审批”的结构化原因；保持 `y / a / n / f` 键位不变。

**验收**

- 历史在重启后仍在，`Ctrl+R` 在 10k 条历史下不阻塞输入；外部编辑器取消不丢草稿。
- `/transcript` 打开后不被流式事件顶走位置，能与 `/search` 跳转联动；窄终端（40×20、24×12）无溢出。
- `/settings` 的取消不改变任何状态；模型 / 模式 / 思考级别的切换与现有命令一致。

#### M3. 上下文阶梯、恢复状态与 Prompt 缓存前缀

**问题**：见 7.2 G3 / G4。重点不是重写循环，而是把已有能力加固成可预测的不变量。

**建议设计（按可独立交付的小步）**

1. **恢复状态显式化**：为 `RunTurn` 增加 `transition_reason`（与 trace / 事件一起记录），覆盖 `next_turn`、`invalid_tool_args_retry`、`overflow_compact_retry`、`max_output_continuation`、`compact_limit_reached` 等。为 `max_output_tokens` 增加有界恢复：先尝试一次输出上限提升（若 Provider 支持且配置允许），否则最多注入 2–3 次续写提示，每次计入 trace 与预算。
2. **上下文阶梯**：
   - **工具结果**：在 30 KiB 落盘基础上支持每工具上限与每轮聚合预算；超出部分只保留预览与 spill 指针。
   - **旧输出清理**：在触发全量摘要前，将 N 轮之前的只读 / 搜索 / shell 输出替换为 `[old tool output at ...]` 指针，保留最近一组完整结果、当前任务与 steer 消息；被替换记录随分支持久化，resume / fork 后一致。
   - **摘要 checkpoint**：压缩提示改为结构化模板；输出预算从 1024 提升为可配置的 2k–4k tokens 起步；压缩后重注当前 plan / 步骤清单、模式与沙箱、最近修改 / 读取文件、运行中的后台任务与子代理摘要；保留原始任务与 `activeExchange` 的现有逻辑。
   - **熔断与观测**：记录压缩前 / 后估算与实际 usage、连续失败次数；连续失败达到阈值（例如 3 次）停止自动重试并返回明确错误，避免无限消耗。
3. **Token 估算**：从纯字节 `/4` 改为按 rune / 内容类型估算（CJK 权重更高、图片不按 base64 原始字节计），并用每轮 Provider 返回的 `input_tokens` 与上一次估算做校准；估算只用于阈值与展示，不替代真实 usage 计费。
4. **Prompt 前缀稳定**：
   - 将 System 内容拆为 `staticSystem`（身份、工作方式、工具规范）与 `dynamicContext`（模式 / 沙箱、项目指令、技能摘要、Plan、Schema 指令等）；`staticSystem` 在普通轮次保持不变；动态部分后置。
   - 工具 schema 按“内置工具稳定排序前缀 + deferred / 插件 / MCP 工具稳定排序后缀”组装；激活新工具只追加，不重排既有前缀。
   - 在 trace 记录 prefix digest、`cache_read` / `cache_creation` 与变化原因；不引入 `cache_edits`、remote compaction 等服务端专属机制。

**验收**

- 固定回归集覆盖：连续 30+ 工具调用跨越多次压缩、413 紧急压缩、摘要失败熔断、max output 续写、CJK 长对话、图片消息、带 plan / 后台代理的压缩恢复；每轮工具调用与结果配对完整。
- 压缩后的下一轮输入包含当前任务、plan 步骤、模式与最近文件摘要；原始任务不丢失。
- 普通轮次中 `staticSystem` digest 与内置工具前缀 digest 不变；激活 deferred 工具时仅后缀变化；trace 可解释缓存 token 来源。

### 8.4 P1 工作包

#### M4. 流式工具执行与工具级中断 / 并发

**目标**：在不牺牲审批与顺序不变量的前提下，让多工具回合更早开始工作，并支持更细粒度的插话 / 取消。

**分阶段**

1. **阶段一（可实验开关）**：Provider 增加可选事件化接口，模型流解析出完整 `tool_call` 后即通知引擎；引擎只对**只读且 `ParallelSafe`** 的工具提前进入现有 `ExecuteToolGate`，审批仍按原规则执行；结果与事件仍按原始调用顺序落库与发送。不支持流式事件的 Provider / 模型自动回退到当前整批路径。
2. **阶段二**：工具可按输入声明 `ConcurrencySafe(args)`；对只读 Git / 搜索等允许动态判断；耗时可取消工具声明 `InterruptBehavior`，使“插话 / 取消”可在安全点终止当前操作，写工具默认等待完成。
3. **失败隔离**：仅在存在显式依赖的批次或特定子进程错误时取消兄弟工具；普通只读工具失败不自动杀掉同批。
4. **模型降级 / 重试**：如果未来支持 Provider fallback，重试前必须丢弃半截消息与已调度工具的结果，并补合成 `tool_result`；不要引入新消息 ID 混入旧请求。

**验收**

- 在固定多工具任务上记录“模型首 token → 首个工具启动”延迟，实验路径显著低于基线；关闭开关行为不变。
- 乱序完成时 transcript、事件与持久化顺序仍与调用顺序一致；中断后配对完整；审批不会被提前执行绕过。
- 写工具在流式路径中仍等待完整响应与审批，不出现半途写入回滚难题。

#### M5. Hook 生命周期契约

**目标**：把插件 Hook 从“4 个同步拦截点”升级为稳定的扩展协议，同时不引入失控的安全面。

**建议事件（首版 10 个左右，不必一次对齐 27 个）**

- `session_start` / `session_end`
- `turn_start` / `turn_end`
- `pre_compact` / `post_compact`
- `subagent_start` / `subagent_stop`
- `permission_request` / `permission_denied`
- 可选：`task_created` / `task_completed`

**契约要点**

- 每个事件定义版本化 payload schema、执行顺序、超时与错误策略：
  - 策略型（`before_tool`、`permission_request`、`user_prompt`）：失败或超时按 fail-closed 拦截；
  - 观察型（`after_tool`、`turn_end`、`post_compact`）：失败不回滚主流程，但记录审计与可见 notice；
  - `stop` / 续跑型 Hook 必须限制连续触发次数，避免死循环。
- 会话开始时对 Hook 配置做快照，运行中 `/reload` 显式更新；不在每轮隐式重读导致行为漂移。
- 异步观察型 Hook 的结果作为低优先级事件注入队列（类似后台任务通知），不得阻塞当前轮；不要把外部 command / HTTP 执行器一开始就铺开，若做 HTTP 必须有域名白名单与 SSRF 防护。
- Hook 只能拒绝 / 要求审批 / 注入上下文，不能扩权或跳过 `ExecuteToolGate`；每个 Hook 调用写审计。

**验收**

- 每个事件有确定性单测：正常 / 超时 / 抛错 / 阻断 / 并发；Hook 无法绕过策略与保护路径。
- 配置快照与 `/reload` 语义有文档与回归；Stop 型 Hook 连续阻断有上限。

#### M6. 协议、会话面一致性与 ACP 补齐

**目标**：让“同一个会话在不同入口上行为相同、状态可重建、类型不漂移”。Mote 已有 capabilities / desktop host API，这一步是深化而不是重起炉灶。

**建议**

1. 在 M1 的 `SubmitInput` 之上抽出共享 `SessionService` / 会话投影器：TUI、headless、ACP、RPC、HTTP 都通过它读取会话状态、队列、待决审批 / 问题、活动子代理与最新 trace；各面只保留自己的协议适配与默认策略。
2. 共享事件投影器：统一从持久事件 + 内存 broker 产生 `seq`、快照与重放；让 TUI / headless 至少能通过同一接口恢复最近事件（可先仅进程内，再评估持久游标）。逐步启用 `subagent_update`、`tool_call_progress` 与 `audit` 实时事件，删掉“保留但从不发送”的状态。
3. 单一 schema 来源：从 Go 协议类型生成 JSON Schema / TypeScript 类型 / 协议 fixtures；CI 校验 Python、TS SDK 与 HTTP / RPC 文档。capabilities 中的 `protocol_version` 变化要有兼容规则。
4. ACP：按编辑器实际需求补 `session/fork`、`available_commands_update`、上下文用量、权限请求的 diff 预览与子代理审批转发；避免为了“全”而复制 Agy 全部方法。

**验收**

- 跨客户端契约测试：同一组提交、排队、取消、审批、提问、恢复操作在 TUI / RPC / HTTP / ACP 上输出一致的决策与状态。
- schema fixture 校验通过；新增事件或字段时至少一个生成物或 fixture 会失败提醒更新客户端。
- 重连 / 重放测试覆盖游标失效、部分事件丢失与待决交互恢复。

#### M7. TUI 控制器分层与键位表

**问题**：`tui.go` 2,479 行，`startTurnWithOptions` 直接依赖 `Runtime` / `Engine`；键位散落在 `handleKey` 与 `help.go`。M2 / M8 继续加功能会放大维护成本。

**建议**

- 抽出与 Bubble Tea 无关的会话视图状态与 reducer：entries、running phase、queue、tasks、agents、pending modal、draft；输入事件 → 命令（通过 `SessionService` 接口）→ 事件 → 新状态；渲染函数只读状态。
- 引入键位注册表：上下文（global / chat / modal / picker / transcript）、默认绑定、冲突检测与保留键；如果允许用户覆盖，同意 / 拒绝类动作只接受 ASCII 键，并拒绝与系统保留键冲突。
- 模态栈按优先级处理：审批 / 提问 > 选择器 > composer；后台事件始终可进入队列，不被 UI 阻塞（Mote 已有部分机制，可固化为状态机）。
- 保留现有分组 `/help`，按键位表生成快捷键文档，避免帮助与实现漂移。

**验收**

- 相同宽度的帧输出与现有测试一致；新增 / 调整模态不需要在巨型 `handleKey` 中堆叠分支。
- controller 可在无终端、无真实 Runtime 的条件下单测；键位冲突与保留键有测试。

#### M8. 子代理指挥中心与批量委派

**目标**：把路线图中的批量委派做成“可审查、可回收”的工作流，而不是简单并发 `spawn_agent`。

**建议**

- 提供统一的工作台入口（可先由 `/agents` + `/tasks` + `/queue` 共用 picker 实现）：同时展示子代理、后台 shell、排队消息、待答问题；状态栏计数可一键打开；保留现有 slash 命令。
- 批量委派接口：一次指定多个独立子任务；共享根预算与并发上限；部分失败不取消其他已完成项；每项独立 diff / 摘要 / 合并确认，冲突时整批拒绝或逐项处理，**绝不自动合并**。
- 持久化 worktree / agent 元数据（agent id、父会话、worktree 路径、分支 / HEAD、状态、未合并提示），重启后能列出遗留工作树与路径；待答问题仍保持进程内语义并在 UI 中明确标注。
- 可选小功能：为非交互后台 shell 增加停滞检测（长时间无输出且末尾匹配 `(y/n)`、`Press Enter`、`Password:` 等交互提示时发低优先级提醒），PTY 交互终端豁免。

**验收**

- 并发上限、同文件冲突、部分失败、取消、重启后可找回工作树均有回归；逐项确认与摘要失效重审沿用现有合并路径。
- 父会话忙时仍能查看与回答子代理问题；不再需要用户记忆多个命令才能看到全部待处理事项。

### 8.5 P2 观察池

- **M9 Planner / Executor 双角色模型**：在现有 `/plan` 上做增量，而不是新增权限模式。配置可选 `planner` / `executor` 模型与 reasoning effort；规划阶段只读，产出结构化的计划产物（目标、步骤、涉及文件 / 符号、验证方式、风险）；`/plan approve` 切到执行模型并注入计划；执行模型在步骤连续失败或需要设计决策时携带状态报告交回规划模型；限制交回次数并计入预算。界面显示当前角色与模型，保持现有 plan 步骤清单。
- **M10 显式记忆**：在真实需求出现前不做自动记忆。若启动，先做“用户显式写入 + 项目 / 用户两级 + 严格行数与字节预算 + 可审阅 diff + 可删除 / 关闭”，参考 Claude 4 类记忆或 Agy 的 `MEMORY.md` / `topics` 预算与 anti-wipeout；不要一开始做后台自动抽取 / Dream 流水线，也不要跨租户共享。
- **审批规则记忆与策略 provenance**：provenance 建议随 M1 / M5 先落地；持久化前缀 / 主机规则只有在完成“复合命令拆解、环境变量与包装器剥离、保护路径不可绕过”的设计与测试后才开启。
- **`/btw` 旁路提问**：三家均已提供；可实现为与主分支隔离的临时只读问题，复用当前上下文前缀缓存、不写入主历史、不改变工作区。若无法保证前缀稳定与权限边界，先不做。
- **会话运维**：参考 Agy 的 `conversations clean/compact` 与 Claude 的文件快照滑窗，提供带 dry-run / 备份 / undo 的本地会话清理与压缩；配合 M8 扫描遗留 worktree。不要在没有备份策略时自动删除历史。

### 8.6 建议的实施顺序与度量

| 阶段 | 交付 | 观察指标 / 验收信号 |
|---|---|---|
| **迭代 1（P0）** | M1、M2；启动 M3 的估算与压缩熔断 | 跨面提交矩阵测试全部通过；队列可编辑 / 撤回并在重启后保留；历史持久化与外部编辑器可用；压缩失败不会死循环；CJK / 图片估算误差缩小 |
| **迭代 2（P0–P1）** | M3 完成（压缩阶梯 + 缓存前缀）；M5、M7；M4 做技术验证 | 长任务回归集通过；压缩后保留任务 / plan / 文件摘要；普通轮次静态前缀 digest 稳定；Hook 事件与超时测试齐全；TUI controller 单测 |
| **迭代 3（P1）** | M6、M8；M4 视数据决定是否灰度 | 前端状态来自同一投影；SDK fixture 同步；批量委派可审查、可恢复；首工具启动延迟有基线对比 |
| **按需（P2）** | M9、M10、审批规则记忆、`/btw`、会话运维 | 先有明确使用需求与安全设计，再逐项立项 |

**度量建议**（不要只收集数量）：

- **一致性**：跨前端提交 / 队列 / 中断契约测试通过率；重连后状态恢复成功率。
- **韧性**：固定故障集（413、摘要失败、无效工具 JSON、模型截断、长时间工具链、CJK 长对话）通过率；压缩后任务保留率。
- **成本**：每任务 input / cached input token；普通轮次前缀 digest 稳定性；`tool_search` 激活后的缓存命中变化。
- **时延**：多工具回合的首工具启动时间；取消到后台清理完成时间。
- **交互**：用户可执行队列编辑 / 撤回、历史搜索、外部编辑、独立会话阅读的路径无需离开 TUI；设置取消零副作用。

## 9. 调研边界与后续复核

- **版本差异**：Codex 源码为 2026-12-17 的 `main`，本机 CLI 是 0.174.0；Claude 源码为 v2.1.87 复原树，当前安装版为 2.1.347。实现前尤其是具体键位、命令名称与可用性，应以对应版本重新核对。
- **Claude 反编译限制**：打包裁剪使 187 个模块缺失，`auto` 模式等为内部 flag；本文只把可见主干作为依据，不把缺失模块当作已有能力。`CLAUDE_CODE_ANALYSIS.md` 中面向其他项目的结论未直接采信。
- **Agy 二进制限制**：未运行真实交互会话；TUI 布局、权限优先级、Remote Hub 协议细节与默认模型路由均有推断成分，文中已用“高 / 中 / 低”或 `*` / `?` 标注。实现相关功能前应运行一次受控本地会话做行为确认。
- **证据路径索引**
  - Codex：`codex-rs/tui/src/lib.rs`、`tui/src/bottom_pane/chat_composer.rs`、`tui/src/keymap.rs`、`tui/src/slash_command.rs`；`core/src/session/turn.rs`、`core/src/session/turn_input.rs`、`core/src/compact.rs`；`tools/src/tool_executor.rs`、`core/src/tools/orchestrator.rs`、`core/src/unified_exec/`；`tools/parallel.rs`、`core/src/agents_md.rs`；`hooks/src/lib.rs`；`app-server-protocol/src/protocol/common.rs`。
  - Claude Code：`screens/REPL.tsx`、`components/PromptInput/`、`keybindings/defaultBindings.ts`、`components/permissions/`；`query.ts`、`QueryEngine.ts`；`services/tools/StreamingToolExecutor.ts`、`utils/toolOrchestration.ts`、`Tool.ts`、`tools.ts`；`services/compact/`、`memdir/`；`utils/permissions/permissions.ts`、`utils/bash/`；`utils/hooks*`、`utils/sessionStorage.ts`、`utils/fileHistory.ts`。
  - Agy：`agy --help` 与各子命令 `--help`、`agy changelog`、`go version -m`、`strings` 定向检索、只读 `~/.gemini/antigravity-cli/conversation_summaries.db` schema。
  - Mote：[架构](../architecture.md)、[TUI 命令](../tui-commands.md)、[子代理](../agents.md)、[配置与沙箱](../configuration.md)、[路线图](../runtime-roadmap.md) 以及对应 `internal/` 与 `platform/` 源码。

---

**一句话总结**：Codex 值得学的是“把所有入口接到同一套会话契约上”，Claude Code 值得学的是“把失败恢复、上下文和交互控制做成不变量”，Agy 值得学的是“单二进制多入口与角色化规划协议”；Mote 最该做的是用 Go 的轻量内核把 **提交与队列契约、可控 TUI、上下文韧性与扩展生命周期** 补成可靠产品，而不是复制任何一家的复杂度。
