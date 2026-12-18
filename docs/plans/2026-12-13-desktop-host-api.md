# Mote 面向桌面客户端（Desk）能力补齐方案

> 本文保留立项时的缺口与拟议接口。当前行为见 [TUI 命令](../tui-commands.md) 和 [Web 接口](../web-api.md#会话与轮次)。

- 日期：2026-12-13
- 仓库：[Mote](../../README.md)
- 基线：`5b177d8`
- 状态：主体能力已实现（P0/P1 接口已落地并通过 `go test -race ./...`、`go vet ./...` 与 Windows/Linux 交叉编译验收）。Windows 原生 OS 沙箱为明确非目标，不做也不排期；Job Object 仅用于进程清理，不是沙箱。
- 范围边界：**本文只定义 Mote 仓库自身需要补齐的内核、协议与传输层能力**，不包含任何 GUI / WebView / 前端代码，也不依赖既有 GUI 实现。

---

## 0. 结论与已定决策

Mote 的 Agent 核心引擎能力已经很扎实（流式输出、审批、提问、Plan、Steer、Compact、Fork、Rewind、文件快照、子 Agent、费用预算、append-only 审计、macOS/Linux OS 沙箱），但面向桌面客户端（Desk）接入还缺少一份**完整、自洽、不依赖外部源码补丁**的宿主契约。

### 已定决策

1. **Windows 原生 OS 沙箱是明确非目标（不做，也不排期）**
   - macOS（Seatbelt）与 Linux（bubblewrap）保持现有 OS 沙箱不变。
   - **Windows 不实现原生 OS 沙箱**（不做 AppContainer / Restricted Token / NTFS ACL 改写 / WFP 防火墙规则），也不在后续路线图中重新评估。原生 Windows 环境与 Pi 对齐：由 Mote 应用层策略引擎（`ask` / `auto` / `plan` / `yolo`）、工具审批、工作区路径边界校验与敏感环境变量脱敏提供防护；需要 OS 级强隔离时，由用户在 **WSL2**（复用 Linux `bwrap`）或容器中运行。
   - **Windows 另需 Job Object 进程树清理**（见 3.8，已实现）：它属于基础进程生命周期管理而非 OS 沙箱，用于防止取消或异常退出后残留子进程并锁死工作区文件。
2. **忽略现有 GUI，纯做宿主协议与引擎补齐**
   - Mote 不绑定任何特定桌面壳（MyGo / Electron / Tauri / WebView），只提供稳定的版本化宿主接口。
3. **传输层共享核心状态机，避免 `rpc` 与 `httpapi` 能力分裂**
   - `internal/transport/httpapi` 已具备单调 `Seq`、持久化事件重放、`resync_required`、`draft` 快照与挂起交互追踪；`internal/transport/rpc` 目前仅是 12 个基础方法的薄壳。
   - 应将事件序列化/重放、运行态快照、挂起交互管理、能力协商、Diff/Rewind 预检下沉为共享层，同时服务 **`mote rpc`**（本地 sidecar 首选）和 **`mote serve`**（HTTP+SSE，多客户端/远程预留），彻底消灭外部源码 patch 模式。
4. **保持既有安全红线不降级**
   - 所有工具调用仍经过 `Engine.ExecuteToolGate`；`plan` 模式保持硬只读；`always_allow` 严格限定为 `session` 级 + 精确参数；密钥与凭证不落盘日志和审计。

---

## 1. Mote 现状盘点与差距总表

### 1.1 已有内核能力（直接复用，不要重造）

| 能力域 | 现有实现位置 |
| --- | --- |
| 会话重命名 / 加载 / 模式切换 / 用量汇总 | `internal/core/runtime/sessions.go:15-93` |
| 会话删除（含递归取消后台子 Agent 与清理资源） | `internal/core/runtime/runtime.go:143` |
| 模型切换 / 思考强度（Thinking Level）/ 重载 / 诊断 | `internal/core/runtime/models.go:18`、`internal/core/runtime/runtime.go:392-467` |
| 技能列表 / 后台子 Agent 查询、报告、插话、停止 | `internal/core/runtime/runtime.go:459`、`internal/core/runtime/agents.go:16-77` |
| 文件变更日志（Before-Image）与冲突检测 Rewind | `internal/core/engine/files.go:31-200` |
| 崩溃残缺分支工具结果修复（避免重放副作用） | `internal/core/engine/turn.go:55-82` |
| 持久化事件、TurnRun、Job 队列、Audit、Artifacts | `internal/store/sqlite.go:19-115` |
| HTTP+SSE/WS、内存 512 + SQLite 重放、`draft`、待决交互 | `internal/transport/httpapi/server.go:164-185`、`internal/core/sessionbus/bus.go:1-290` |
| 双向并发 JSON-RPC 2.0 over stdio | `internal/transport/rpc/rpc.go:92-276` |

### 1.2 面向 Desk 的差距清单

| # | 缺口 | 现状 | 对 Desk 的影响 | 优先级 | 复杂度 |
| --- | --- | --- | --- | --- | --- |
| G1 | **RPC 暴露面远窄于内核能力** | `internal/transport/rpc/rpc.go:160-275` 只有 12 个方法，`session.list` 硬编码上限 50；缺 `capabilities`、`models.list`、`session.state`、`rename`、`delete`、`mode`、`effort`、`usage` | 桌面端无法做能力协商、模型/模式/推理强度切换、重命名/删除会话、展示用量和运行态 | **P0** | **低** |
| G2 | **快照未落盘 After-Image，无 Diff / Rewind 预检** | `internal/core/engine/files.go:50-55` 对 `After` 只算了 hash 未调用 `PutBlob`；无只读 Rewind 预检接口 | 非 Git 工作区无法算精确文件 Diff；回退前无法告知用户受影响文件与外部修改冲突 | **P0** | **中** |
| G3 | **RPC 缺少事件 `Seq`、重连补齐与实时审计** | `rpc.go` 裸发无 `Seq` 事件、无重放、无挂起审批查询、未接入 `Auditor.OnEvent`；`httpapi/broker.go` 已有但未共享 | UI 断连/重载后可能丢事件或残留僵尸审批卡；宿主无法实时订阅审计流 | **P0** | **中** |
| G4 | **`ask_question` 仅支持单题纯文本** | `internal/protocol/protocol.go:259-269` 和 `internal/core/runtime/builtin_tools.go:82` 仅支持 `{question, options}` 与单字符串回传 | 无法支撑桌面端多选、自定义输入（Other）、多题表单与显式取消语义 | **P0** | **低** |
| G5 | **缺少会话全文检索（FTS5）** | `internal/store/sqlite.go` 无消息全文索引 | 桌面端会话列表无法按消息/思考内容快速检索 | **P0/P1** | **低~中** |
| G6 | **基线缺 Job Object 进程树清理 & 无 OS 沙箱时的默认策略不友好** | 基线 `internal/proc/proc_other.go:8-23` 仅杀单进程；`internal/sandbox/sandbox.go:123-133` 在 `require=true` 时于 Windows 直接拒绝所有受保护命令。当前已实现 Job Object，Windows 默认按应用层策略降级 | Windows 下取消/退出曾留孤儿进程并锁文件；原生 Windows 原生沙箱已明确不做 | 已解决（沙箱为非目标） | — |
| G7 | **缺少同会话 Follow-up 排队机制** | 目前仅有 `QueueSteer`（运行中插话），无“当前回合结束后自动续跑”的队列查询/编辑/清空能力 | 忙时无法连续排队多条消息并在 UI 管理队列 | **P1** | **中** |
| G8 | **扩展与子 Agent 控制面未暴露** | `skills.list`、`mcp.status/reload`、`plugins.list`、子 Agent `list/report/steer/stop`、`session.export` 均未暴露到 RPC/HTTP | 桌面端设置页、扩展面板与子 Agent 监控缺少官方接口 | **P1** | **低~中** |
| G9 | **`mote serve` 缺桌面宿主握手与端点对齐** | `internal/cli/cli.go:321-410` 无 `--port 0` 动态端口回报、`--print-ready` JSON 握手、父进程退出感知；且缺 G1/G2/G5 对应端点 | 若桌面端选择 HTTP+SSE 接入，启动探测脆弱且能力不齐 | **P1** | **低~中** |
| G10 | **多传输层审计落库路径不统一** | `internal/core/engine/gate.go:21-312` 仅部分返回路径记录审计，且直接记录完整 `args` | 异常/未知工具/拒绝路径审计口径不一致，且存在参数敏感信息暴露风险 | **P0** | **低** |

---

## 2. 平台与安全策略（Windows 与 Pi 对齐）

### 2.1 三平台执行边界

| 平台 | OS 沙箱 | 进程树清理 | 默认本地运行策略 | 强隔离建议 |
| --- | --- | --- | --- | --- |
| **macOS** | Seatbelt（`sandbox-exec`，保留） | Unix 进程组 `pgid`（已有） | `sandbox.mode=workspace-write`，`require=true` | 原生支持 |
| **Linux** | `bubblewrap` + `prlimit`（保留） | Unix 进程组 `pgid`（已有） | `sandbox.mode=workspace-write`，`require=true` | 原生支持 |
| **Windows** | **明确不做（非目标，`backend="none"`，与 Pi 对齐）** | **Job Object（已实现，仅进程清理）** | 本地按应用层策略运行，依靠策略引擎（`ask`/`auto`/`plan`/`yolo`）+ 工作区路径校验 + 环境白名单；`doctor` 与 `capabilities` 明确上报 `sandbox.backend="none"`、`sandbox.available=false` | **WSL2**（直接复用 Linux `bwrap`）或容器 |

### 2.2 为什么明确不做 Windows 原生 OS 沙箱

参考业界主流编码 Agent（Claude Code 原生 Windows 不提供 OS 沙箱，要求走 WSL2/Docker；Pi 全平台不内置 OS 沙箱；OpenAI Codex 放弃纯 AppContainer 改走受限令牌 + 专用本地账户 + 改写 NTFS ACL，但实战中仍频繁出现 `.git` 权限损坏与同用户软件异常）：

- macOS Seatbelt 与 Linux `bwrap` 都是**非特权、绑定进程生命周期、不改宿主机磁盘权限**的内核原语，启动零副作用；
- Windows 缺乏对等原语，强行落盘改写 ACL 或用 AppContainer 包装任意开发工具链（Git/Go/Node/Python/编译器）会引入极高维护成本与误伤风险；
- 因此 Mote 明确**不实现 Windows 原生 OS 沙箱，将其列为非目标，且不排期**；只补齐无副作用、确定性高的 **Job Object 进程树清理**，并在 `capabilities` / `doctor` 中如实声明平台隔离等级，避免给桌面端制造虚假安全感。

### 2.3 Windows 无沙箱时的默认策略

在 `internal/sandbox/sandbox.go:114-133` 中：
- 保留 `no_network=true` 时的硬拒绝（用户显式要求断网但平台不支持时必须 fail-closed）；
- 在 Windows 且 `runtime.GOOS == "windows"` 时，默认将 `sandbox.require` 的生效语义调整为**允许无 OS 沙箱降级并记录告警**（或提供显式配置区分，默认不把 Windows 本地常用命令一刀切封死），同时保证：
  - `mote doctor` 与 `capabilities` 明确返回 `sandbox.backend = "none"`, `sandbox.available = false`；
  - 保留全部应用层防护：`PolicyEngine`（`ask`/`auto`/`plan`/`yolo`）、复杂 Shell 命令审查、工作区路径/符号链接逃逸拦截、`Environment()` 白名单与敏感信息脱敏。

---

## 3. P0 接口与能力规格（Desk MVP 必须）

> 说明：以下契约以 `mote rpc`（JSON-RPC 2.0 over stdio）为主格式，同时要求在核心层沉淀共享数据结构与服务方法，方便 `mote serve` 复用。

### 3.1 能力协商与模型目录

#### 1) 扩展 `initialize` 并新增 `capabilities`

`initialize` / `capabilities` 返回稳定版本与真实运行时能力，桌面端据此裁剪 UI，避免硬编码：

```json
{
  "protocol_version": 1,
  "name": "mote",
  "version": "2.0.2",
  "workspace": "/abs/path/to/repo",
  "trusted_workspace": true,
  "provider": "deepseek",
  "model": "deepseek-chat",
  "thinking_level": "medium",
  "approval_mode": "ask",
  "sandbox": {
    "os": "darwin",
    "backend": "seatbelt",
    "available": true,
    "mode": "workspace-write"
  },
  "features": [
    "streaming",
    "thinking",
    "approvals",
    "ask.structured",
    "plan",
    "steer",
    "compact",
    "fork",
    "rewind",
    "rewind.preview",
    "diff.session",
    "sessions.search",
    "sessions.rename",
    "sessions.delete",
    "models.list",
    "usage",
    "audit.stream",
    "images",
    "mcp",
    "skills",
    "subagents"
  ],
  "limits": {
    "max_images": 4,
    "max_file_bytes": 8388608,
    "event_ring_size": 512,
    "event_persist_limit": 8192
  }
}
```

#### 2) 新增 `models.list`

返回当前已配置的 provider / model 列表（**严禁返回任何 API Key**）：

```json
{
  "active": {
    "provider": "deepseek",
    "model": "deepseek-chat",
    "thinking_level": "medium"
  },
  "providers": [
    {
      "id": "deepseek",
      "kind": "openai",
      "base_url": "https://api.deepseek.com/v1",
      "configured": true,
      "keyless": false,
      "default_model": "deepseek-chat",
      "models": [
        {
          "id": "deepseek-chat",
          "context_window": 128000,
          "thinking_levels": [],
          "prices_per_million": {
            "input": 0.27,
            "output": 1.1,
            "cache_read": 0.07,
            "cache_write": 0
          }
        }
      ]
    }
  ]
}
```

### 3.2 会话管理补全

在 `internal/transport/rpc/rpc.go` 补齐以下方法（底层复用 `Runtime` 与 `Store`）：

| 方法 | 参数 | 返回 | 说明 |
| --- | --- | --- | --- |
| `session.list` | `{limit?, include_subagents?}` | `{sessions: [...]}` | `limit=0` 返回全部，默认按 `updated_at DESC`；默认过滤子 Agent 会话（除非 `include_subagents=true`），不再硬编码 50 |
| `session.rename` | `{session_id, title}` | `{session}` | 复用 `Runtime.RenameSession`；标题去空校验 |
| `session.delete` | `{session_id}` | `{ok: true}` | 复用 `Runtime.DeleteSession`；运行中返回明确忙错误码；同步清理关联 blobs/events/artifacts |
| `session.mode` | `{session_id, mode}` | `{mode}` | 复用 `Runtime.SetSessionMode`（`ask\|auto\|plan\|yolo`） |
| `session.effort` | `{session_id, level}` | `{level}` | 复用 `Runtime.SetThinkingLevel` |
| `session.usage` | `{session_id}` | `{usage, turns}` | 复用 `Runtime.SessionUsage` |

### 3.3 运行态与挂起交互快照：`session.state`

允许在回合运行中并发调用 `session.state`，参数 `{session_id}`，返回：

```json
{
  "session_id": "sess-1",
  "busy": true,
  "active_turn_id": "turn-9",
  "last_seq": 142,
  "draft": "正在生成中的 assistant 文本草稿...",
  "provider": "deepseek",
  "model": "deepseek-chat",
  "thinking_level": "medium",
  "mode": "ask",
  "pending_approvals": [
    {
      "approval_id": "apr-1",
      "turn_id": "turn-9",
      "tool_name": "run_command",
      "risk_level": "exec",
      "summary": "Allow run_command (exec)?",
      "diff": "",
      "args": {"command": "go test ./..."}
    }
  ],
  "pending_asks": [
    {
      "ask_id": "ask-1",
      "turn_id": "turn-9",
      "questions": [...]
    }
  ],
  "latest_run": {
    "turn_id": "turn-9",
    "status": "running"
  }
}
```

### 3.4 统一事件流 `Seq`、重连补齐与实时审计

1. **下沉会话事件 Broker**：
   - 将 `internal/transport/httpapi/broker.go` 中的 `sessionBroker`（`Seq` 分配、512 内存 ring、SQLite `session_events` 持久化、重放、`resync_required`、`draft`、挂起审批/提问集合）提取至共享包（例如 `internal/core/sessionbus` 或 `internal/core/runtime`），供 `httpapi` 和 `rpc` 共用。
2. **RPC 事件带 `Seq` 与补拉接口**：
   - RPC 推送的每条 `event` 通知均携带会话内单调递增 `seq`。
   - 新增 `session.events`：`{session_id, from_seq}` → 返回 `{events: [...], last_seq, resync_required}`。宿主发现 `seq` 断层或 UI 重连时，先调用 `session.events(from_seq)`；若 `resync_required=true`，拉取 `session.history` + `session.state` 完成对齐。
3. **挂起交互清理与解析通知**：
   - 任何来源的交互完成（用户允许/拒绝/回答、取消、超时、EOF 断连）都统一发出 `approval_resolved` / `ask_resolved` 事件，防止前端残留僵尸卡；EOF 或取消时立刻 unblock 回调并按 fail-closed 处理。
4. **全路径统一审计 + 实时审计流**：
   - 修正 `internal/core/engine/gate.go:21-312`：将工具审计记录统一收口到 `defer`（覆盖正常完成、错误、未知工具、插件拦截、只读拒绝、审批拒绝等全部路径），并对工具参数仅记录脱敏摘要或 `argument_count`（避免大段文件内容/敏感参数灌入审计表）。
   - 在 RPC Server 启动时挂载 `Auditor.OnEvent` / `Auditor.OnError`，向客户端实时推送 `audit` 事件（不阻塞主流程）。

### 3.5 快照 After-Image、不依赖 Git 的 Diff 与 Rewind 预检

1. **持久化 `After` Blob**：
   - 修改 `internal/core/engine/files.go:50-55`：当 `change.After.Exists` 且 `len(change.After.Data) <= workspace.MaxFileBytes` 时，调用 `e.store.PutBlob(ctx, change.After.Data)` 持久化后像，不再只算 hash。
   - 会话删除时，补齐无引用 blob 的清理策略（GC 或按引用计数/定期 vacuum），避免 SQLite 无限膨胀。
2. **新增 `session.changes` 与 `session.diff`**：
   - `session.changes`：`{session_id, message_id?}` → 返回非 pending 的 `FileSnapshot` 列表（按时间序）。
   - `session.diff`：`{session_id, message_id?, max_preview_bytes?}` → 基于 `BeforeHash` / `AfterHash` 的 blob，使用 `internal/diff/diff.go` 直接生成 unified diff（**不依赖 Git**）：
     ```json
     {
       "files": [
         {
           "snapshot_id": "snap-1",
           "message_id": "msg-5",
           "path": "internal/foo.go",
           "status": "modified",
           "binary": false,
           "truncated": false,
           "additions": 12,
           "deletions": 4,
           "patch": "--- a/internal/foo.go\n+++ b/internal/foo.go\n..."
         }
       ]
     }
     ```
   - `status` 枚举：`added` / `modified` / `deleted`；检测到 NUL 字节标记 `binary: true` 跳过 diff；超过单文件预览上限（默认 256 KiB）标记 `truncated: true`。
3. **新增 `session.rewind_preview`**：
   - `{session_id, target_message_id}` → 只读复用 `Engine.Rewind` 的预检逻辑，**不修改磁盘与会话头**，返回：
     ```json
     {
       "can_rewind": false,
       "files": [
         {"path": "a.go", "action": "restore", "conflict": false},
         {"path": "b.go", "action": "delete", "conflict": true, "reason": "changed outside this turn"}
       ],
       "note": "Shell commands and external side effects cannot be reverted by session rewind."
     }
     ```

### 3.6 结构化提问升级（`ask_question`）

升级 `internal/protocol/protocol.go:259-269`、`internal/core/runtime/builtin_tools.go:82` 与 `rpc`/`httpapi` 映射：

- 工具入参向下兼容单题 `{question, options}`，新增：
  - `multiple`（bool）：是否多选；
  - `allow_other`（bool，默认 true）：是否允许自定义文本；
  - `questions`（可选数组）：支持单次提问携带多道结构化题目 `{id, header, question, options: [{label, description?}], multiple, allow_other}`。
- `AskResponse` 扩展为同时兼容旧字段 `answer`（字符串）与结构化 `answers`：
  ```json
  {
    "cancelled": false,
    "answer": "PostgreSQL",
    "answers": [
      {
        "id": "q1",
        "selected": ["PostgreSQL"],
        "custom_text": "",
        "cancelled": false
      }
    ]
  }
  ```
- 当用户取消、会话中断或连接断开时，必须返回 `cancelled: true` 并解除工具阻塞。

### 3.7 会话全文检索（FTS5）

在 `internal/store/sqlite.go` 中：
- 迁移新增 `messages_fts` 虚拟表：`USING fts5(content, thinking, content='messages', tokenize='trigram')`，并配置 `INSERT` / `DELETE` / `UPDATE` 触发器保持与 `messages` 表同事务同步，首次迁移执行一次 `rebuild`。
- 新增 `Store.SearchMessages(ctx, query, limit)`：
  - 查询长度 `>= 3` 个 rune 时走 FTS5 `MATCH`；
  - 查询长度 `< 3` 个 rune（如中文双字词、缩写）回退到工作区范围的原文子串匹配；
  - 返回按 `created_at DESC` 聚合的会话命中与高亮上下文片段（`session_id`、`message_id`、`snippet`、`created_at`）。
- RPC 暴露 `session.search`：`{query, limit?}`。

### 3.8 Windows 进程树清理（Job Object）

Job Object 只负责进程生命周期清理，不提供文件系统或网络隔离；Windows 原生 OS 沙箱是明确非目标，不做也不排期。

新增 `internal/proc/proc_windows.go`（配合 `//go:build windows`）：
- 创建带 `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` 的 Windows Job Object，将 `exec.Cmd` 启动的子进程加入该 Job；
- 在 `ConfigureGroup` / `KillGroup` 中关闭 Job 句柄或调用 `TerminateJobObject`，确保 `cmd.exe` / `powershell.exe` / `git` / `node` / `python` 及其所有孙子进程在取消、超时或父进程退出时一并终止，不残留文件锁；
- 覆盖 `internal/proc/proc_test.go` 的 Windows 进程树终止回归测试。

---

## 4. P1 / P2 能力规格

### 4.1 P1（团队高效 & 多形态桌面适配）

| # | 能力 | 规格概要 |
| --- | --- | --- |
| P1-1 | **同会话 Follow-up 排队** | 在引擎层区分 `steer`（当前轮下一 step 注入）与 `follow_up`（当前轮正常结束后自动启动下一轮）；提供 `turn.followup`、`queue.list`、`queue.remove`、`queue.clear` 与 `queue_update` 事件；SQLite 持久化队列，避免重启丢失 |
| P1-2 | **扩展与配置观测接口** | RPC/HTTP 暴露 `skills.list`（返回当前技能目录；按工作区禁用列表过滤未实现）、`mcp.status`、`mcp.reload`、`plugins.list` |
| P1-3 | **子 Agent 观测与控制面** | 复用 `internal/core/runtime/agents.go` 暴露 `agents.list`、`agents.report`、`agents.steer`、`agents.stop`；确保校验 `ParentSession` 与 `Workspace` 归属 |
| P1-4 | **会话导出** | 暴露 `session.export`（`format: "markdown" \| "json"`），经 `Redactor` 脱敏，默认只写工作区内或返回内容流 |
| P1-5 | **`mote serve` 桌面宿主对齐** | 若桌面端采用 HTTP+SSE 接入：1) 支持 `--port 0 --print-ready`（监听成功后向 stdout 输出单行 JSON `{type:"ready", protocol_version, version, url, workspace, pid}` 且后续 stdout 静默）；2) 支持 `--parent-pid` / `--exit-on-stdin-close` 防孤儿进程；3) 暴露第 3 节所有新增能力的对应 `/api/v1/...` 路由 |

