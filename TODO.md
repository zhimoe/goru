# Goru 功能 TODO 与 Niya 对照

对照基线为 Goru `6f47d84` 和 Niya 0.8.2 `177ad3c`。清单覆盖可从两边的命令、工具注册、运行时源码和项目文档确认的能力。按**业务 Agent 上线**的重要性排序，已具备的共同能力放在末尾。状态描述的是 Goru 在该基线的覆盖情况。

- **缺少**：没有对应入口或等效机制。
- **部分**：已有相关机制，差异栏列出剩余缺口。
- **已有**：核心用途能完成，协议和操作方式可以不同。
- **待核实**：依赖可能已经提供，需要通过 Goru 入口验证。

## P0 · 业务写操作上线前

| 状态 | Niya 已有功能 | Goru 现状与 TODO |
| --- | --- | --- |
| 缺少 | `niya serve` 提供本地 HTTP API 和 Bearer 认证，支持创建、列出与关闭会话，发送提示词、取消、查询模型与用量，并提供健康检查和管理关闭接口。 | Goru 只有 CLI/TUI 和单向 JSONL。先抽出独立的运行入口，再提供会话、运行、取消和状态 API。业务部署需额外定义调用者身份、会话归属和业务工具授权。Niya 的本地 Bearer 机制可作接口参考。 [Niya HTTP][n-http] · [Goru CLI][a-cli] |
| 缺少 | SSE 支持 `Last-Event-ID` 重放、有界事件历史、订阅数上限、慢客户端写超时，以及明确的 `resync_required`。每个会话由单独 worker 串行处理运行和状态变更，忙碌请求可返回 `409`。 | Goru 有运行锁与内部事件分发。接入服务时增加会话调度、流式订阅和背压。验证断线重连、取消、重复提交和关闭会话不会重复执行已完成的写操作。 [Niya HTTP][n-http] · [Goru 事件][a-runtime] |
| 部分 | `--tools`、`--no-tools` 和 `--no-mcp` 可缩小模型可见工具范围。用户规则按工具与目标授权，受保护凭据、Git 和 Agent 元数据有独立判断。 | Goru 有工具名、命令前缀和路径规则，也有全局拒绝。但启动时缺少按用途构建工具目录的入口。为业务 profile 提供显式白名单，在注册与执行前都检查，业务调用用当前请求身份授权。 [Niya 安全][n-trust] · [Goru 权限][a-policy] |
| 缺少 | 受控进程执行支持 `read-only` 和 `workspace-write`，macOS 使用 Seatbelt，Linux 使用 bubblewrap，可限制网络和宿主文件访问。Sandbox 默认关闭。 | Goru 有工作区路径检查与审批，Shell、stdio MCP、Hooks 仍以宿主权限运行。业务服务默认关闭通用 Shell，确实需要执行程序的 profile 接入独立执行环境并验证其文件、凭据和网络边界。 [Niya 沙箱][n-trust] · [Goru 安全][a-policy] |
| 部分 | 受信任项目才会加载对应项目配置。项目 Hooks 还需用户级 `hooks.allowProject`，Hooks 不继承常见 API key，并可在启用的沙箱内执行。 | Goru 有可阻断的 Claude 兼容 Hooks，且 Hook 进程继承环境变量。补充配置来源信任、项目 Hooks 显式授权和子进程环境白名单，保留用户级 Hooks 的现有用法。 [Niya Hooks][n-hooks] · [Goru Hook 执行器][a-hooks] |
| 部分 | 最终工具结果、diff、附件、子代理报告与回灌的 Hook 文本可按已知凭据格式脱敏。发送模型时对外部结果附来源标签，实时 Shell 和增量事件仍可能含原文。 | Goru 对项目与 Web 内容有提示词级信任声明，也会遮盖 `config show` 的 MCP 环境变量和请求头。补齐模型请求、持久化事件和对外事件流的统一数据边界，并逐条验证增量输出的处理规则。 [Niya Transcript Safety][n-safety] · [Goru 安全][a-policy] |
| 部分 | 单次运行可按轮数、累计费用和墙钟时间限制，取消会传递到当前运行。重复工具调用检测与恢复逻辑处理长任务失控的情况。 | Goru 默认每次运行最多 50 次模型调用，有子进程与单工具超时，支持取消。缺少整轮 deadline、费用预算和重复调用检测。先让预算耗尽统一停止后续工具写入，再接入可配置的费用估算。 [Niya 长任务][n-run] · [Goru 配置][a-config] |
| 缺少 | `--output-schema` 校验最终响应，`--output-file` 原子写入；截断、轮数、费用、超时、校验失败和取消有可区分的退出码。Niya 校验器支持 JSON Schema 子集。 | Goru 已有文本、JSONL 和非零错误退出码，缺少最终结果契约和细分失败类别。为业务响应提供独立类型和校验，明确拒绝不支持的 schema 关键字，验证截断或校验失败时不会发布结果文件。 [Niya Headless][n-headless] · [Goru CLI][a-cli] |

