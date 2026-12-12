# Goru 工程 TODO

## 本轮验收

基线为 `c075e8b`，环境为 macOS arm64、Go 1.27.5。以下按原编号记录复现与修复，环境验收另列。历史审计可用 `git show 0065d3a:全盘工程化审计.md` 和 `git show fa14ad9:工程审计.md` 查阅。产品边界见[项目目标与架构](docs/项目目标与架构.md)，配置与 HTTP 契约见[运行时路线图](docs/runtime-roadmap.md)。

### 可重复的验证

| 基线观察 | 修复后断言 | 回归入口 |
|---|---|---|
| 工具内取消后只剩两条消息，重复成功调用耗尽步数，图片估算为零 | 批次结果配对，残缺分支补错误结果，无进展停止，图片计入预算 | [引擎测试](internal/core/engine/engine_test.go) |
| 允许前缀覆盖后台、重定向和进程替换，分开的危险参数和解释器被自动允许 | 复杂命令及未知可执行程序进入审批 | [策略测试](internal/security/security_test.go) |
| 外部 cwd 可用，子进程读到哨兵令牌，选 a 却提交了 a、b、c | 拒绝越界，过滤环境，仅提交 a，后台作业校验归属 | [命令和 Git](internal/tools/coding/boundary_test.go) |
| 浏览器替身收到越界路径，返回 400000 字节 | 拒绝路径，限制输出，未配置出口隔离时阻止联网操作 | [浏览器替身](internal/tools/browser/boundary_test.go) |
| 多词搜索失败、激活影响共享目录、重名覆盖、预览 UTF-8 损坏 | 搜索结果只进入本轮，拒绝覆盖，预览合法 | [工具目录](internal/tools/boundary_test.go) |
| 子任务的 5 美元未计入父级，限制工具仍能写文件，计划事件缺轮次 | 汇总成本、执行白名单、验证模型和步数、关联嵌套事件 | [运行时](internal/core/runtime/runtime_test.go)、[委派与脚本](internal/core/runtime/contracts_test.go) |
| 4 MiB 请求返回 201，同键两次执行，回复未送达仍成功，重建后 520 条事件无法重放，删除返回 404 | 413、单次执行、409、重放完整、204，重开 SQLite 后恢复未领取任务 | [HTTP、WebSocket 和重启](internal/transport/httpapi/server_test.go) |
| MCP 图片成为 JSON 字符串，重载失败删除旧工具 | 图片走附件，失败保留旧目录 | [MCP](internal/mcp/manager_test.go) |
| 模拟上游收到旧参数，缓存和签名缺失，Schema 不可见且无重试 | 校验请求、流式签名、成本和一次纠错，标准输出仅含合规答案 | [模型](internal/llm/contract_test.go)、[CLI](internal/cli/schema_retry_test.go) |
| 第二条审批覆盖第一条，RPC 与 ACP 等待审批时关闭输入未退出 | 先进先出，EOF 释放回调 | [TUI](internal/transport/tui/queue_test.go)、[stdio](internal/transport/rpc/eof_test.go) |

### 验收边界

- 以上包含运行测试、参数构造检查和代码路径检查。Linux 与 Windows 仅交叉构建，仍需 Linux 原生 bwrap、Windows 打包及进程树验证。Windows 当前没有 OS 沙箱后端。
- 浏览器测试使用替身。真实 Chrome 的重定向、私网出口、下载和远端浏览器要在部署网络中验收。未启用真实付费模型，价格仅作预算估算，远端 MCP 长连接故障恢复仍需实测。
- 服务按单实例、单受信任工作区设计。同一令牌能访问该工作区所有会话。禁止互不信任的租户共用实例。独立进程 Worker、跨实例交互路由、原生 Windows 隔离属于后续部署能力。
- 复核更正：Anthropic 允许连续 user 消息，关键约束是工具调用和结果配对。基线已有 SQLite 消息、追踪、运行终态及子轮次自身的成本检查。原问题分别发生在运行态恢复和父级汇总。原有长输出预览也已限长。

## P0 数据完整性与安全边界

