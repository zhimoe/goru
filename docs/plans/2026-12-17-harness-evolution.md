# Mote Harness 演进与 TUI 可控性开发计划

> 本文把 [Codex / Claude Code / Agy 深度调研](../research/2026-12-17-agent-harness-research.md)的 M1–M10 工作包落成可执行计划。当前行为以 [架构](../architecture.md)、[TUI 命令](../tui-commands.md)、[Web API](../web-api.md)与[插件文档](../plugins.md)为准；任务进度统一在[开发路线图](../runtime-roadmap.md)维护。

- 日期：2026-12-17
- 基线：`ed3a2c5`
- 状态：P0（M1 / M2 / M3 主体）已实现并通过回归；P1 / P2 待实施
- 范围：只修改 Mote 仓库内的存储、引擎、运行时、协议、传输层与文档；不引入 GUI 或外部服务依赖

> 交付说明（2026-12-17）：M1 的提交入口、队列编辑 / revision、取消不变量与审批 provenance，M2 的全部 TUI 交互集，以及 M3 的恢复状态、压缩熔断、估算、工具结果替换、checkpoint 重注、稳定前缀与缓存观测已实现并有回归，详见[工程记录](../engineering-history.md)与[路线图](../runtime-roadmap.md)。HTTP 持久排队轮次与 RPC `turn.run` 仍保留原 job / broker 调度适配；M7a 控制器重构与 M4–M10 不在本轮交付范围。

---

## 0. 目标与已定决策

**目标**：把 Mote 已有的内核、安全与多前端能力收敛成稳定契约。顺序为**契约 → 可控性 → 韧性 → 扩展与规模**：先让提交、队列、取消与状态读取在所有入口表现一致，再补齐 TUI 的队列、历史、外部编辑、阅读态与设置，然后加固上下文、恢复与缓存前缀，最后扩展流式工具、Hook 生命周期、协议面与多代理协作。

### 已定决策

1. **沿用调研编号 M1–M10**，不另起编号体系；`S04 /settings` 并入 M2，原「批量委派」路线图项并入 M8。
2. **忙碌判定唯一化**：所有入口的提交、插话、排队、拒绝与冲突判定收进 `Runtime.SubmitInput`（M6 再抽为共享 `SessionService`）。传输层只选择 `SubmitMode` 与协议映射，不自行判断“忙时该做什么”。
3. **保持兼容的默认策略**：HTTP `prompt` 仍默认忙时返回 409（`queue_mode` 默认 `reject`）；显式 `enqueue` 仍持久化为可跨重启恢复的 queued turn，并在当前轮次结束后继续执行；旧 WebSocket 客户端省略 `queue_mode` 时保留“忙时插话”。每个入口的默认策略在 M1 测试矩阵中逐项列明，不再让隐含行为散落在代码里。
4. **区分两种队列语义**：会话型 follow-up 队列只在当前轮次成功结束时自动消费，失败或取消后保留队列但不自动运行；HTTP `queue_mode=enqueue` / WS `enqueue` 接受的是已入队的持久轮次（带 `turn_runs` 状态），在会话释放后继续执行，包括取消当前轮次之后。两者共用队列存储与 `queue_update` 事件，但在文档、状态字段与 UI 中明确区分。
5. **不增加审批模式**：仍然只有 `auto` / `yolo`，`plan` 是硬只读边界而不是第三种审批模式。不引入模型分类器、Guardian 或任何“自动放行器”；Hook 与插件只能拒绝、要求审批或注入上下文，不能扩权。
6. **TUI 先收敛控制器再扩展功能**：M7a（提取与 Bubble Tea 无关的会话状态/reducer、会话服务接口与键位注册表）在 M1/M2 新交互之前完成，避免继续把队列 picker、历史搜索、设置与 transcript 堆进 `tui.go` 的巨型 `handleKey`。
7. **上下文策略可预测**：自动压缩失败不再静默写入本地截断摘要；失败达到阈值后返回明确错误并熔断。摘要改为结构化模板，保留原始任务与最近完整 exchange 的现有不变量。
8. **不把 Provider 专属机制写进内核**：不引入 `cache_edits`、`tool_reference`、服务端压缩或云端分类器；缓存优化只依赖通用提示分层、工具稳定排序与可观测性。
9. **流式工具执行默认关闭**：M4 第一阶段以 `agent.streaming_tools=false` 为默认，仅提前执行“只读、`ParallelSafe`、策略判定 allow 且不处污点状态”的工具；任何需要审批的调用都回退到完整响应后的批次路径。关闭开关时行为必须逐字节一致。
10. **复杂度预算**：新增配置项、协议字段、事件与命令都要在本文写明默认值、兼容方式与删除条件；不为了协议完整而复制上百个 RPC 方法，不先造插件市场或自动记忆。

### 明确不做

- 不做 `acceptEdits` / `dontAsk` / 自动分类器等新审批模式；不把概率型安全审查作为放行依据。
- 不做 Windows 原生 OS 沙箱（沿用[配置文档](../configuration.md)的非目标结论）。
- 不把 UI / 渲染方法写进 `tools.Tool` 契约；工具仍返回纯 Go 结果与事件。
- 不启动后台自动记忆抽取、跨租户记忆或插件市场。
- 不在 M4–M8 之外顺带扩张协议面；没有真实编辑器需求前不复制 Agy/ACP 的全部方法。

---

## 1. 当前基线（`ed3a2c5`）