## P1 · 会话可靠性、人工介入和业务集成

| 状态 | Niya 已有功能 | Goru 现状与 TODO |
| --- | --- | --- |
| 部分 | Agent 可调用 `ask_question` 请求结构化用户输入。运行中的询问和审批可经前端对话框往返。 | Goru 有通用工具审批和差异预览。缺少独立的用户问答工具与跨运行入口的对话协议。增加独立的询问事件、关联 ID、过期与取消行为。 [Niya 工具][n-tools] · [Niya HTTP][n-http] · [Goru 审批][a-policy] |
| 部分 | 运行中可 steering、排队 follow-up、清空队列、取消提示词或特定运行操作；RPC 支持独立的入队模式和状态读取。 | Goru TUI 可在当前轮结束后运行后续提示，也能取消当前轮。缺少在同一轮插入指令、队列管理和可调用接口。实现前明确哪些阶段可安全接收新指令。 [Niya RPC][n-rpc] · [Goru TUI][a-tui] |
| 缺少 | 持久 Goal 支持设置、暂停、恢复、取消。无工具 verifier 汇总工具和文件证据及差异，未完成时回传反馈，检查次数受限。 | Goru 的 `update_plan` 负责显示计划进度。补充明确的完成条件、可验证证据和尝试上限。能用确定性业务查询判定的结果由业务系统验收。 [Niya Goal][n-goal] · [Goru 计划][a-plan] |
| 部分 | Pi v3 JSONL 会话使用单写者锁，保留未知条目的父链和原始数据，处理坏尾行。重载能识别并补齐缺失的工具响应，之后落盘修复。 | Goru 使用 SQLite WAL、有锁等待、会话导出和事务性复制。缺少对中断工具调用的显式恢复契约以及 Pi 兼容。先补齐可重入执行状态和旧会话恢复，Pi 导入单独评估。 [Niya 会话架构][n-arch] · [Goru 会话][a-session] |
| 部分 | 根据上下文阈值自动压缩，支持交互或 API 手动触发，持久化 token、缓存命中和成本统计，覆盖压缩、Goal 与子代理。 | Goru 支持默认关闭的 ADK 自动压缩与基础 token/时长显示。缺少单次手动压缩入口和跨会话的分项用量账本。优先记录可用于费用预算的 provider 返回数据。 [Niya 长任务][n-run] · [Goru 压缩][a-compaction] |
| 部分 | 默认只并发执行连续的内置只读工具并按原调用顺序提交结果，变更和交互工具串行处理。 | Goru 的 ADK 可并行执行工具，文件发布另有互斥保护。缺少按工具副作用隔离的通用调度契约。业务写工具按资源键串行化或使用幂等键，读工具再按预算并发。 [Niya 运行时架构][n-arch] · [Goru ADK 运行时][a-runtime] |
| 部分 | MCP 支持 OAuth 发现、PKCE、动态注册、登录/登出、重连、按工具禁用，以及 `tool_search` 延迟公开工具 schema。 | Goru 支持 stdio、SSE、Streamable HTTP、静态请求头、资源及提示，并可重载整套服务器。缺少 OAuth 生命周期、单服务器控制、按工具可见性与按需发现。优先按真实业务连接器需求引入 OAuth 和显式工具授权。 [Niya MCP][n-mcp] · [Goru MCP][a-mcp] |
| 缺少 | 双向 stdio JSONL RPC 支持提示词、队列、对话响应、模型切换、会话树、分叉、压缩、回退、Goal 与导出。 | Goru JSONL 用于输出事件。若需本地宿主控制，复用 HTTP 入口背后的操作和事件类型，再提供 stdio 请求/响应。Pi 兼容需用客户端做单独协议测试。 [Niya RPC][n-rpc] · [Goru CLI][a-cli] |
| 缺少 | `import niya/sdk` 提供公开的嵌入式 API，支持构造运行时、订阅事件和控制任务，另有可编译示例。 | Goru 的运行时位于 Go `internal/` 包。服务内部先复用统一入口，出现外部 Go 宿主需求后再稳定公开 API。 [Niya SDK][n-sdk] · [Goru 运行时][a-runtime] |
| 部分 | 主模型 `auth login/logout/check` 和 TUI 登录/登出，使用原子写入的 `auth.json`，支持配置目录隔离、模型列表与筛选，并能刷新已有的 Kimi Code OAuth 凭据。 | Goru 主模型从环境变量读取 API key，支持 profile 和模型覆盖，可查看脱敏配置。服务场景优先保留外部注入凭据，增加可用模型列表和登录状态检查；本地认证存储按需引入。 [Niya CLI][n-cli] · [Niya 凭据刷新][n-provider-auth] · [Goru 配置][a-config] |