- [x] T01 取消时用独立限时上下文落结果，超预算补失败结果。崩溃、写入失败或分叉留下的缺口在构造历史时修复，避免重做副作用。
- [x] T02 允许规则检查命令词边界。后台、管道、重定向、展开、进程替换等复杂语法须审批。
- [x] T03 自动授权限制为简单命令及受限 Git 子命令。解释器、包装器和未知命令须审批，保留明确拒绝规则。
- [x] T04 Linux 只挂载运行依赖与声明目录，遮蔽敏感目录，隔离 PID/IPC，通过 prlimit 限制 CPU 时间、文件大小和文件描述符。见[沙箱测试](internal/sandbox/sandbox_test.go)。
- [x] T05 默认 workspace-write 且 require=true。显式允许降级时记录告警，doctor 显示状态。
- [x] T06 Git 与浏览器 CLI 使用统一沙箱和进程组。
- [x] T07 命令和 stdio MCP 只继承基础环境，MCP 的 env 另行注入。
- [x] T08 JSON 默认上限 1 MiB，prompt 2 MiB，上传单独限制为 8 MiB。超限返回 413。
- [x] T09 单实例按秒限制普通和重操作请求，WebSocket 命令共用限额，最多 8 个并行执行槽。
- [x] T10 截图经过工作区临时文件和 os.Root 写入，限相对 PNG 路径、8 MiB、不覆盖已有文件。
- [x] T11 保留入口 URL 验证，eval 提醒网络与数据风险。默认拒绝未确认出口隔离的浏览器操作，外部出口策略由部署者实施。
- [x] T12 Shell 校验 cwd 的词法和实际路径，拒绝越界符号链接。
- [x] T13 模型与审批设置按会话选择，轮次捕获设置，子任务继承。会话覆盖只在进程内有效，队列另存受理时的设置。
- [x] T14 延迟工具激活绑定当前轮次，退出后释放。下一轮可再次搜索。
- [x] T15 后台任务记录真实会话，跨会话读取和终止都会失败。
- [x] T16 保留字符串工具兼容接口，增加结构化图片输出。MCP 图片转附件，Anthropic 使用工具结果图片块，OpenAI 在连续工具结果之后发送图片。
- [x] T17 父轮次计入子任务用量，子任务受剩余预算约束。预算在模型调用间检查，单次请求仍可能超额。
- [x] T18 codemode 内部调用使用父轮次事件流和独立调用 ID。
- [x] T19 按原建议采用平台声明与 doctor 告警。Windows 无沙箱时默认拒绝受保护命令。
- [x] T20 新建 broker 时清理空闲 15 分钟的对象，关闭时释放。HTTP 支持删除空闲会话，清理后台作业、授权和数据库记录。
- [x] T21 SQLite 持久化排队插话、交互事件与运行状态。插话与消息写入同事务出队。已启动轮次异常中断后标记 interrupted，待回复通道失效。
- [x] T22 内存热缓存 512 条，SQLite 每会话保留约 8192 条，SSE 与 WebSocket 均可跨重启补齐。日志有缺口时要求重新拉取。
- [x] T23 在单实例范围实现 Idempotency-Key、SQLite 持久队列、领取与续租、进程内后台 Worker。只恢复从未领取的任务。多进程独立部署仍按路线图跟踪。

## P1 正确性、成本与协议适配

- [x] T24 Anthropic 请求使用顶层 ephemeral 自动缓存。
- [x] T25 thinking_budget 开启带预算推理，保留流式签名和原始块顺序，支持 redacted_thinking。
- [x] T26 o1、o3、o4 系列使用 max_completion_tokens，省略 temperature，可配置 reasoning_effort。
- [x] T27 引擎共享 JSON Schema 校验与一次纠错。CLI、HTTP、RPC、ACP、Go 和 Python 可传入，OpenAI 对象 Schema 使用 response_format。
- [x] T28 估算包含系统提示、工具、图片与上次实际输入量，溢出压缩重试不占业务步。
- [x] T29 最近 12 次按工具名、确定性参数、结果及错误状态计算摘要，第四次相同即停止，覆盖成功与交替调用。
- [x] T30 MCP 候选连接与目录校验成功后整体替换，旧连接等待在途调用。运行时汇总重载错误，周期探活、失败重连，不自动重放工具调用。
- [x] T31 溢出预览按 UTF-8 边界截断。
- [x] T32 git_commit 默认只提交暂存区。显式 paths 只暂存并提交指定字面路径。
- [x] T33 计入缓存写入，未知模型使用保守估价，支持每个配置档覆盖单价。
- [x] T34 自定义 OpenAI 兼容端点可显式关闭密钥要求，同时省略 Bearer 头。
- [x] T35 父流收到子任务工具、用量、计划、通知及错误事件，附带子任务 ID、轮次和深度。
- [x] T36 子任务配置支持 model、allowed_tools、max_turns。工具目录和执行入口都检查白名单，零深度禁用委派，拒绝未知配置档。
- [x] T37 已核实为单工作区产品约束。同一实例下的磁盘、凭据和令牌共享。隔离租户需要独立部署。
- [x] T38 会话授权限定工具名和完全相同的参数，显式 ask、deny 和只读限制优先。
- [x] T39 多词搜索在名称与描述中逐词匹配。
- [x] T40 计划与提问事件关联轮次 ID。
- [x] T41 前台命令向结果、事件和追踪提供状态、退出码与超时信息，保留错误文本。
- [x] T42 Web 历史快照带游标和生成中的文本，从快照游标订阅并恢复待交互。
- [x] T43 HTTP 与 WebSocket 原子认领回复，实际送达才确认，冲突返回 409 或命令错误。
- [x] T44 TUI 交互按到达顺序排队，显示等待数，退出取消等待。
- [x] T45 TUI 显式命令复用有界、可取消的平台 Shell 执行层。
- [x] T46 RPC 与 ACP 在 EOF 后先取消连接上下文再等待并发请求。
- [x] T47 工具注册拒绝同名覆盖，内置工具检查冲突，扩展按所有权替换。
- [x] T48 浏览器 stdout/stderr 合计限制 256 KiB，超限标记截断。

