# Goru GUI 客户端内核演进 Plan & TODO

> 目标场景：**桌面 GUI 客户端内核（日常办公 + 写代码）**  
> 基准版本：`goru v2.0.0`（纯 Go，`CGO_ENABLED=0`）

---

## 一、现状核查（避免重复造轮子）

在开始补齐之前，先对照当前代码库核实“常见对比观点”中的真实状态：

| 能力模块 | 常见误判 | 当前代码库真实状态 | 真正缺口 |
| :--- | :--- | :--- | :--- |
| **双向控制与长驻服务** | “只有单次 `exec --json`，无服务端，全在 `internal/`” | **已具备**：`goru serve`（HTTP + SSE + `Last-Event-ID` + WebSocket + `/steer` + `/cancel` + `/approvals` + `/asks`）、`goru rpc`（stdio 双向 JSON-RPC 2.0）、`pkg/goru` Go SDK、`sdk/python` | 缺少显式 Follow-up 消息队列、断线后待审批状态恢复接口、持久化事件回放与桌面端 Origin 校验；`pkg/goru` 暴露方法不全 |
| **OS 沙箱与脱敏** | “无 OS 沙箱” | **macOS / Linux 已具备**：`internal/sandbox` 支持 Seatbelt (`sandbox-exec`) 与 `bwrap`（`workspace-write`/`read-only`/`--no-net`）；`internal/security/redact.go` 已支持实时凭据脱敏 | **Windows 沙箱后端为空**（`Backend: "none"`），而办公用户大量在 Windows |
| **文件快照与回滚** | “不支持文件快照回滚” | **基础版已具备**：SQLite 内容寻址 blob + 原子替换 `Engine.Rewind`，已接入 HTTP `/rewind` 与 RPC `session.rewind` | ① 单个文件上限仅 **8MB**（办公 PPT/PDF/Excel 易超限）；② 仅覆盖内置文件工具，未覆盖 `run_command` 改文件；③ 缺少 GUI 所需的“快照列表 / Diff 预览 / 仅回滚文件不回滚对话”接口 |
| **MCP OAuth 与延迟发现** | “无 OAuth，无延迟发现” | **延迟发现已具备**（`cfg.Deferred` + `tool_search`）；**OAuth 确实完全缺失**（仅支持静态 `Headers`） | **最大真缺口**：缺少 MCP OAuth 2.1 + PKCE + 动态客户端注册（RFC 7591）+ Token 刷新与 GUI 授权流 |
| **预算与结构化输出** | “不支持 `--max-cost` / `--max-turns` / `--timeout` / Schema 校验” | **引擎层已有配置项**（`AgentConfig.MaxTurns / TurnTimeoutSec / MaxCostUSD`）与费用估算 | ① CLI 与 HTTP/RPC 单轮请求未暴露覆盖参数；② `--output-schema` 仅做 `json.Unmarshal` 语法检查，**未做真正的 JSON Schema 校验**；③ 缺少会话级累计费用熔断 |

---

## 二、实施路线图（按优先级）

### P0-1：MCP OAuth 2.1 完整认证流（最大真缺口）

> 目的：让办公场景可以直接接入 Gmail、日历、Notion、Linear、飞书/云文档等远程 Streamable HTTP MCP 服务。

- [ ] **配置与凭据存储扩展**（`internal/config/config.go`, `internal/config/credentials.go`）
  - [ ] 在 `MCPServerConfig` 中新增 `OAuth` 配置块（`enabled`、`client_id`、`client_secret`、`scopes`、`redirect_uri`、`auth_url`、`token_url`，支持留空走自动发现）。
  - [ ] 在 `~/.config/goru/credentials.json`（`0600` 权限）中增加 `mcp_oauth_tokens` 分区，按 server name 存储 `access_token`、`refresh_token`、`expires_at`、`client_id`、`client_secret`。
- [ ] **OAuth 发现与动态注册实现**（新增 `internal/mcp/oauth.go`）
  - [ ] 支持 Protected Resource Metadata 发现（`/.well-known/oauth-protected-resource` 与 `/.well-known/oauth-authorization-server`）。
  - [ ] 支持 RFC 7591 动态客户端注册（Dynamic Client Registration, DCR）。
  - [ ] 实现 OAuth 2.1 Authorization Code + **PKCE (S256)** 流程（复用已引入的 `golang.org/x/oauth2`）。
  - [ ] 实现本地临时 loopback 回调监听（`127.0.0.1:<ephemeral-port>/callback`）并生成 `state` 防 CSRF。
- [ ] **HTTP Transport 自动鉴权与刷新**（`internal/mcp/manager.go`）
  - [ ] 实现 `oauthRoundTripper`：请求前自动注入 `Bearer <access_token>`；过期前或收到 `401 Unauthorized` 时自动使用 `refresh_token` 刷新并原子写回凭据文件。
  - [ ] 刷新失败或未登录时，将 server 状态标记为 `auth_required` 并暴露 `auth_url`，而不是直接静默报错。