## P2 · 子代理、开发流程和模型能力

| 状态 | Niya 已有功能 | Goru 现状与 TODO |
| --- | --- | --- |
| 部分 | 子代理支持 `spawn_agent`、`send_agent`、`list_agents`、`wait_agent`、`cancel_agent`，可后台运行、接续任务、限深嵌套，并回收超时空闲 worker。 | Goru 通过 `task` 同步取得委派结果，子代理会话临时存在内存。补充显式任务 ID 和生命周期，以持久状态区分取消、失败、完成和可续跑。 [Niya 子代理][n-sub] · [Goru 子代理][a-sub] |
| 部分 | 子代理支持 Markdown profile、父上下文 fork、收紧父工具和权限、独立思考级别、Git worktree 隔离、可选持久会话与结构化报告校验。 | Goru 支持独立模型、工具白名单和独立内存上下文，子代理与父代理共享工作区及审批策略。优先做权限只收紧和上下文显式传递。需要并行修改代码时再补 worktree 与结果交接。 [Niya 子代理][n-sub] · [Goru 子代理][a-sub] |
| 缺少 | ACP v1/v2 通过 stdio 与编辑器通信，走同一会话、工具、权限和取消引擎。 | Goru 有 LSP 诊断工具，尚缺接入编辑器的 Agent 协议。需要 Zed 等客户端接入时，在统一运行入口上增加 ACP。 [Niya ACP][n-acp] · [Goru CLI][a-cli] |
| 部分 | 会话树可浏览多分支，分叉或切换当前叶，支持 `--no-session`、按路径或 ID 前缀恢复、按当前目录继续、指定会话目录，以及 HTML/Markdown/JSONL 导出。 | Goru 以 SQLite 的完整 ID 恢复，可复制、改名、删除并导出 JSON 快照。缺少分支游标、工作区范围恢复、无持久化模式和人类可读导出。优先提供脚本可选的无持久化模式及工作区筛选。 [Niya CLI][n-cli] · [Niya 会话][n-run] · [Goru 会话][a-session] |
| 缺少 | 对符合条件的内置 `write`/`edit` 保存前后文件快照，支持回退预览和分支切换。多文件恢复失败时留下 journal，可以继续或回滚。Checkpoint 可导出和导入会话及快照。 | Goru 审批前有 diff，写入前会拒绝过期快照，会话复制只复制数据库会话及事件。先补快照范围和冲突检查，再考虑跨文件恢复。Shell 和 MCP 写入需单独定义恢复边界。 [Niya 文件回退][n-arch] · [Goru 文件写入][a-files] |
| 部分 | `edit` 支持同一文件中的多个替换块，编辑后可自动启动已配置或检测到的 LSP，向模型附回诊断。 | Goru 每次 `edit_file` 做一种替换，支持替换全部匹配。已有显式调用的 `lsp_diagnostics`，支持 push/pull。优先把自动诊断做成 opt-in，再评估单文件多块编辑和原子提交。 [Niya 工具][n-tools] · [Goru 文件写入][a-files] · [Goru LSP][a-lsp] |
| 部分 | `/plan` 锁定只读工具，支持 `approve` 和 `off`。 `/review [base-ref]` 可覆盖已暂存、未暂存与未跟踪文件。 | Goru 有只读规划、实时计划面板和恢复计划，可用模式切换退出。缺少计划批准后的交接动作。Goru CLI 评审支持 `--base`，默认显示暂存和未暂存差异。TUI 缺少 base 参数和未跟踪文件覆盖。 [Niya TUI][n-tui] · [Niya 架构][n-arch] · [Goru 计划与 Git][a-plan] |
| 部分 | 可选择 reasoning 档位、在运行时切换模型与 thinking、按模型暴露采样参数，并追踪 system prompt 前缀变化。 | Goru 有运行时切换模型、温度和思考事件展示。缺少明确的跨 provider reasoning 档位、采样参数配置和 prompt 缓存身份提示。 [Niya 模型][n-model] · [Goru 模型][a-model] |
| 待核实 | Niya 对多行 SSE、非 SSE JSON 降级、Gemini 连续轮次合并、工具结果图片、理由签名、代理变量与 `NO_PROXY` 有明确实现路径。 | Goru 使用 ADK 与各 provider SDK，已支持流式输出、图片输入和有限网络重试。逐项在 Goru 入口补协议回归，确认实际差异后再决定修 SDK 接入还是加兼容层。 [Niya 模型][n-model] · [Goru 模型][a-model] |
| 部分 | Shell Hooks 包括 `user_prompt`、`before_tool`、`after_tool`、`stop`。Stop hook 可在有限次数内把反馈交回循环。 | Goru 已有六类 Claude 兼容事件，包括独有的会话开始和结束。Stop hook 只生成通知。若业务需要结束前校验，优先复用统一 Goal 或验收机制。 [Niya Hooks][n-hooks] · [Goru Hooks][a-hook-doc] |
| 部分 | `@file` 可解析显式附件；支持追加或替换 system prompt、单独加载技能和 prompt template，以及禁用其自动发现。TUI 可查看和重载资源。 | Goru 支持工作区路径补全、指令文件和技能目录配置、system prompt 文件、Markdown 斜杠命令及技能按需加载。缺少运行级文件引用注入、追加 prompt、对每类资源的独立开关与统一重载。 [Niya CLI][n-cli] · [Goru 项目上下文][a-context] |