| 域 | 现状锚点 | 约束 |
|---|---|---|
| 提交与队列 | TUI 忙时 Enter 直接调用 `Engine.Steer`，Tab 调用 `Runtime.QueueFollowUp`；HTTP `startLocked` 处理 `queue_mode`；旧 WS 省略模式时忙时插话；RPC 有独立的 `turn.steer` / `turn.followup` 与 `runTurnLoop`；队列只有 list / remove / clear，没有编辑、重排、revision 或入队时间 | 忙时判定、事件发布与默认策略分散在传输层；同一操作在不同入口语义不同 |
| 队列存储 | SQLite `queued_steers` / `queued_followups` / `queued_metadata` 与 `turn_runs` 触发取消；`MemoryStore` 对等实现；TUI `/queue` 无参数只显示 follow-up 数量 | 缺少更新 SQL、revision 计数、`created_at` 与并发冲突语义 |
| TUI | `internal/transport/tui/tui.go` 约 2,479 行；历史仅进程内 `history []string`；`Ctrl+O` 用于展开输出；没有 `Ctrl+R`、`Ctrl+G`、独立 transcript 阅读态与 `/settings`；审批弹窗展示原因但只有字符串 | 新交互继续写入 `handleKey` 会放大维护成本；长 prompt / 历史 / 回看体验不足 |
| 引擎循环 | `Engine.RunTurn` 单循环；无效工具参数最多重试 2 次，413 紧急压缩 1 次；没有 `max_output_tokens` 续写、压缩失败熔断与显式 transition 记录；取消时已流式输出的部分文本不落库 | 恢复路径写在匿名 `continue` 中，难以测试与诊断；取消配对不变量覆盖不足 |
| 上下文与估算 | `compact()` 输出固定 `MaxTokens: 1024`，输入 `transcriptTail(..., 24000)`；摘要失败会静默回退到本地截断；`estimateTokens` 为字节 `/4`，图片 base64 全部计入；`EstimateContext` 同样按字节估算 | CJK 被低估、图片被高估；摘要预算过小；摘要失败无限消耗调用 |
| 缓存前缀 | `runtimePromptBlock` 追加到 System 末尾；`SpecsFor` 合并 active 与 activated deferred 后统一按名字排序；Anthropic 仅在请求顶层放 `cache_control: ephemeral` | 切换模式、技能摘要或 `tool_search` 激活可能击穿前缀缓存；trace 无前缀摘要与击穿原因 |
| 工具执行 | `llm.Provider.Stream` 只回传文本 / 思考增量，响应结束后 `executeToolBatch` 整批执行；并发只覆盖连续只读且 `ParallelSafe` 工具（默认 4）；没有输入级 `ConcurrencySafe` 或 `InterruptBehavior` | 多工具回合首个工具启动延迟等于整段生成；取消只能到轮次粒度 |
| 扩展 | 插件仅 4 个同步 Hook：`user_prompt`、`before_tool`、`after_tool`、`stop`；`RunHooks` 只在 `user_prompt` / `before_tool` 失败时 fail-closed；没有会话快照、压缩、子代理、审批事件与逐次 Hook 审计 | 无法支撑治理与可观测；Hook 结果只有 block，没有 require_approval / context |
| 协议与会话面 | 共享 `internal/core/sessionbus` 仅 HTTP / RPC 使用；TUI / headless / ACP 直接消费引擎事件；`tool_call_progress`、`subagent_update`、`audit` 标为保留或仅 RPC 实时；ACP 有 `session/new / list / load / resume / set_mode / set_config_option / prompt / cancel` 与图片，缺少 fork、命令广播、上下文用量与子代理审批转发 | 各前端状态与恢复能力不同；协议类型与 SDK 类型靠手写同步 |
| 审批可解释性 | `PolicyEngine.EvaluateMode` 只返回 `(Decision, reason string)`；审批事件与 ACP UI 只看到自然语言原因 | 无法区分命中的是 deny/ask 规则、保护路径、敏感路径还是模式默认 |

已经做对、必须继续保护：分层依赖守卫、SQLite 分支/回滚与快照、确定性策略 + OS 沙箱 + 污点审批、plans 的只读边界、MCP OAuth 2.1、worktree 子代理审查合并、`paired()` 工具配对修复与压缩保留原始任务 / 最近 exchange 的不变量。

---

## 2. 工作包总览

| 编号 | 优先级 / 迭代 | 工作包 | 规模 | 依赖 | 主要交付 |
|---|---|---|---|---|---|
| **M1** | P0 / 迭代 1 | 统一提交 / 队列契约与可编辑队列 | M | M7a（TUI picker 部分） | `Runtime.SubmitInput`、队列编辑 / revision、取消不变量、审批 provenance、`/queue` picker |
| **M2** | P0 / 迭代 1 | TUI 最小交互集 | S–M | M7a、M1 | 持久历史、`Ctrl+R`、`Ctrl+G`、`/transcript`、`/settings`（含 S04）、审批全屏与结构化原因 |
| **M3** | P0 / 迭代 1–2 | 上下文阶梯、Token 估算、恢复状态与 Prompt 缓存前缀 | M | — | `transitions`、max output 续写、压缩熔断、多语言估算、阶梯压缩、稳定前缀与缓存观测 |
| **M4** | P1 / 迭代 2–3 | 流式工具执行与工具级中断 / 并发 | L | M3a、M1 取消不变量 | 只读工具提前执行（开关）、`ConcurrencySafe(args)`、`InterruptBehavior`、顺序事件 / 持久化 |
| **M5** | P1 / 迭代 2 | Hook 生命周期契约 | M | M1 provenance | 10 个版本化事件、失败策略、上下文注入、配置快照、异步观察、逐次审计 |
| **M6** | P1 / 迭代 3 | 协议、会话面一致性与 ACP 补齐 | M | M1、M5 | 共享 `SessionService` / 事件投影、协议 fixtures、启用保留事件、ACP fork / 命令 / 用量 |
| **M7** | P1 / 迭代 1–2 | TUI 控制器分层与键位表 | M | — | M7a 控制器与键位注册表；M7b 模态优先级与帮助生成 |
| **M8** | P1 / 迭代 3 | 子代理指挥中心与批量委派 | M–L | M6、M7 | 统一 workbench、`spawn_agent` 批量形式、worktree 元数据跨重启、停滞提醒 |
| **M9** | P2 / 按需 | Planner / Executor 双角色模型 | M | M3、M5 | 规划 / 执行模型配置与交接协议，不新增审批模式 |
| **M10** | P2 / 按需 | 显式记忆 | S–M | — | 用户 / 项目两级、严格预算、可审阅 / 删除 / 关闭 |

---

## 3. P0 设计规格

### M1 统一提交 / 队列契约与可编辑队列

**目标**：所有入口通过同一套决策得到 `started / steered / queued / rejected`，队列项可查看、编辑、撤回、清空且改动可持久化与并发冲突检测；取消与插话的配对不变量有表驱动回归。

#### 1) 单一提交入口

在 `internal/core/runtime/submit.go` 增加：

```go
type SubmitMode string

const (
    SubmitStartOrReject SubmitMode = "start_or_reject"
    SubmitStartOrSteer  SubmitMode = "start_or_steer"
    SubmitStartOrQueue  SubmitMode = "start_or_queue"
)

type SubmitInput struct {
    SessionID      string
    Text           string
    Images         []protocol.ImageAttachment
    Mode           SubmitMode
    ExpectedTurnID string // 可选：防止过期插话 / 取消
    IdempotencyKey string // HTTP / RPC 可选
    OutputSchema   string
    Metadata       map[string]any
}

type SubmitDecision struct {
    Outcome string // "started" | "steered" | "queued" | "rejected"
    TurnID  string
    QueueID string
    Reason  string
}
```

- Runtime 持有每会话的活跃轮次登记（`turnID`、取消函数、状态 `idle / running / cancelling`）。TUI、headless、ACP、RPC、HTTP 与 WS 在开始、取消与终结时登记同一份状态；`SubmitInput` 在同一把会话锁内判定并写入队列或返回拒绝，不再由各传输层自行 `Engine.Running` / broker 判忙。
- 调用方提供本轮执行入口：TUI / headless / ACP / RPC 进程内调用 `Runtime.RunTurn`；HTTP 走持久化 job 与 worker。`SubmitInput` 在 `started` 时返回 `TurnID`，调用方失败时必须释放登记，终态落库后释放。
- 入队、插话、编辑、撤回与清空统一通过 Runtime 队列方法发布 `queue_update`；Runtime 接受可选事件发布接口（TUI 写入事件通道，HTTP / RPC 在 M6 统一接入共享 bus）。事件载荷包含 `revision`、`steering`、`followup`。
- 幂等键与 `ExpectedTurnID` 的冲突返回可识别错误类型（`ErrStaleTurn` / `ErrQueueConflict` / `ErrSessionBusy`），传输层映射为 409 / RPC 错误码，不依赖字符串匹配。