## P2：工程质量

- [ ] **Q01 架构边界收敛**：Engine 依赖具体 `plugins.Manager`，部分会话业务规则散落在 Transport。建议以窄接口分离钩子，集中会话业务操作。证据：`internal/core/engine/engine.go`、`internal/core/runtime/runtime.go`、`internal/transport/httpapi/server.go`。
- [ ] **Q02 协议枚举改为命名类型**：风险等级、状态、终止原因目前接受任意字符串。建议命名类型、入口解析器、Validate 和穷举测试。证据：`internal/protocol/protocol.go`、`internal/security/policy.go`、`internal/tools/registry.go`、`pkg/goru/sdk.go`。
- [ ] **Q03 事件 Payload 类型化**：动态 `map[string]any` 的字段漂移在编译期不可见。建议保留事件信封，引入类型化构造器与共享样例。证据：`internal/protocol/protocol.go`、`internal/core/engine/engine.go`、`internal/transport/httpapi/server.go`、`internal/transport/tui/tui.go`。
- [ ] **Q04 拆分千行文件**：`internal/core/engine/engine.go` 和 `internal/transport/httpapi/server.go` 集中多个生命周期。建议同包拆出轮次、工具门禁、压缩、恢复、Broker、交互及传输；纯迁移阶段保持行为不变。
- [ ] **Q05 errcheck 范围扩大**：`.golangci.yml:13-18` 仅覆盖少量文件。建议分包扩大范围，分类处理旧告警，新增关键持久化/解析/进程/网络错误遗漏阻断 CI。
- [ ] **Q06 staticcheck 范围扩大**：`.golangci.yml:13-14` 只启用 `SA*`。建议试跑其他高价值检查，建立增量基线。
- [ ] **Q07 CI 工具安装与缓存**：`.github/workflows/ci.yml` 每次安装固定版本工具，反馈延迟。建议缓存工具、拆分快检/race/SDK。
- [ ] **Q08 MCP 集成测试**：`internal/mcp/manager_test.go` 目前主要覆盖风险分类和错误结果，缺少受控 MCP 服务的连接、调用、延迟激活、取消、重载、关闭测试。
- [ ] **Q09 browser 生命周期测试**：`internal/tools/browser/browser_test.go` 只验证会话名称，未验证命令失败、取消、超时和清理。
- [ ] **Q10 Web 工具测试**：`internal/tools/web` 没有包级测试；建议用本地 HTTP 服务模拟各提供方，覆盖正常、超时、超限、异常响应和取消。
- [ ] **Q11 Transport 入口测试**：RPC、ACP 已有 EOF 回归，TUI 已有排队测试，headless 主要由 CLI 间接覆盖；建议共享场景，保留真实协议编解码，验证业务结果一致。
- [ ] **Q12 Python SDK 覆盖**：`sdk/python/tests/test_sdk.py` 只有初始化/会话/诊断等基本检查；建议补执行、审批、失败、取消、并发和 HTTP 文件接口。
- [ ] **Q13 shell 超时测试时长**：`internal/tools/coding/shell_test.go` 使用秒级超时和轮询，反馈较慢；建议事件同步与可注入计时，保留真实超时测试。

## P3：洁净度

- [ ] **Q14 `WithSessionID` 未使用**：`internal/core/runtime/runtime.go:122-125` 只在文件内声明；确认兼容性后统一 `TurnContext`。
- [ ] **Q15 未使用的事件常量**：`internal/protocol/protocol.go:18,26,29` 的 `tool_call_progress`、`subagent_update`、`audit` 仅见声明。建议标注预留或按兼容策略废弃。
- [ ] **Q17 机械步骤注释重复**：`internal/core/engine/engine.go` 中多处编号步骤注释重复实现；建议提取具名函数，仅保留决策原因及契约。
- [ ] **Q18 脱敏出口回归**：事件、trace、audit、spill 和流式分段分别有脱敏逻辑，但缺少同一组敏感值的系统回归；README 已说明流式分片可能漏掉被拆分的密钥。建议表驱动覆盖对象、数组、分段文本、错误和长输出。

## P5：能力缺口（已核实，非缺陷）