## P3 · 终端体验、运维与兼容

| 状态 | Niya 已有功能 | Goru 现状与 TODO |
| --- | --- | --- |
| 部分 | 全屏与普通 scrollback 模式、同步差量绘制与滚动区复用、窗口尺寸和退出信号恢复、终端降级路径及字素簇宽度处理。 | Goru 用 Bubble Tea 提供视口与终端状态管理。缺少同等模式与可对比的长会话、Unicode、终端恢复和 Windows IME 验收。优先补 PTY/原生控制台回归，再根据数据调整渲染。 [Niya TUI][n-tui] · [Niya 终端约定][n-terminal] · [Goru TUI][a-tui] |
| 部分 | 流式 Markdown、代码高亮、GFM 表格和 diff。长工具输出可单独折叠或展开，全屏转录有界，历史滚动保留阅读位置。Amber 提供亮暗主题和终端色阶适配。 | Goru 已有完成态 Markdown、高亮、工具输出全局开关和历史滚动跟随。缺流式渲染、逐条日志展开和可选亮暗主题，长会话容量需要单测验证。 [Niya TUI][n-tui] · [Niya 主题][n-theme] · [Goru TUI][a-tui] |
| 部分 | 多行输入、`Ctrl+R` 搜索历史、`@file` 与斜杠补全、`Ctrl+G` 外部编辑器、括号粘贴处理、可配置 follow-up 键位、取消后保留草稿。 | Goru 已有多行输入、上下键历史、补全和后续队列。补历史搜索、外部编辑器和键位配置。终端粘贴与取消保留草稿的细节通过交互回归核实。 [Niya TUI][n-tui] · [Goru TUI][a-tui] |
| 部分 | 剪贴板 PNG 粘贴、拖选复制和 `/copy`、当前会话 `/search`、帮助和快捷键列表。 | Goru 有 `/image PATH`、帮助与鼠标滚动。缺剪贴板图片的直接入口和可命令化的复制、会话内搜索及快捷键面板。 [Niya TUI][n-tui] · [Goru TUI][a-tui] |
| 部分 | 用户 `!cmd` 实时显示并把结果附到模型上下文，`!!cmd` 仅本地显示。Windows 有单独的 PowerShell 工具。 | Goru 的 `!cmd` 走 Hook 与审批，结果显示在 TUI。缺少明确的附上下文与本地两种语义、实时输出和结构化 PowerShell 工具。Goru 已有模型可管理的后台 Shell 作业。 [Niya TUI][n-tui] · [Niya 工具][n-tools] · [Goru TUI][a-tui] |
| 部分 | TUI 提供会话信息、重命名、树、导出、重载、模式与思考级别变更，`/status` 可看进程内存、上下文和用量。 | Goru 状态栏已显示 token、耗时和上下文，CLI 支持会话重命名、导出。补 TUI 内的会话详情、重新加载和诊断指标。 [Niya 斜杠命令][n-tui-src] · [Goru TUI][a-tui] |
| 缺少 | OSC 7501 向兼容终端报告等待、工作和结果状态，并接入 Rex 与 Herdr。 | Goru 有 TUI 内部状态和 JSONL。等终端集成需求明确后再从统一事件映射外部状态，避免复用交互屏幕输出作为接口。 [Niya 终端集成][n-tui] · [Goru 架构][a-runtime] |
| 部分 | `doctor` 可输出 JSON 并检查 MCP，提供 Bash、Zsh、Fish 补全。原生发布包含 macOS、Linux、Windows 包及依赖检查。 | Goru 有版本、日志、脱敏配置和 MCP 检查命令。已有 Go vendoring、Windows 构建脚本和跨平台 CI。补综合自检、Shell 补全和明确的发行包验收。 [Niya CLI][n-cli] · [Niya 发布][n-dist] · [Goru CI][a-ci] |
| 部分 | 复用 Pi 的用户目录、凭据、配置、模型、技能、模板、会话及事件协议。 | Goru 有自己的 JSON 配置和 SQLite 会话协议。确有从 Niya/Pi 迁移的需求时，优先加一次性导入与格式验证，再决定是否维护双格式。 [Niya 运行时架构][n-arch] · [Goru 配置][a-config] |