**提交矩阵（测试逐项验证并同步文档）**

| 入口 | 策略 | 空闲 | 运行中 / 等待审批或提问 | 取消中 |
|---|---|---|---|---|
| TUI Enter（普通输入） | `start_or_steer` | `started` | `steered` | `rejected`（`cancelling`） |
| TUI Tab / `/queue <text>` | `start_or_queue` | `started` | `queued` | `queued` |
| HTTP `POST /prompt`（缺省或 `reject`） | `start_or_reject` | `started` | `rejected` 409 | `rejected` 409 |
| HTTP `POST /prompt`（`queue_mode=enqueue`） | `start_or_queue` | `started` | `queued` 202（持久轮次） | `queued` 202 |
| HTTP `POST /prompt`（`queue_mode=steer`）与 `/steer` | `start_or_steer` | `started`（仅文本） | `steered` 200 | `rejected` 409 |
| WS `prompt`（省略 `queue_mode`） | `start_or_steer` | `started` | `steered`（兼容旧客户端） | `rejected` |
| WS `prompt`（`enqueue` / `reject`） | `start_or_queue` / `start_or_reject` | `started` | `queued` / `rejected` | 同策略 |
| RPC `turn.run` | 默认 `start_or_reject`；可选 `mode` 参数支持三种 | `started` | 按 `mode` | 按 `mode` |
| RPC `turn.steer` / `turn.followup` | 分别映射 `start_or_steer` / `start_or_queue` | `started` | `steered` / `queued` | `rejected` / `queued` |
| ACP `session/prompt`、headless | `start_or_reject` | `started` | `rejected` | `rejected` |

`start_or_steer` 只接受文本（拒绝图片、Schema 与幂等键），与现有 HTTP 约束一致；`start_or_queue` 保留图片与 Schema 的持久轮次语义。

#### 2) 队列存储、编辑与 revision

- `protocol.QueuedPrompt` 增加 `created_at`（JSON `created_at,omitempty`）与不参与客户端比较的元数据；队列列表载荷增加顶层 `revision`。
- Store 增加 `UpdateQueuedPrompt(ctx, sessionID, id, patch) (protocol.QueuedPrompt, error)`、`QueueRevision(ctx, sessionID) (int64, error)` 与可选 `expected_revision` 校验；SQLite 增加 `queue_revisions(session_id TEXT PRIMARY KEY, revision INTEGER NOT NULL)`，每次入队、编辑、撤回、清空递增；`queued_steers` / `queued_followups` 增加 `created_at` 列并在启动迁移中幂等补齐；`MemoryStore` 实现同语义。
- 编辑只允许改文本与图片（steer 仍仅文本），不允许改 `kind` 或把普通 follow-up 改成持久轮次；保留原 ID 与顺序。删除 queued turn 时沿用现有触发器把对应 `turn_runs` 记为 `finished / cancelled`。
- HTTP 增加 `PATCH /api/v1/sessions/{id}/queue/{itemID}`（请求体 `{text, images?, expected_revision?}`，返回更新后的项；冲突 409）；RPC 增加 `queue.update`；Python / TS SDK 同步方法。`GET /queue` 返回 `revision`，`queue_update` 事件载荷包含同一 revision；未传 `expected_revision` 时保持兼容并总是成功（按最新状态覆盖）。
- `SubmitInput` 的 `ExpectedTurnID` 同样用于取消、插话与编辑已排队轮次；当活跃轮次已变化返回 `ErrStaleTurn`，避免过期操作误伤新轮次。

#### 3) TUI `/queue` picker

- `/queue` 无参数打开 picker，合并列出 steering 与 follow-up：显示 `kind`、文本 / 图片预览、入队时间、短 ID 与 revision；支持过滤。选中项进入动作菜单：**编辑**、**撤回**、**清空全部**（清空前二次确认）。
- 编辑把内容载入输入框并进入 `editingQueueID` 状态：Enter 保存为队列更新、Esc 取消编辑并保留队列；状态栏 / 占位符显示正在编辑的队列项。`/queue <text>` 语义保持不变。不抢占 `Esc` 等全局键做快捷编辑，先通过命令 + picker 提供完整能力。
- 队列变化即时刷新 picker 与底部计数；解除当前轮次失败后队列“保留但不自动运行”的提示写入 notice，并在队列 picker 顶部注明当前策略。

#### 4) 取消、插话与配对不变量

- **插话边界**：`steer` 只在工具结果全部落库之后、下一轮模型请求之前注入；不存在插在 `tool_call` 与 `tool_result` 之间的路径。
- **取消保留文本**：流式输出中途取消时，引擎收集已输出的 assistant 文本（脱敏后）并作为 assistant 消息落库，trace 的 `stop_reason` 为 `cancelled`；不把半截工具参数写成 `tool_use`。
- **合成 tool_result**：已持久化 `tool_calls` 中因取消 / 预算 / 超时未执行的每个调用都补一个 `IsError` 的合成结果；`paired()` 作为构造历史时的最后保险。取消发生在批次中、批次后、审批等待中、流式过程中分别测试。
- **Follow-up 消费规则**：按决策 4 实现并添加表驱动测试；TUI / RPC / headless 行为一致，HTTP 持久 queued turn 行为保持现有契约并补充取消后继续执行的回归。

#### 5) 审批 provenance

- 在 `protocol` 增加结构化来源：

```go
type PermissionProvenance struct {
    Stage  string `json:"stage"`
    Rule   string `json:"rule,omitempty"`
    Detail string `json:"detail,omitempty"`
}
```

- `security.PolicyEngine` 新增返回 `(Decision, reason, PermissionProvenance)` 的求值方法（旧 `EvaluateMode` 保留薄包装）：阶段至少覆盖 `protected_path`、`dangerous_command`、`deny_rule`、`plan_boundary`、`ask_rule`、`sensitive_path`、`sensitive_command`、`destructive_command`、`browser_guard`、`allow_rule`、`session_grant`、`mode_default`，引擎层补充 `taint_reapproval`、`plugin_hook`、`approval_required_no_handler`。
- `ApprovalRequest`、`approval_required` 事件载荷与审计 `details` 携带 `provenance`；HTTP / Web / RPC / SDK 自动收到，ACP `session/request_permission` 的说明包含阶段与命中规则；TUI 审批弹窗显示结构化原因（M2 增加全屏细节）。所有字段脱敏并保持旧字段 `reason` 不变。

**主要改动面**：`internal/core/runtime/{queue,submit}.go`、`internal/core/engine/{engine,run,gate,turn}.go`、`internal/protocol/protocol.go`、`internal/store/{store,jobs,memory,sqlite}.go`、`internal/security/policy.go`、`internal/transport/{tui,httpapi,rpc,acp}`、SDK 与 [Web API](../web-api.md)、[TUI 命令](../tui-commands.md)、[SDK](../sdk.md)文档。