以下为 review“功能缺口全景”中已核实缺失的能力。它们不是“可复现 bug”，但会直接影响产品对标，单独列出供排期。

| 能力域 | review 说法 | 核实结果 |
|---|---|---|
| 代码理解与编辑 | 缺 LSP、Tree-sitter/AST、多文件原子 Patch/Unified Diff、Git worktree/PR | 代码中均无实现；`internal/diff` 只用于审批预览，不负责应用 |
| 终端与执行 | 缺 PTY、实时 stdout/stderr 流式推送、Windows 原生沙箱 | `run_command` 只有结束后的有界输出和后台轮询；无 PTY/流式事件；Windows 无沙箱 |
| 记忆与检索 | 缺跨会话长期记忆、语义/混合索引、BM25 工具发现 | 只有会话内 SQLite 历史 + 压缩摘要；`tool_search` 已支持多词匹配 |
| MCP 与扩展 | 缺 Resources/Prompts/Roots/Sampling/Elicitation、`tools/list_changed`、OAuth 2.1、插件 Manifest/权限/版本 | `internal/mcp/manager.go` 只做 `ListTools` 和静态 Header；插件只有 JS/TS 文件与 `PluginInfo` |
| 多模态与业务闭环 | 缺通用资源块；缺内置 DOCX/XLSX/PPTX/PDF 解析；缺浏览器自动回收/人工接管；缺定时任务 | 工具已支持文本与图片；Go 侧无 Office 解析；browser 只有手动 `close`；无调度器 |
| 模型与可观测性 | 缺 Gemini/Bedrock/Vertex、OTel/Prometheus、多租户/RBAC/审计导出、Go SDK 会话/回退/产物接口 | Provider 只有 Anthropic/DeepSeek/OpenAI-compatible；无 OTel/Prometheus；无租户/RBAC；`pkg/goru` 对外操作只有 `RunTurn`/`Steer`/`Cancel`/`Close` 等，缺会话、回退和产物管理 |

补充说明：

- `examples/office/server.py` 并非只能处理 CSV：它以 CSV 为输入生成 XLSX 和 DOCX。review 说“仅有一个 CSV 示例”在“示例数量”上成立，但低估了示例能力；真正缺的是 Go 内置的 Office 文档解析/预览。
- 多租户/工作区隔离是已声明的部署边界（README 和双模清单均写明“一个实例、一个受信任工作区”“Sessions share a workspace”），不是隐藏缺陷。

## 历史审计已关闭项

以下 `全盘工程化审计.md`（`fa14ad9` 基线）条目经当前代码/测试复核已关闭或不再适用，不再作为 TODO 跟踪：

- P0-01 配置根/工作区冲突：`config.Load` 使用 `checkWorkspace`，未知键由 `RejectUnknownMembers` 拒绝。
- P0-02/P0-03 文件工具执行边界与写前日志：`internal/workspace` + `os.OpenRoot` + `Journal` 已覆盖读写、搜索、移动和快照。
- P0-04 回退：`Rewind` 使用会话互斥、冲突检测、权限恢复和部分进度返回；HTTP/RPC/CLI 均携带 `restored_files`。
- P0-05/P0-07 会话工作区归属与分支完整性：SQLite 按 workspace 限定；`branch` 校验 `SessionID`、断链和循环。
- P1-01/P1-02/P1-03/P1-07 `EnsureSession` 错误、轮次收尾、取消映射、会话互斥：当前实现已统一。
- P1-04/P1-05 压缩错误与内容保留：`compact` 返回错误，转录保留工具调用/结果，`transcriptTail` 处理 UTF-8。
- P1-10 Reload 禁用标志：`Runtime.Reload` 已读取 `disableTools`/`disableMCP`。
- P1-14 显式审批：`PolicyEngine.EvaluateTool` 先检查 ask 规则，再考虑 `SkipConfirmation`。
- P1-22/P1-23 HTTP 解码/编码与 URL 凭据：`writeJSON` 处理编码错误，认证只接受 Authorization/一次性 WS ticket。
- P1-25/P1-26/P1-27 流校验、headless 最终文本、JSON Schema：Provider 拒绝不完整流/坏参数，headless 收集最终文本并做真实 Schema 校验。
- P2-01/P2-08/P2-10/P2-11/P2-12/P2-13 依赖测试、CI 格式、fail-fast、Python 类型、配置严格解码、引用校验：已修正。
- P2-14/P2-15/P2-16 测试断言：当前 HTTP/Runtime 测试已校验工具结果、副作用和并发重载错误。
- P3-03/P3-04/P3-07/P3-08/P3-09 事件字面值、信任注释、pyc 跟踪、临时文件清理、搜索错误：已修正。
- D01-D22 文档对齐：随文档刷新和原始草案清理关闭；当前文档引用由 CI 校验。