## 已有共同能力

| 状态 | Niya 功能 | Goru 对应 |
| --- | --- | --- |
| 已有 | OpenAI Chat Completions、OpenAI Responses、OpenAI-compatible、Anthropic 和 Gemini；模型流式输出与图片输入。 | 对应的 ADK provider adapters、profile、CLI/TUI 图片附件。 [Niya 模型][n-model] · [Goru 模型][a-model] |
| 已有 | 交互终端、一次性提示、结构化 JSONL 事件、取消。 | `goru tui`、`goru run`、`--json`、TUI/CLI 取消。 [Niya CLI][n-cli] · [Goru CLI][a-cli] |
| 已有 | 文件读取与写入、精确编辑、目录列表、按模式找文件、正则搜索、Shell 及工作区路径检查。 | `read_file`、`write_file`、`edit_file`、`list_dir`、`glob`、`grep`、`run_command`。 [Niya 工具][n-tools] · [Goru 工具][a-tools] |
| 已有 | 只读模式、显式工具规则和审批界面、diff 查看。 | 四种审批模式、命令和路径规则、审批 diff、会话授权及撤销。审批默认值有差异。 [Niya 安全][n-trust] · [Goru 权限][a-policy] |
| 已有 | 项目指令、Markdown 技能、模板、模型切换和基础使用统计。 | 项目指令发现、`SKILL.md`、自定义斜杠命令、profile/model 切换、token 与耗时。 [Niya CLI][n-cli] · [Goru 项目上下文][a-context] |
| 已有 | 新会话、恢复、列表、改名、分叉、基础导出。 | SQLite 会话命令提供这些基本操作。 [Niya 会话][n-run] · [Goru 会话][a-session] |
| 已有 | 任务规划界面、只读 Git 评审、差异展示、显式或自动 LSP 诊断的基础能力。 | 计划面板、`/review`、`goru review`、`/diff` 和 `lsp_diagnostics`。 [Niya TUI][n-tui] · [Goru 计划与 Git][a-plan] · [Goru LSP][a-lsp] |
| 已有 | MCP stdio、Streamable HTTP、工具发现和调用、资源读取、配置环境变量与请求头。 | 已接入同类传输和资源，并支持旧 SSE 与 MCP Prompt。 [Niya MCP][n-mcp] · [Goru MCP][a-mcp] |
| 已有 | 工具和提示词生命周期 Hooks、子代理和自定义 profiles、上下文摘要压缩。 | Claude 兼容 Hooks、`task`、子代理定义和可配置 ADK compaction。 [Niya 扩展][n-sub] · [Goru 架构][a-runtime] |
| 已有 | macOS、Linux、Windows 构建与平台测试。 | Goru 有 Linux 和原生 Windows 测试、Linux/macOS/Windows 交叉编译矩阵。两者发行测试范围不同。 [Niya 发布][n-dist] · [Goru CI][a-ci] |