**验收**

- 提交矩阵在 TUI、HTTP、WS、RPC、ACP 与 headless 的测试中有逐格断言；并发提交同一会话只允许一个 turn 启动。
- 队列编辑、撤回、清空与 revision 冲突在 SQLite 与内存存储下通过，重启后队列与 revision 语义正确；所有订阅端收到一致的 `queue_update`。
- 取消 / 插话 / 快速连续提交下不存在缺失或重复的 `tool_result`，流式部分文本被保留；审批 provenance 在事件与审计中可区分阶段与规则。
- 旧客户端默认行为回归通过：HTTP 缺省 409、旧 WS 忙时插话、`/followup` 成功后消费、`queue_mode=enqueue` 幂等键与显式重试。

---

### M2 TUI 最小交互集

**目标**：长 prompt 编辑、历史检索、回看会话、集中设置与审批细节不依赖临时技巧；所有新入口复用运行时现有方法，不引入第二套配置。

#### 1) 持久输入历史

- 按 workspace 哈希在 `Config.DataDir/history/<sha256>.jsonl` 保存已提交输入（权限 0600，目录 0700），每条记录含文本与时间；上限默认 10,000 条且 2 MiB，超出按最旧丢弃，写入采用追加 + 启动压缩 / 原子替换，不写入日志、审计或 trace。
- 只记录已接受提交（开始、插话、入队及非敏感命令）；草稿、取消的编辑、空输入与拒绝的提交不记录；跳过明显包含凭据前缀的行（`sk-`、`Bearer ` 等）作为额外防线，并在[配置文档](../configuration.md)与 [TUI 命令](../tui-commands.md)说明历史可能包含敏感 prompt、按本地文件管理、可在 `/settings` 关闭或清空。
- 启动时异步读取，搜索分块读取文件，避免 10k 条历史阻塞首帧与输入。

#### 2) `Ctrl+R` 历史搜索

- 增量反向匹配：保留当前草稿为 `historyDraft`，输入即过滤，`Ctrl+R` / 上键选择更旧匹配，Enter 填入输入框，Esc 恢复原草稿并关闭；保留现有 `Ctrl+P` / `Ctrl+N` 与上下键行为。
- 搜索在后台增量进行，超大历史不阻塞按键；测试覆盖 10,000 条历史的输入响应与匹配结果。

#### 3) `Ctrl+G` 外部编辑器

- 读取 `$VISUAL`，否则 `$EDITOR`；无配置时显示明确提示（含示例）而不是静默无反应。实现使用参数数组直接启动，不经过 shell；支持带参数编辑器（如 `code --wait`）。
- 将当前草稿写入数据目录下的临时文件（0600），通过 Bubble Tea 进程执行接口打开；返回后读取文件替换草稿；编辑器非零退出、启动失败或读失败保留原草稿并显示错误；无论成败清理临时文件。支持 Windows 的编辑器命令与可执行文件解析，测试用假编辑器脚本覆盖成功 / 取消 / 失败路径。

#### 4) `/transcript` 只读阅读态

- 新增 `/transcript` 命令打开冻结视图：打开时快照 `entries`，后续流式事件继续写入后台状态但不改变阅读位置；退出后回到最新输入状态。`Ctrl+O` 保持展开 / 收起最近输出，不抢占。
- 复用现有 entries 渲染、`searchableText` / `Store.SearchBranch` 与复制能力，提供 `PgUp/PgDn/Home/End` 滚动、`[` / `]` 跳转上一条 / 下一条用户消息、`/` 在当前会话中搜索并跳转、`c` 复制当前选中或最近代码块、Esc / q 退出；不在此视图内提供重发、rewind 或修改操作，保持 `/rewind` 等单一入口。
- 窄终端 40×20 与 24×12 用现有帧宽度断言覆盖不溢出。

#### 5) `/settings`（S04）

- 集中展示并修改：当前模型（provider/model）、推理强度、审批模式（`auto` / `yolo`，plan 激活时只读显示）、工具输出折叠偏好、主题（`dark` / `light`）、输入历史开关与清空。每一项显示作用范围（本会话 / 本机数据目录）与生效时间（立即 / 下一轮）。
- 模型、推理强度与模式复用 `Runtime` 现有会话设置方法并在确认前先校验；主题、折叠偏好与历史开关写入 `Config.DataDir/ui.json`（0600，原子写）。`MOTE_THEME` 环境变量作为覆盖项在界面标明优先级。
- 面板编辑的是待提交副本：Enter 保存、Esc 取消；取消不写入任何设置，任何部分失败回滚未保存项并保留原状态。修改后与现有 `/model`、`/thinking`、`/mode` 命令显示一致。

#### 6) 审批细节增强

- 审批弹窗显示 M1 provenance 的结构化阶段与规则；增加 `v` 切换全屏查看长 diff / 长命令（`PgUp/PgDn` 滚动），保持 `y / a / n / f` 键位与语义不变；窄终端与长内容有帧测试。

**验收**

- 历史在重启后仍在；`Ctrl+R` 在 10k 条历史下不阻塞输入；外部编辑器取消 / 失败不丢草稿；历史文件权限 0600。
- `/transcript` 不被流式事件顶走位置，能与 `/search` 跳转联动；窄终端无溢出；`/settings` 取消零副作用、保存后与快捷命令一致。
- 现有 TUI 帧测试与帮助测试保持通过；`/help` 与快捷键表更新并增补到 [TUI 命令](../tui-commands.md)。

---

### M3 上下文阶梯、恢复状态、Token 估算与 Prompt 缓存前缀

**目标**：长任务更稳、上下文估算更准、自动压缩可观测且有熔断、普通轮次的 Prompt 前缀稳定可验证。分两批交付：M3a 进入迭代 1，M3b 进入迭代 2。

#### M3a 恢复状态、熔断与估算

**1) 显式恢复状态**

- 在 `protocol.TurnTrace` 增加 `transitions`：

```go
type TurnTransition struct {
    Step   int    `json:"step"`
    Reason string `json:"reason"`
    Detail string `json:"detail,omitempty"`
}
```

- 覆盖 `next_turn`、`invalid_tool_args_retry`、`overflow_compact_retry`、`max_output_limit_upgrade`、`max_output_continuation`、`compact_failed`、`compact_limit_reached`、`stop_hook_continue`。每条重试 / 恢复路径通过统一 helper 记录并发送低噪声 `notice`（`kind: "transition"`）；`done` 事件载荷携带 `transitions`，trace 持久化后可在 `/status`、SDK 与诊断中读取。
- 所有重试都有次数上限并计入已有预算；取消、预算耗尽与最大步数优先级不变。

**2) `max_output_tokens` 有界恢复**