### 4.2 P2（暂不阻塞 Desk MVP）

- ACP 同步补齐 `ask_question`、`session.diff`、`steer` 等扩展能力（面向外部编辑器）；
- 跨会话长期记忆检索接口；
- 远程多租户、RBAC、公网 TLS（明确不在本地桌面宿主范围）。

---

## 5. 核心技术难点与避坑清单

将 GUI 建设排除在仓库外，并把 Windows 原生 OS 沙箱列为非目标后，Mote 仓库内真正需要重点把控的难点收敛为 4 个：

1. **共享事件流与断线重连的一致性**
   - **风险**：把 `httpapi/broker.go` 下沉给 `rpc` 共用时，容易出现 `session.history`（DB 已落盘消息）+ `draft`（流式半截正文）+ `Seq` 事件流 + 挂起审批/提问四者边界错位，导致重复渲染或漏掉关键状态跃迁。
   - **对策**：规定明确的权威边界——`session.history` + `session.state` 必须在同一 broker 锁下捕获 `last_seq`、`draft` 与 `pending` 集合；客户端只应用 `seq > last_seq` 的增量事件；EOF/取消时保证所有 pending channel 立即解除阻塞并落盘 `resolved` 事件。
2. **After-Image Blob 存储膨胀与 Rewind 冲突透明化**
   - **风险**：每次文件修改都同时存 `Before` 与 `After` blob，大仓库高频编辑会导致 SQLite 膨胀；且 Shell 命令改文件不经过 `Journal`，Rewind 极易触发外部修改冲突。
   - **对策**：严格执行单文件上限（`workspace.MaxFileBytes`）与内容寻址去重（相同内容共享 SHA-256 blob）；删会话时做无引用 blob 清理；Rewind 前强制提供 `session.rewind_preview`，清晰列出冲突文件并明确标注 Shell 副作用不可撤销。