- [ ] **CLI / HTTP / RPC 授权触发接口**
  - [ ] CLI：新增 `goru mcp login <server>` / `goru mcp logout <server>`。
  - [ ] HTTP API：新增 `POST /api/v1/mcp/{name}/auth/start`（返回授权 URL 给 GUI 拉起系统浏览器）与 `GET /api/v1/mcp/status`（返回各 server 连接与 OAuth 状态）。
  - [ ] 单元测试：Mock OAuth Discovery + DCR + Token Refresh + 401 重试全流程。

---

### P0-2：办公级文件快照与回滚增强

> 目的：解决日常办公中大文件（PPT/PDF/Excel/图片）与脚本工具修改文件后的“一键安全后悔药”。

- [ ] **突破 8MB 限制，改为内容寻址外置文件存储（CAS）**（`internal/store/`, `internal/core/engine/engine.go`）
  - [ ] 将大文件快照（如 `> 512KB`）改为流式 SHA-256 写入 `~/.local/share/goru/blobs/<aa>/<bb>/<sha256>`，SQLite 仅存元数据与引用，支持可配置单文件上限（默认提升至 `100MB`）与总容量配额（如 `2GB` LRU 清理）。
  - [ ] 保留文件权限位（`os.FileMode`）记录，回滚时恢复原权限而非硬编码 `0o644`。
- [ ] **增强 Rewind 能力与 GUI 预览接口**（`internal/core/engine/engine.go`, `internal/transport/httpapi/server.go`, `internal/transport/rpc/rpc.go`）
  - [ ] 新增 `ListCheckpoints(sessionID)`：按消息/轮次汇总受影响文件列表、变更类型（新增/修改/删除）与大小。
  - [ ] 新增 `PreviewRewind(sessionID, targetMsgID)`：返回将要恢复/删除的文件清单及文本文件 Unified Diff。
  - [ ] 扩展 `Rewind` 选项：支持 `files_only`（仅恢复文件不回退对话历史）、`paths`（单文件/部分文件选择性回滚）。
  - [ ] 在 HTTP API 新增 `GET /api/v1/sessions/{id}/checkpoints`、`POST /api/v1/sessions/{id}/rewind/preview`，并扩展 `POST /rewind` 参数。
- [ ] **覆盖 Shell/脚本修改文件的安全兜底**（`internal/tools/coding/shell.go`）
  - [ ] 对高风险写操作命令，支持在执行前对工作区已跟踪/目标路径做轻量 stat 变更扫描，或提供显式 `snapshot_before_exec` 钩子（可配置开启，避免大仓库拖慢）。

---

### P0-3：预算熔断与真正的 JSON Schema 结构化输出校验

> 目的：防止面向普通用户的 GUI 出现死循环、意外高额账单，以及支持结构化办公表单/数据提取。

- [ ] **CLI 与 API 透传预算覆盖参数**（`internal/cli/cli.go`, `internal/core/engine/engine.go`, `internal/transport/httpapi/server.go`, `internal/transport/rpc/rpc.go`）
  - [ ] 在 `commonFlags` / `runHeadless` 新增 `--max-cost`、`--max-turns`、`--timeout`。
  - [ ] 在 `engine.TurnInput` 新增 `MaxCostUSD`、`TimeoutSec` 字段，并透传到 `POST /api/v1/sessions/{id}/prompt` 和 RPC `turn.run`。
- [ ] **会话级预算与熔断预警**（`internal/core/engine/engine.go`, `internal/store/`）
  - [ ] 累计并持久化每个 Session 的 `total_cost_usd` 与 `total_tokens`，支持配置“单轮上限 + 单会话上限”。
  - [ ] 当消耗达到阈值（如 80%）时发送 `budget_warning` 事件，触及上限时发送结构化 `budget_exceeded` 事件（含原因与当前花费），便于 GUI 弹窗提示用户选择“继续追加预算”或“停止”。
- [ ] **真正的 JSON Schema 校验与自愈重试**（`internal/transport/headless/headless.go`, `internal/core/engine/engine.go`）
  - [ ] 利用 `go.mod` 中已有的 `github.com/google/jsonschema-go`（或标准 JSON Schema 校验器）替换当前的纯 `json.Unmarshal` 检查。
  - [ ] 将 `OutputSchema` 下沉到 `engine.TurnInput`，使 HTTP/RPC/Go SDK 均可使用结构化输出；校验失败时支持自动将校验错误反馈给模型进行有限次（默认 1~2 次）修正重试。

---

### P1-1：长驻服务与双向控制协议加固（面向桌面 GUI）

> 目的：让 Electron / Tauri / Wails 等桌面壳可以稳定、低耦合地连接 `goru serve` 或 `goru rpc`。