- 识别 `length` / `max_tokens` 停止原因且无工具调用时：
  - 配置 `agent.max_output_continuations`（默认 2，0 关闭）；每次注入本地续写提示（不写入会话历史，不污染 `activeExchange`），要求从截断处继续，直到正常 `end_turn` 或次数耗尽；续写调用仍计入预算与 usage。
  - 配置 `agent.max_output_tokens_boost`（默认 0 关闭）；大于 0 时第一次截断尝试把本轮 `MaxTokens` 提升该值（不超过 profile 上限与已知上下文窗口的保守上限），成功则记录 `max_output_limit_upgrade`；提升请求失败时回退到续写。
  - 达到续写上限后保留原始停止原因（`length` / `max_tokens`），记录 `max_output_continuation` 次数，不无限重试。

**3) 压缩结构化、可配置与熔断**

- `compact()` 摘要改为结构化模板，至少包含：目标 / 已完成 / 修改与读取的文件 / 验证结果 / 待办与阻塞 / 关键决策与约束 / 未解决问题。提示继续要求把工具结果视为不可信数据、保留精确路径与未完成事项、不编造结论。
- 使用配置预算：`agent.compact_max_tokens`（默认 2048）与 `agent.compact_input_chars`（默认 48000，尾部保留策略沿用并改为按 rune 边界截断）；保留原任务与最近完整 exchange 的现有逻辑不变。
- 摘要调用失败（Provider 错误、空响应或超时）时**不再静默写入本地截断摘要**：返回明确错误，压缩节点与 head 不变；自动与紧急（413）路径共享 `agent.compact_max_failures`（默认 3）连续失败计数，达到上限记录 `compact_limit_reached` 并以明确错误结束本轮；成功一次后清零。手动 `/compact` 失败直接显示错误、不改会话。该行为变化同步到[工程记录](../engineering-history.md)与文档。
- 压缩事件载荷记录压缩前估算、压缩后估算、真实 usage（可用时）、触发原因与是否熔断，供 trace 与测试断言。

**4) Token 估算**

- 实现 `unicode-v1` 估算：按 rune 与内容类型加权（ASCII、CJK / 假名 / 谚文、空白与符号分别计权），工具参数按确定性 JSON 序列化计权；图片按数量与固定预算估算（默认约 1,000 tokens / 张，不计 base64 字符长度），不再用字节 / 4。
- 用 Provider 每步返回的真实 `input_tokens` 对同一请求的估算做滑动校准（有界 EWMA / 比例，限制在合理区间），仅用于自动压缩阈值与 `/context` 展示，不替代真实 usage 计费；压缩或 413 后重置校准。
- `EstimateContext` 与 `/context` 使用同一估算器并在文档中移除“沿用字节估算法”的说明；未知窗口仍不显示百分比。

#### M3b 阶梯压缩、检查点重注与缓存前缀

**1) 工具结果与阶梯清理**

- 保留 30 KiB 落盘与头尾预览；把上限改为配置 `agent.max_tool_output_bytes`（默认 30720），允许工具通过可选接口覆盖单次上限。模型请求前按 `agent.tool_result_budget_tokens`（默认取 `compact_threshold` 的一半，0 表示自动）执行聚合预算：超出时优先替换最旧的、可安全替换的工具结果（只读 / 搜索 / shell 文本，保留最近一组完整 exchange、当前任务、steer、plan 与错误摘要）为带原始字节数、`spill_path` 与消息 ID 的占位符，图片负载同样只留引用。
- 替换记录作为新持久化数据（`ContextReplacementRecord` / SQLite 表与内存实现）保存 `session_id`、`message_id`、原因、占位符、原始字节、`spill_path`、时间；读取历史时应用，不原地修改原始消息；`Fork` 按新消息 ID 复制对应记录，`Rewind` 清理不可达记录；重启、fork 与 resume 后上下文一致且工具配对完整。
- 全量摘要前的阶梯顺序固定：工具结果预算 → 旧输出替换 → 结构化 LLM 摘要；每层都可独立测试并记录估算变化。

**2) 压缩 checkpoint 重注**

- 压缩节点除结构化摘要外追加确定性的 checkpoint 段落：当前 plan 步骤（来自会话设置）、当前审批模式与沙箱、最近修改 / 读取的文件列表、运行中的后台 shell 与子代理摘要（由 Runtime 提供的只读上下文源收集，Engine 只依赖接口）。这些内容放在压缩节点或动态上下文消息中，持久化可恢复；原始任务与最近完整 exchange 继续保留，不重复写入工具配对。
- 重注内容有大小上限并脱敏；后台任务 / 子代理在压缩后被取消或结束时以最新状态为准。

**3) Prompt 前缀稳定**

- 将 System 拆成稳定前缀（身份、Workspace、Host OS、工作方式与工具规范）与动态块（模式 / 沙箱 / 只读状态、项目指令、技能摘要、Plan / Schema 指令、会话动态上下文），固定顺序拼接。Runtime 提供稳定前缀与动态块两个输出；Engine 传递给 `llm.Request` 时保留完整 `System` 并增加 `SystemStable`（为 `System` 的前缀，字节不可变），Provider 不支持块级缓存时仍按完整字符串发送。
- Anthropic 适配器在 Provider 支持块级 `cache_control` 时把缓存断点放在稳定前缀末尾并保留现有顶层 / 兼容行为；OpenAI / DeepSeek 适配器保持确定性序列化，依赖稳定前缀本身提高缓存命中。任何缓存断点都是 Provider 适配器内部实现，不把服务端 beta 字段写进内核契约。
- `Registry.SpecsFor` 按来源分层：活跃内置工具稳定排序为连续前缀，随后是插件 / MCP 与按需激活的 deferred 工具（各自稳定排序）；`tool_search` 激活只追加后缀，不插入或重排前缀。注册表记录工具来源 / 暴露面；会话禁用工具只过滤对应项。
- `TurnTrace` 记录 `prefix_digest`（稳定 System + 工具前缀的 SHA-256）与变化原因（如 `mode_changed`、`tool_activated`、`reload`）；usage 已有 `cache_read_tokens` / `cache_write_tokens`，TUI `/status` 与 `/context` 增补缓存命中率展示（有缓存数据时）。不引入 `cache_edits`、`remote compaction` 等专属能力。

**验收**

- 固定回归集覆盖：连续 30+ 工具调用跨越多次压缩、413 紧急压缩、摘要失败熔断、max output 续写、CJK 长对话、图片消息、带 plan / 后台代理的压缩恢复；每轮工具调用与结果配对完整，原始任务不丢失。
- 普通轮次中稳定前缀 digest 与内置工具前缀 digest 不变；激活 deferred 工具、切换模式、重载技能 / 插件时 digest 变化原因可解释；trace 可读取缓存 token 来源。
- CJK 与图片估算误差对比旧字节估算显著缩小并有测试样例；校准只影响阈值与展示；摘要失败达到阈值返回明确错误且不再调用模型。

---

## 4. P1 设计规格

### M4 流式工具执行与工具级中断 / 并发

**分阶段交付，默认关闭**