3. **Windows 策略调整不能削弱 macOS/Linux 边界**
   - **风险**：调整 Windows 无 OS 沙箱默认降级时，若条件写宽，可能意外放宽 Linux（容器无 user namespace）或 macOS 下的 `require=true` 守门。
   - **对策**：显式按 `runtime.GOOS == "windows"` 隔离降级逻辑，保留 `no_network=true` 强拒绝；用单元测试锁死三平台行为矩阵；Job Object 的进程终止基础回归在 Windows CI 运行（孙子进程与文件锁释放的专项验收未单独覆盖）。
4. **并发控制下的会话归属与生命周期不变量**
   - **风险**：新增 `session.delete`、`agents.steer/stop`、`follow_up` 后，容易破坏 `DeleteSession` 排空后台后代、共享根轮次费用预算与单会话并发互斥。
   - **对策**：所有新增传输层接口只做参数校验和协议翻译，一律复用 `Runtime` / `Engine` 已验证的锁顺序（如 `ReserveSession`、`reserveIdle`、`cancelDescendants`），严禁在传输层绕过 `Runtime` 直接操作 `Store` 或 `Engine` 内部 map。

---

## 6. 改动文件清单与实施顺序

### 6.1 主要改动文件

| 文件 | 改动内容 |
| --- | --- |
| `internal/core/sessionbus/`（新增）或 `internal/core/runtime/` | 从 `httpapi/broker.go` 下沉共享事件 Broker、挂起交互表、状态快照与能力构造 |
| `internal/transport/rpc/rpc.go` | 接入共享 Broker；补齐 `capabilities`、`models.list`、`session.state/events/rename/delete/mode/effort/usage/search/changes/diff/rewind_preview`、实时 `audit` 事件与多选 `ask` |
| `internal/transport/httpapi/server.go` / `sessions.go` / `broker.go` | 复用下沉后的共享 Broker；按需补齐对等 HTTP 路由 |
| `internal/core/engine/files.go` | `Journal` 持久化 `After` blob；新增只读 `PreviewRewind` |
| `internal/core/engine/gate.go` | `defer` 统一全路径工具审计记录，参数改脱敏摘要/`argument_count` |
| `internal/protocol/protocol.go` & `internal/core/runtime/runtime.go` | 扩展 `AskRequest`/`AskResponse` 与 `ask_question` 工具支持多选、自定义文本、多题与取消 |
| `internal/store/sqlite.go` & `internal/store/store.go` | 增加 `messages_fts`（FTS5 trigram）迁移、`SearchMessages` 与删会话时的孤立 blob 清理 |
| `internal/proc/proc_windows.go`（新增）& `internal/proc/proc_other.go` | Windows Job Object 进程树管理 |
| `internal/sandbox/sandbox.go` | 明确 Windows 无 OS 沙箱对齐 Pi 策略（不破坏 macOS/Linux `require=true` 与 `no_network=true`） |
| `internal/cli/cli.go` | （P1）`serve` 增加 `--port 0` 动态端口回报、`--print-ready`、`--parent-pid` |

