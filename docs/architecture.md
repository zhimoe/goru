# Mote 双模 Agent 架构与能力清单

面向两个工作场景。Coding 用户要能读仓库、局部修改、运行验证、查看差异并回退。Cloud Web 用户要能上传业务材料、调研、分析、生成可验证的文档，在断线后取回结果。两者共享执行循环、模型、审批、追踪与会话。`mote serve` 的部署边界为**一个实例、一个受信任工作区**；多租户控制面由独立[网关](gateway.md)承担，每个工作区调度独立 worker。

## 实际架构

| 层 | 位置 | 职责 |
|---|---|---|
| 入口 | cmd/mote、cmd/mote-server、internal/cli、internal/transport | TUI、headless、ACP、JSON-RPC、HTTP、SSE、同源 WebSocket 和嵌入式 Web Terminal |
| 嵌入 | pkg/mote、sdk/python | Go SDK、Python 同步与异步 HTTP 客户端、子进程 RPC 客户端 |
| 组装 | internal/core/runtime | 解析配置、装配工具和扩展、管理模型与子 Agent |
| 执行 | internal/core/engine、internal/llm | 多步调用、策略判断、审批、上下文、追踪与回退 |
| 能力 | internal/tools、internal/mcp、internal/plugins、internal/skills | 本地工具、远程工具、MoeJS 扩展、按需技能 |
| 边界与存储 | internal/security、internal/sandbox、internal/store | 工作区信任、子进程沙箱、审计、内存或 SQLite |
| 平台控制面（可选） | platform/gateway、cmd/mote-gateway | 独立多租户网关：登录/RBAC、会话归属、配额、SSE/审批代理、本地对象存储与签名 URL、每工作区 Docker 容器/卷运行器 |

编译基线见 [go.mod](../go.mod)。[事件与数据结构](../internal/protocol/protocol.go)定义 Go 契约。一次常规轮次由 `turn_start` 开始，可发出 `text_delta`、`approval_required`、`approval_resolved`、`tool_call_start`、`tool_call_result` 和 `usage`，以 `done` 结束。工具风险为 `read`、`write` 和 `exec`。HTTP/SSE/WS 与 JSON-RPC 传输层为会话分配递增的 seq 并支持持久化事件重放；TUI、headless 和 ACP 直接消费引擎事件，不提供同等的会话内重放。下例是序列化后的文本增量。

```json
{"seq":7,"id":"event-7","session_id":"s1","turn_id":"t1","timestamp":"2026-12-12T00:00:00Z","type":"text_delta","payload":{"text":"报告已生成"}}
```

[Web 接口与部署说明](web-api.md#会话与轮次)列出了查询、取消及重连契约。异步请求使用 wait=false。重启后可查已保存的状态，未写入终态的任务显示 interrupted。实时 `audit` 事件目前由 JSON-RPC 推送；HTTP/Web 通过 `GET /api/v1/audit` 查询审计记录。

## 一轮请求如何执行

1. CLI、TUI、编辑器或 Web 将输入绑定到工作区和会话。HTTP 客户端可在会话忙时选择插话、排队或拒绝。
2. 运行时组装模型、工具和权限。引擎循环处理模型输出，在工具执行前检查策略和审批。只读调用可并行，写操作顺序执行。
3. 内置文件工具记录快照。独立工作树中的修改先由父会话审查，合并后才进入父会话的回退记录。外部命令和 MCP 的副作用需要单独核对。
4. Web 客户端按会话游标接收事件。断线后可续传并查询当前状态。任务已开始但进程中断时，先核对已执行的操作，再决定是否重试。

## 当前能力

| 领域 | 当前可用 |
|---|---|
| Coding | 读写、搜索、Git、多文件补丁、按文件或代码块撤销、带冲突检测的回退。内置编辑每个文件限 8 MiB |
| 命令 | 前台输出事件、后台交互管道、Unix PTY、分页日志、超时和退出状态 |
| 调度 | 异步执行、同会话 FIFO 队列、幂等键、持久化重放、未领取任务恢复 |
| 隔离 | 本地文件工具、macOS/Linux 默认要求 OS 子进程沙箱、Windows 明确不提供原生沙箱、[子代理工作树审查与合并](tui-commands.md#后台代理协作)、外部域名 allow/deny 与不可信输出后的执行/出口审批 |
| 办公 | 网页搜索、抓取、外部 agent-browser（会话隔离、截图/下载产物交付）、[CSV、XLSX、PDF 分析](../examples/office/analysis.md)、可选[办公生成 MCP](../examples/office/server.py) 生成 DOCX、PPTX、PNG 图表和带公式图表的 XLSX 月结报告 |
| Web | 会话、审批、纠偏、重连、可选文件栏、上传、挂载文件注册、文本预览、按 ID 下载不可变产物；独立网关提供多租户/角色、签名直传下载、产物归档与 Docker 工作区隔离 |
| 内核 | 多步循环、取消、Steer、自动压缩后保留当前任务、最近一次纠偏及最近一组工具结果，子 Agent、审批 |
| 扩展 | SKILL.md、资源读取、MCP 延迟工具与远程 OAuth 2.1（按工作区保存凭据、PKCE、续期与撤销）、JS/TS 工具与钩子、插件冲突检测及重载失败保留旧版 |

## 验证范围

[本地 SDK 回归](../sdk/python/tests/test_http.py)验证并发轮次、审批、取消、文件上传及重启下载。[引擎回归](../internal/core/engine/engine_test.go)以确定性模型连续执行 30 次工具调用，跨多次压缩验证任务、调用 ID 和结果。[工作树测试](../internal/core/runtime/worktree_test.go)覆盖父目录未提交修改与并行合并冲突。[网关回归](../platform/gateway/gateway_test.go)用假 worker 覆盖跨租户/跨账号拒绝、RBAC、配额、SSE/审批与签名对象流程；[运行器测试](../platform/gateway/runner_test.go)验证容器隔离参数与快照命令。真实容器的端到端、出口网络策略、对象存储后端与压力测试仍待验收。

## 开发约定

每批 Go 修改执行 `go build ./...`、`go vet ./...`、`go test ./...`、`go test -race ./...` 和 [CI](../.github/workflows/ci.yml) 的格式、Lint 与相关 SDK 检查。变更公开契约时核对所有客户端。优先补能捕获业务失败的测试。完成项附真实证据，保持未验收事项可见。

历史验收见[工程记录](engineering-history.md)，开放工程问题见 [开发路线图](runtime-roadmap.md)。