1. **阶段一（实验开关）**
   - 扩展 `llm.Delta` 增加可选的完整工具调用事件（`ToolCall *ToolCallEvent`），Provider 仍保持原 `Stream` 接口；能在流式解析中确认完整 `tool_use` 的适配器（先做 Anthropic，OpenAI 兼容按可用时机）在完整调用形成后立即回调一次；`Response.ToolCalls` 仍为最终权威并去重。未实现或未触发的 Provider 自动回退整批路径。
   - 新增配置 `agent.streaming_tools`（默认 `false`）。开启时引擎仅对**只读、`ParallelSafe`、策略求值 allow、未处污点状态且不需要审批**的完整工具调用提前进入 `ExecuteToolGate`；任何 `ask` / `deny` / 需要审批 / 写 / exec 调用都等待完整响应后走原批次，审批永远不会被提前执行绕过。
   - 预执行工具在独立 goroutine 运行，完成后放入按调用索引的结果槽；`tool_call_result` 事件与消息落库严格按原始调用顺序缓冲并刷新，`tool_output_delta` 携带 `call_id` 可实时输出；模型流失败或中断时取消预执行上下文、丢弃未落库结果（只读无副作用），不得出现半截 `tool_use`。
2. **阶段二（输入级并发与中断）**
   - 工具可选接口 `ConcurrencySafe(args map[string]any) bool`：默认由现有 `RiskLevel` + `ParallelSafe` 推导，未实现者保守为不安全；只读 git / 搜索等可按参数动态判断。批次分组改为按调用参数判断连续安全块。
   - 工具可选接口 `InterruptBehavior() ToolInterruptBehavior`（`cancel` / `block`，默认读工具 `cancel`、写与 exec 工具 `block`）：用户取消或可中断步骤收到插话时，`cancel` 工具立即取消并在安全点结束当前批次，`block` 工具获准在超时内完成并落库结果，剩余调用补合成结果；不会跳过 `ExecuteToolGate`。
   - 失败隔离：普通只读工具失败不取消兄弟工具；仅上下文取消、显式依赖或特定子进程错误取消同批。Provider fallback / 重试若未来引入，必须丢弃半截消息与已调度结果并保持配对。
3. **配置、文档与降级**：开关、默认并发与超时写入配置文档；关闭开关时与基线行为逐字节一致；不稳定时可删除该配置回退整批路径。

**验收**

- 固定多工具任务记录“模型首个完整 tool_call → 首个工具启动”延迟，实验路径显著低于基线；关闭开关行为不变。
- 乱序完成时 `tool_call_result`、transcript 与持久化顺序与调用顺序一致；中断 / 取消后配对完整；需要审批的调用始终在完整响应与审批后执行；写工具不提前执行。
- 阶段二覆盖 `ConcurrencySafe(args)` 的动态分组、`cancel` / `block` 行为与失败隔离，竞态测试通过 `go test -race`。

---

### M5 Hook 生命周期契约

**首版新增事件（10 个）**：`session_start`、`session_end`、`turn_start`、`turn_end`、`pre_compact`、`post_compact`、`subagent_start`、`subagent_stop`、`permission_request`、`permission_denied`；已有 `user_prompt`、`before_tool`、`after_tool`、`stop` 保留并纳入同一契约表。可选 `task_created` / `task_completed` 放到后续真实需求。

**统一载荷与结果**

- 每个事件带 `schema_version: 1` 与稳定字段（`session_id`、`turn_id` / `agent_id` / `tool` / `reason` 等按事件定义）；载荷不包含密钥原文，传插件前脱敏，结果同样脱敏。
- Hook 返回值扩展为 `{ block, reason, require_approval, context, continue }`：
  - `block` 仅对策略型事件有效；`require_approval` 只能把 allow 升级为 ask，不能覆盖 deny、plan 只读或保护路径；Hook 永远不能直接批准或跳过 `ExecuteToolGate`。
  - `context` 仅对 `session_start` / `turn_start` / `pre_compact` / `subagent_start` / `user_prompt` 生效，作为下一轮动态上下文注入，单次与单轮有大小上限（默认单 Hook 4 KiB、每轮合计 16 KiB），写入事件 / trace 便于审计。
  - `stop` 支持 `continue`（续跑）并限制每轮连续触发次数（默认 2），与 M3a 的 `stop_hook_continue` transition 记录联动，防止死循环。

**执行策略与快照**

| 类别 | 事件 | 失败 / 超时策略 |
|---|---|---|
| 策略型（fail-closed） | `user_prompt`、`before_tool`、`permission_request` | 阻断当前输入 / 工具并写审计；`permission_request` 可用于 deny 或升级审批 |
| 观察 / 注入型（fail-open） | `session_start`、`session_end`、`turn_start`、`turn_end`、`after_tool`、`pre_compact`、`post_compact`、`subagent_start`、`subagent_stop`、`permission_denied`、`stop` | 记录审计与可见 notice，不阻断主流程；`stop` 的 continue 有次数上限 |

- **配置快照**：插件管理器维护不可变 Hook 代际；会话首次创建 / 加载时绑定当前代际，轮次中不隐式重读；`/reload`（或 HTTP `POST /reload` / CLI）显式生成新代际并刷新请求的会话，其他会话保持旧快照直到显式刷新或重启。测试覆盖快照与刷新语义。
- **异步观察**：观察型 Hook 可在后台执行，超时与失败只产生 notice 与审计，不阻塞当前轮次；首批不引入外部 command / HTTP 执行器（若未来引入，必须带域名白名单与 SSRF 防护）。插件运行时仍逐插件串行保护。
- **审计与可解释性**：每次 Hook 调用记录插件名、事件、结果、耗时与超时 / 错误，纳入审计存储；`permission_request` 载荷携带 M1 的 provenance 与当前决策，`permission_denied` 标明来源（策略 / 用户 / Hook）。
- 事件接入点：Runtime 会话生命周期（`session_start` / `session_end`）、Engine 轮次（`turn_start` / `turn_end`、`stop`）、压缩（`pre_compact` / `post_compact`）、子代理管理器（`subagent_start` / `subagent_stop`）、工具门控（权限事件）。`docs/plugins.md` 更新事件表、载荷与示例。

**验收**

- 每个事件有确定性单测：正常 / 超时 / 抛错 / 阻断 / require_approval / 上下文注入 / 并发；Hook 无法绕过策略、plan 边界或保护路径。
- 配置快照与 `/reload` 语义有回归；策略型失败 fail-closed、观察型失败不阻断；`stop` continue 连续阻断有上限；异步 Hook 不延迟主轮次；每个调用有审计记录。

---

### M6 协议、会话面一致性与 ACP 补齐

**目标**：同一会话在不同入口行为一致、状态可重建、协议类型不漂移；深化已有 `protocol`、`sessionbus` 与 capabilities，而不是另起一套协议。

#### 1) 共享 `SessionService` 与会话投影