## Goru 已有的补充能力

推进对齐时保留 Goru 的 `web_fetch` 网络边界和 `web_search`（Tavily、Brave、SearXNG），以及显式 Git 状态、提交和日志工具、文件移动与删除工具、带游标的后台 Shell、可在 TUI 恢复的任务面板。Niya 基线的后台 worker 是子代理能力。长期后台 Shell 日志是它自己的待办。 [Goru 工具][a-tools] · [Goru Web][a-web] · [Niya 历史待办][n-todo]

[a-cli]: README.md#cli
[a-tui]: README.md#tui
[a-runtime]: README.md#architecture
[a-policy]: README.md#approval-modes
[a-hooks]: internal/hooks/executor.go
[a-hook-doc]: README.md#hooks
[a-config]: internal/config/config.go
[a-plan]: README.md#plan-and-todo
[a-session]: README.md#sessions
[a-compaction]: README.md#context-compaction
[a-mcp]: README.md#mcp
[a-sub]: README.md#subagents
[a-files]: internal/tools/fs.go
[a-lsp]: README.md#language-server-diagnostics
[a-model]: internal/agent/model.go
[a-context]: README.md#context-files
[a-tools]: internal/tools/registry.go
[a-web]: README.md#web-tools
[a-ci]: .github/workflows/ci.yml
[n-cli]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/src/niya.nim#L10
[n-arch]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/docs/architecture/README.md
[n-http]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/README.md#6-local-http--sse-server--editor-acp
[n-trust]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/README.md#3-security-boundaries-os-sandboxing--transcript-safety
[n-hooks]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/docs/architecture/hooks.md
[n-safety]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/docs/architecture/transcript-safety.md
[n-run]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/README.md#4-session-trees-crash-safe-rewind--checkpoints
[n-headless]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/README.md#7-headless-exit-codes
[n-tools]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/src/niya/tools.nim#L1274
[n-rpc]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/src/niya/rpc.nim
[n-goal]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/docs/architecture/goal-mode.md
[n-mcp]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/README.md#L177
[n-sdk]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/docs/architecture/sdk.md
[n-sub]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/README.md#5-subagents-goal-mode-hooks--mcp
[n-acp]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/docs/lessons/acp-acceptance.md
[n-model]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/README.md#1-multi-provider-streaming--protocol-compatibility
[n-tui]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/README.md#2-terminal-interface--input-editor
[n-tui-src]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/src/niya/tui.nim#L2441
[n-terminal]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/AGENTS.md
[n-dist]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/README.md#binary-packages
[n-todo]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/TODO.md#编程与自动化待办
[n-provider-auth]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/src/niya/provider.nim#L2459
[n-theme]: https://github.com/zhimoe/niya/blob/177ad3c85302692d74dc1b247c621b0033a7cc47/docs/architecture/amber-theme.md