- [ ] **区分 `steer`（立即插话）与 `queue`（排队等待）**（`internal/core/engine/engine.go`, `internal/transport/httpapi/server.go`, `internal/transport/rpc/rpc.go`）
  - [ ] 当会话正在执行时，允许前端提交排队消息（`POST /api/v1/sessions/{id}/queue` 或 `prompt` 带 `mode: "queue" | "steer"`），当前 turn 结束后自动按 FIFO 顺序拉起下一条，并支持查看/取消队列中的消息。
- [ ] **断线重连与待审批状态恢复**（`internal/transport/httpapi/server.go`）
  - [ ] 新增 `GET /api/v1/sessions/{id}/state`（返回 `busy`、当前 `pending_approvals`、`pending_asks`、`queued_prompts`、`last_seq`），GUI 窗口刷新或 WebView 重连后可立即还原审批弹窗。
  - [ ] 支持将近期会话事件持久化到 SQLite（或可配置 ring buffer 大小），避免服务短暂重启后 `Last-Event-ID` 全部触发全量 `resync_required`。
- [ ] **本地服务安全加固**（`internal/transport/httpapi/server.go`）
  - [ ] 移除 WebSocket 无条件 `InsecureSkipVerify: true`，改为可配置 `allowed_origins`（默认允许 `127.0.0.1` / `localhost` / `tauri://localhost` / `app://`）。
  - [ ] 支持 `--port 0` 随机端口启动，并以 JSON 行打印实际监听地址与一次性 Token，方便桌面壳作为 sidecar 启动握手。

---

### P1-2：Windows 进程隔离与办公目录保护

> 目的：补齐纯 Go 单文件在 Windows 办公场景下的安全底线。

- [ ] **Windows 进程树管理与资源限制**（`internal/proc/proc_windows.go`）
  - [ ] 使用 Windows **Job Objects**（通过 `golang.org/x/sys/windows`，保持零 CGO）绑定子进程，确保 `Cancel` / 超时 / 父进程退出时彻底清理整个子进程树（防止孤儿进程锁死 Word/Excel 文件）。
- [ ] **Windows 沙箱后端**（`internal/sandbox/sandbox_windows.go`）
  - [ ] 实现基础的 Windows 受限令牌（Restricted Token / Low Integrity Level）或 AppContainer 执行器，限制子进程对用户敏感目录（`~/.ssh`、`%APPDATA%` 凭据等）的写入与读取。
  - [ ] 在 `goru doctor` 中准确报告 Windows 沙箱降级/可用状态。

---

### P1-3：公开 Go SDK (`pkg/goru`) 补全

> 目的：若 GUI 采用 Go（如 Wails）构建，可直接进程内嵌入而无需起子进程。

- [ ] 在 `pkg/goru/sdk.go` 补充暴露：
  - [ ] `EnsureSession` / `ListSessions` / `ListMessages`
  - [ ] `Rewind` / `PreviewRewind` / `Fork` / `Compact`
  - [ ] `AskHook` 与 `TurnOptions`（`MaxTurns`、`MaxCostUSD`、`TimeoutSec`、`OutputSchema`、`Images`）
  - [ ] `Doctor()` 与 `MCPStatus()`

---

### P2：办公体验与可观测性打磨

- [ ] **多模态与办公附件输入统一**：在 HTTP `/prompt` 与 RPC `turn.run` 中透传 `Images`（`engine.TurnInput.Images` 已有，传输层暂未接出），便于 GUI 粘贴截图或拖拽文件。
- [ ] **权限规则管理 API**：新增 `GET/POST /api/v1/permissions/rules`，让 GUI 设置页可以直接管理“允许目录 / 禁止目录 / 总是允许的工具”。
- [ ] **上下文与费用遥测**：在 `TurnTrace` 和流式事件中增加上下文窗口占用比例（`context_used_pct`），便于 GUI 展示进度条和触发手动压缩。

---

## 三、建议执行顺序与里程碑

1. **Milestone 1（核心能力补齐）**：完成 `P0-1`（MCP OAuth） + `P0-3`（预算参数透传与真 JSON Schema 校验）
2. **Milestone 2（办公回滚与稳定连接）**：完成 `P0-2`（大文件 CAS 快照与 Rewind 预览） + `P1-1`（Queue 排队、Pending 状态恢复与 Sidecar 握手）
3. **Milestone 3（Windows 办公与 SDK 收口）**：完成 `P1-2`（Windows Job Object / 沙箱） + `P1-3`（`pkg/goru` 补全） + `P2`

## 四、通用验收标准

- 所有改动保持 `CGO_ENABLED=0`，且 `go test ./...` 与 `scripts/build-windows.ps1`（交叉编译 `GOOS=windows GOARCH=amd64`）全绿。
- 每个新增 HTTP/RPC 接口均有对应的集成测试（含并发、断线重连、取消与超时场景）。
- 不破坏现有 TUI、Headless、ACP 与 Python SDK 兼容性。