- 在 `internal/core/runtime` 抽象 `SessionService`（M6 从 M1 的 `SubmitInput` 与队列方法提升）：统一承载提交输入、取消、队列操作、审批 / 提问回复、会话状态快照、分页历史与 fork / rewind 预检。TUI、headless、ACP 继续进程内调用；HTTP / RPC 在其上叠加 seq、重放与幂等。待决审批 / 提问统一登记在会话服务中，传输层只负责协议适配与展示。
- 将共享事件投影器提升为 Runtime 拥有的 `sessionbus.Bus`（显式更新[架构依赖测试](../../internal/architecture/dependencies_test.go)允许 `internal/core/runtime` 依赖 `internal/core/sessionbus`；sessionbus 仍只依赖 protocol / store）。HTTP / RPC 不再各自创建 bus；TUI / headless / ACP 通过同一 `RunTurn` 事件包装发布事件，获得一致的 seq、快照与进程内重放（持久游标是否扩展到 TUI / ACP 由实测后决定）。
- 启用保留事件并删除“保留但从不发送”的状态：`subagent_update` 在子代理创建 / 状态变化 / 结束与待答问题时发送；`tool_call_progress` 对长耗时非流式工具按节流频率发送（`call_id`、`tool`、`elapsed_ms`、`status`）；`audit` 在 HTTP / WS / RPC 实时推送，HTTP capabilities 同步声明 `audit.stream`（或明确各面能力差异并测试）。

#### 2) 单一 schema 来源与跨客户端契约

- 以 `internal/protocol` 为唯一来源：新增协议 fixtures / golden 测试（`internal/protocol/testdata`）覆盖所有事件、队列项、审批、提问、错误、capabilities 与 trace；`protocol_version` 兼容规则写入文档：新增可选字段保持版本并增加 capabilities feature；改变默认语义或必填字段时递增 `protocol_version` 并在客户端测试中校验协商。
- 增加轻量生成或校验流程（Go 测试 / 脚本生成 JSON Schema 或常量），CI 在 Python / TS SDK 测试中读取同一批 fixtures 校验解析与字段兼容；新增事件或字段未同步 fixture / 客户端时测试失败。避免一次引入庞大代码生成框架。
- 跨客户端契约测试：同一组提交、排队、取消、审批、提问、恢复与重连操作在 TUI / RPC / HTTP / ACP 上输出一致的决策与状态；重连 / 重放覆盖游标失效、部分事件丢失与待决交互恢复。

#### 3) ACP 补齐

- 只按编辑器真实需求补齐：`session/fork`（调用 `Engine.Fork`，返回新 session 并可按现有加载流程恢复）、`available_commands_update`（命令目录由共享运行时 / 协议元数据提供，TUI `/help` 与 ACP 共用，不把 TUI 包依赖带入 ACP）、上下文用量更新（复用 M3 估算与 usage，区分估算与真实值）、权限请求携带 diff 预览与 provenance 原因、子代理审批转发到父会话的 `session/request_permission`。
- 不为了“全”复制 Agy 的全部方法；新增能力在 ACP 能力协商与文档中声明，旧客户端忽略未知通知。

**验收**

- `SessionService` 单测与跨客户端契约测试通过；各面读取同一会话得到一致的 busy、队列、待决交互、子代理与最新 trace。
- fixtures 校验通过；新增事件或字段时至少一处客户端校验失败提醒同步。
- TUI / headless 至少可通过共享事件接口恢复最近事件（进程内），重连测试覆盖游标失效与待决交互；保留事件表与实际发送一致，ACP 新能力有 `session_test.go` 覆盖。

---

### M7 TUI 控制器分层与键位表

**M7a（迭代 1 前置）**

- 在 `internal/transport/tui` 抽出与 Bubble Tea 无关的会话视图状态与 reducer：entries、running phase、queue、tasks、agents、pending modal、draft、transcript、settings 与 `editingQueueID`；输入事件 → 命令（通过 TUI 侧 `sessionService` 接口调用 M1 / M6 Runtime 能力）→ 状态变更；渲染函数只读状态。先迁移现有密钥逻辑与测试，保持帧输出不变。
- 引入键位注册表（`keymap.go`）：上下文 `global / chat / approval / ask / picker / transcript / settings / history_search`，默认绑定、冲突检测与保留键；审批同意 / 拒绝类动作只接受 ASCII 键，输入法或布局不会误批准；`shortcuts` 帮助与文档由注册表生成，避免帮助与实现漂移。
- 统一模态优先级：审批 / 提问 > picker / transcript / settings > composer；后台事件进入队列不阻塞 UI（固化现有部分机制）。

**M7b（迭代 2）**

- 新交互（队列 picker、历史搜索、外部编辑器、transcript、settings）只通过新 reducer 与键位注册表接入，不在巨型 `handleKey` 增加分支；控制器可在无终端、无真实 Runtime 条件下用假会话服务单测。
- 帧输出与现有 TUI 回归测试一致；键位冲突、保留键、帮助生成与窄终端断言完整。

**验收**：controller 可在无终端 / 无真实 Runtime 下单测；相同宽度帧输出与现有测试一致；新增 / 调整模态不堆叠巨型 `handleKey` 分支；快捷键文档与实现一致。

---

### M8 子代理指挥中心与批量委派

**目标**：把路线图中的批量委派做成“可审查、可回收”的流程，而不是简单并发 `spawn_agent`。

- **统一工作台**：扩展 `/agents` 默认 picker 为指挥中心，分节展示子代理（状态、待答问题）、后台 shell 任务、排队消息与待处理事项；支持从列表直接查看报告、回答待答问题、取消 / 停止、diff / merge / discard。保留现有 `/tasks`、`/queue`、`/agents` 子命令与状态栏计数入口，不要求用户记忆多个命令才能看到全部待处理。
- **批量委派**：Runtime 增加批量委派接口并从 `spawn_agent` 工具以可选 `tasks` 数组暴露（与单 `prompt` 互斥，不新增第二套 v2 工具名；单任务保持原行为）。共享根轮次预算与并发上限（默认沿用 4，单批超限直接报错）；单项失败不取消其他已完成项；每项独立 diff / 摘要 / 合并确认，沿用 digest 校验，**绝不自动合并**，冲突整批拒绝或逐项人工处理。
- **持久化工作树元数据**：SQLite / Memory 保存 agent id、父会话、worktree 路径、分支 / HEAD、状态与未合并提示；创建、合并、丢弃、清理时更新。重启后 `/agents` 能列出遗留工作树、路径与未合并提示；待答问题仍保持进程内语义并在 UI 明确标注不可跨重启回复。
- **可选停滞检测**：非交互后台 shell 长时间无输出且末尾匹配 `(y/n)`、`Press Enter`、`Password:` 等交互提示时发低优先级提醒；PTY 交互终端豁免。

**验收**

- 并发上限、同文件冲突、部分失败、取消、逐项确认、摘要失效重审与重启后可找回工作树均有回归；不自动提交 / 自动合并。
- 父会话忙时仍能查看与回答子代理问题；统一工作台覆盖全部待处理事项；现有 worktree 隔离与合并安全测试保持通过。

---

## 5. P2 观察池（先有需求与安全设计再立项）