### 6.2 建议执行顺序

- **Phase 1（P0 基础契约与平台，约 3–5 天）**
  1. `capabilities`、`models.list`、`session.list/rename/delete/mode/effort/usage`。
  2. `ask_question` 结构化多选/取消升级。
  3. `gate.go` 全路径审计统一与参数脱敏。
  4. Windows Job Object（`proc_windows.go`）+ Windows 无 OS 沙箱默认降级与 `doctor` 状态对齐。
- **Phase 2（P0 可靠性与 Diff/搜索，约 5–7 天）**
  1. `files.go` 持久化 `After` blob + `session.changes` / `session.diff` / `session.rewind_preview` + blob 清理。
  2. 下沉 `sessionBroker`，补齐 RPC 事件 `Seq`、`session.state`、`session.events` 重放与实时 `audit` 推送。
  3. `sqlite.go` FTS5 trigram 迁移与 `session.search`（含短词降级）。
- **Phase 3（P1 进阶与 `serve` 对齐，按需推进）**
  1. 同会话 `follow_up` 队列与 `queue_update`。
  2. `skills.list` / `mcp.status/reload` / `plugins.list` / `agents.*` / `session.export`。
  3. `mote serve` `--print-ready` 与端点对齐。

---

## 7. 验收标准（DoD）

