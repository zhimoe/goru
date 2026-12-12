# Goru 双模 Agent 架构与能力清单

面向两个工作场景。Coding 用户要能读仓库、局部修改、运行验证、查看差异并回退。Cloud Web 用户要能上传业务材料、调研、分析、生成可验证的文档，在断线后取回结果。两者共享执行循环、模型、审批、追踪与会话。当前服务部署边界为**一个实例、一个受信任工作区**。场景名称描述产品目标，当前无独立的租户或模式隔离保证。

## 实际架构

| 层 | 位置 | 职责 |
|---|---|---|
| 入口 | cmd/goru、cmd/goru-server、internal/cli、internal/transport | TUI、headless、ACP、JSON-RPC、HTTP、SSE、同源 WebSocket 和嵌入式 Web Terminal |
| 嵌入 | pkg/goru、sdk/python | Go SDK、HTTP 或子进程 Python 客户端 |
| 组装 | internal/core/runtime | 解析配置、装配工具和扩展、管理模型与子 Agent |
| 执行 | internal/core/engine、internal/llm | 多步调用、策略判断、审批、上下文、追踪与回退 |
| 能力 | internal/tools、internal/mcp、internal/plugins、internal/skills | 本地工具、远程工具、MoeJS 扩展、按需技能 |
| 边界与存储 | internal/security、internal/sandbox、internal/store | 工作区信任、子进程沙箱、审计、内存或 SQLite |

编译基线见 [go.mod](go.mod)。[事件与数据结构](internal/protocol/protocol.go)定义 Go 契约。一次常规轮次由 `turn_start` 开始，可发出 `text_delta`、`approval_required`、`approval_resolved`、`tool_call_start`、`tool_call_result` 和 `usage`，以 `done` 结束。工具风险为 `read`、`write` 和 `exec`。Web 传输层为会话分配递增的 seq。下例是序列化后的文本增量。

```json
{"seq":7,"id":"event-7","session_id":"s1","turn_id":"t1","timestamp":"2026-12-12T00:00:00Z","type":"text_delta","payload":{"text":"报告已生成"}}
```

[Web 接口与部署说明](docs/runtime-roadmap.md#web-运行时首批交付)列出了查询、取消及重连契约。异步请求使用 wait=false。重启后可查已保存的状态，未写入终态的任务显示 interrupted。

## 当前能力与验收目标

| 领域 | 当前可用 | 后续验收 |
|---|---|---|
| Coding | read_file、edit_file、write_file、glob、grep、Git、命令、8 MiB 文件限制和带冲突检测的回退 | AST 搜索、一致的忽略规则、独立 worktree、特性分支、项目验证失败后修复重跑 |
| 命令 | 执行超时、有界输出、后台任务 | stdout/stderr 进度、可取回的完整日志、结构化退出状态 |
| 调度 | Web 异步执行、进程内重放、审批与提问恢复 | 幂等队列、持久化重放、跨重启恢复和成本限制 |
| 隔离 | 本地文件工具、可选 OS 子进程沙箱 | 统一文件与命令执行接口、独立工作区 Worker、容器资源和网络配额 |
| 办公 | 网页搜索、抓取、外部 agent-browser、可选 [CSV 月结插件](examples/office/server.py) 生成带图表的 XLSX 和标注来源的 DOCX | 通用 Python 分析与图表，DOCX/XLSX/PPTX/PDF 读写、公式重算、来源核对和视觉检查 |
| Web | 会话、审批、纠偏、重连、可选文件栏、上传、文本预览、按 ID 下载不可变产物 | 版本关联与比较、富文本/图表/Diff 预览 |
| 内核 | 多步循环、取消、Steer、自动压缩后保留当前任务、最近一次纠偏及最近一组工具结果，子 Agent、审批 | 可重试快照、高风险操作可追踪 |
| 扩展 | SKILL.md、资源读取、MCP 延迟工具、JS/TS 工具与钩子、插件冲突检测及重载失败保留旧版 | 按任务挂载能力集，扩展命名空间、版本、权限、失败恢复与安装管理 |

## 增量交付和实战门槛

1. 统一工作区、回退、轮次终态和协议边界。本地用户能读代码、做局部修改、运行测试并核对实际 diff。
2. 打通 Web 文件与产物链路。上传 Excel、CSV 或 PDF，补充可追溯资料并生成带图表的 Markdown 或 DOCX 报告。刷新后能查看状态并下载正确文件。
3. 验证至少 30 步长任务、上下文压缩、子任务隔离、审批接受与拒绝。对拒绝路径核验磁盘无变更。
4. Coding 修复与 Cloud 办公调研各至少三个端到端任务。Goru、Pi、Niya 使用相同任务输入，区分模型决策和工具执行证据，按测试、产物内容及插件调用判定成功。

[实测记录](docs/cli-fieldtest.md)包含三款 CLI 的 27 次独立运行。Web 另测了 CSV 上传、异步计算、MCP 生成 Office 文件、重启和下载。[引擎回归](internal/core/engine/engine_test.go)以确定性模型连续执行 30 次工具调用，跨多次压缩验证任务、调用 ID 和结果。真实模型长任务、子任务隔离和多租户部署仍待验收。

## 开发约定

每批 Go 修改执行 `go build ./...`、`go vet ./...`、`go test ./...`、`go test -race ./...` 和 [CI](.github/workflows/ci.yml) 的格式、Lint 与相关 SDK 检查。变更公开契约时核对所有客户端。优先补能捕获业务失败的测试。完成项附真实证据，保持未验收事项可见。

[早期技术选型草案](docs/history/双模方案-原始草案.txt)仅供追溯原始需求，已由本清单替代。