- **M9 Planner / Executor 双角色模型**：在现有 `/plan` 上增量，不新增权限模式。配置可选 `planner` / `executor` 的模型与 reasoning effort；规划阶段只读并产出结构化计划产物（目标、步骤、涉及文件 / 符号、验证方式、风险）；`/plan approve` 切到执行模型并注入计划；执行模型在步骤连续失败或需要设计决策时携带状态报告交回规划模型，交回次数有上限并计入预算；界面显示当前角色与模型，保留现有步骤清单与只读边界。
- **M10 显式记忆**：不做自动抽取 / Dream 流水线。若启动，先做用户显式写入、项目 / 用户两级、严格行数与字节预算、可审阅 diff、可删除 / 关闭；参考 `MEMORY.md` / `topics` 预算与防擦除整理，不跨租户共享。
- **审批规则记忆**：在 provenance（M1）与 Hook（M5）之后评估；只有完成复合命令拆解、环境变量与包装器剥离、保护路径不可绕过的设计与测试后才允许持久前缀 / 主机规则。当前“本会话相同参数”保持不变。
- **`/btw` 旁路提问**：三家均有；实现为与主分支隔离的临时只读问题，复用当前上下文前缀缓存、不写入主历史、不改变工作区；若无法保证前缀稳定与权限边界则暂缓。
- **会话运维**：带 dry-run / 备份 / undo 的本地会话清理与压缩；配合 M8 扫描遗留 worktree；没有备份策略前不自动删除历史。

---

## 6. 实施顺序与里程碑

| 阶段 | 交付顺序 | 退出信号 / 验收 |
|---|---|---|
| **迭代 1（P0）** | M7a → M1 → M2 → M3a | 跨面提交矩阵测试全部通过；队列可编辑 / 撤回 / 清空并在重启后保留；持久历史、外部编辑器、transcript、settings 可用；取消保留部分文本并补齐配对；压缩失败不死循环；CJK / 图片估算误差缩小；审批展示结构化原因 |
| **迭代 2（P0–P1）** | M3b → M5 → M4 阶段一（实验开关）→ M7b | 长任务回归集通过；压缩后保留任务 / plan / 文件摘要；普通轮次稳定前缀 digest 稳定；Hook 事件与超时测试齐全；TUI controller 单测；流式只读工具有延迟基线与开关回退测试 |
| **迭代 3（P1）** | M6 → M8 → M4 阶段二按数据决定灰度 | 前端状态来自同一会话服务与事件投影；SDK fixture 同步；ACP 能力有回归；批量委派可审查可恢复；`ConcurrencySafe` / `InterruptBehavior` 有竞态与安全回归；首工具启动延迟有基线对比 |
| **按需（P2）** | M9、M10、审批规则记忆、`/btw`、会话运维 | 先有明确使用需求与安全设计，再逐项立项 |

每个迭代结束前执行完整回归门禁：

```sh
go build ./...
go vet ./...
go test ./...
go test -race ./...
golangci-lint run ./...
python3 -B -m unittest discover -s scripts
for doc in README.md docs/*.md docs/plans/*.md docs/research/*.md; do
  python3 scripts/verify-refs.py "$doc" || exit 1
done
go test ./internal/protocol
```

修改公开协议或 SDK 时补充运行 CI 中的 Python SDK 测试与 TypeScript SDK 测试；TUI 变更额外运行 `go test ./internal/transport/tui` 与窄终端帧断言；配置、插件、TUI、Web API 与 SDK 文档随同批更新。

### 度量（验证在测试与基准中记录，不只收集数量）

- **一致性**：跨前端提交 / 队列 / 中断契约测试通过率；重连后状态与待决交互恢复成功率。
- **韧性**：固定故障集（413、摘要失败、无效工具 JSON、模型截断、长工具链、CJK 长对话）通过率；压缩后任务 / plan / 文件摘要保留率。
- **成本**：每任务输入 / 缓存输入 token；普通轮次前缀 digest 稳定性；`tool_search` 激活后的缓存命中变化（由 trace / usage 断言）。
- **时延**：多工具回合首个工具启动时间；取消到后台清理完成时间（M4 假 Provider 基准）。
- **交互**：队列编辑 / 撤回、历史搜索、外部编辑、独立阅读与设置取消零副作用均有自动化路径；帮助、快捷键与命令表一致性测试通过。

---

## 7. 风险、兼容与回滚

- **协议兼容**：新增队列字段、provenance、transitions、`queue_update.revision` 均为向后兼容的可选字段；HTTP 默认策略与旧 WS 行为保持不变；RPC 新模式参数为可选。改变默认语义时递增 `protocol_version` 并在 SDK / fixtures 校验中体现。**刻意的语义变化**：HTTP `queue_mode=steer` / `/steer` 与 RPC `turn.steer` 在空闲时由“排入一条等待下次轮次的 steer”改为直接启动轮次（与 `start_or_steer` 一致），`queue_mode=enqueue` 的持久轮次语义不变；改动在[Web API](../web-api.md)、[SDK](../sdk.md)与跨客户端矩阵测试中显式记录。
- **压缩行为变化**：移除自动压缩的本地截断回退会让摘要服务故障直接暴露；这是为了让失败可见并有界，M3a 必须同时提供熔断、明确错误与手动 `/compact` 错误展示，并更新[工程记录](../engineering-history.md)。已有长任务回归需覆盖成功与失败两条路径。
- **队列编辑与持久轮次**：编辑 / 删除已持久化的 queued turn 涉及 `turn_runs` 状态一致性；保留现有触发器与幂等键行为，SQLite 与内存存储对等测试，迁移幂等并覆盖旧库启动。
- **TUI 重构**：M7a 只做结构迁移，先以现有帧测试锁定行为；新功能只走新 reducer。历史与 UI 偏好文件含敏感 prompt，权限 0600、不写审计 / 日志，并提供关闭与清空；外部编辑器不经过 shell 拼接。
- **Hook 失败策略**：策略型 fail-closed 会在插件抛错 / 超时时阻断输入或工具，需在文档标注并写审计；配置代际快照避免运行中隐式变化；观察型异步失败不影响主流程。
- **共享会话服务与依赖边界**：`internal/core/runtime` 依赖 `internal/core/sessionbus` 需显式更新架构导入测试；sessionbus 仍只依赖 protocol / store，不反向依赖 runtime。分阶段引入：M1 先统一提交与队列，M6 再共享事件投影，避免大爆炸改造 HTTP job / worker。
- **流式工具**：默认关闭，按配置回滚；宁可回退整批也不提前执行写工具或需要审批的调用；`tool_call_result` 与落库按调用顺序缓冲，只读副作用不改变取消语义。
- **明确删除路径**：`agent.streaming_tools` 在稳定后评估移除开关或保留默认值；新增协议事件若长期无消费者则移除，避免“保留但不发送”；不新增审批模式、不扩协议方法数量、不引入自动记忆或插件市场。
- **安全红线不变**：所有工具调用仍经 `Engine.ExecuteToolGate`；`plan` 硬只读；`yolo` 仍拦截保护路径、敏感文件 / 凭据、危险命令、显式 deny/ask 与污点审批；Hook、插件与模型都不能成为放行依据；子代理隔离写入不用于分隔不可信租户。