### 7.1 必须覆盖的测试项

1. **能力与模型**：`capabilities` 返回值与实际支持的方法、真实平台沙箱状态一致；`models.list` 不含任何明文 API Key。
2. **会话管理**：`session.list` 超过 50 条正常返回且默认排除子 Agent；`rename`/`mode`/`effort`/`usage` 可通过接口读取并持久化，运行中 `delete` 拒绝，空闲 `delete` 清理关联记录与孤立 blob。模型、推理强度、计划草稿、禁用工具和子代理授权范围按会话隔离并在重启后恢复。
3. **事件与重连**：RPC 事件 `seq` 严格递增；`session.state` 运行中并发可读并返回 `draft` 与挂起审批/提问；`session.events(from_seq)` 正常补齐，超出历史窗口返回 `resync_required`；EOF/取消立刻释放挂起审批与提问并发送 `resolved` 事件。
4. **Diff 与 Rewind 预检**：无 `.git` 的临时工作区执行编辑工具后，`session.diff` 返回精确 unified diff 与增删行数；二进制与超大文件正确标记不崩溃；外部改动文件后 `session.rewind_preview` 准确标出冲突且不改磁盘。
5. **结构化提问**：单选、多选、`allow_other` 自定义输入、多题表单与取消路径均有回归测试，且向下兼容旧单字符串格式。
6. **全文搜索**：英文/中文长词走 FTS5、1–2 字符短词走降级匹配，更新/删除消息后索引一致，严格隔离当前 `workspace`。
7. **审计一致性**：正常、错误、未知工具、插件拒绝、只读拒绝、用户拒绝路径均写入审计并实时推送事件，审计中不包含敏感参数原文。
8. **Windows 验收**：Windows CI 验证缺失 OS 后端时的默认降级与 `no_network=true` 拒绝，以及进程终止基础回归；macOS/Linux 原生沙箱回归保持通过。Windows 原生沙箱明确不做（非目标）；Job Object 仅用于进程清理，不等同于沙箱。

### 7.2 回归命令

```sh
go test ./...
go test -race ./...
go vet ./...
```
