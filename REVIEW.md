# aglet 项目代码检视与交接清单

> 检视基线：`main` (`f30e0c7`) · Go 1.26.10 · 总代码量约 11,376 行  
> 验证状态：`go test ./...`、`go vet ./...` 均通过  
> 当前项目最低支持 Go 1.27.0，版本要求以 `go.mod` 为准。

---

## 一、功能分析

| 模块 | 已实现核心能力 | 关键文件 |
|---|---|---|
| **Agent 运行时** | 基于 Google ADK v2 `llmagent` + `runner`；支持 OpenAI 兼容 `chat_completions` / `responses` API；支持上下文压缩（compaction）、`max_llm_calls` 限制、事件归一化（`text`/`thought`/`tool_call`/`tool_result`/`plan`/`usage`/`notice`/`error`/`done`） | `internal/agent/runtime.go`, `internal/agent/events.go` |
| **本地工具集** | 文件读写编辑（`read_file`/`write_file`/`edit_file`/`list_dir`/`glob`）、正则搜索（优先 `rg`，降级纯 Go 遍历）、前台/后台 Shell（`run_command`/`bash_output`/`kill_shell`）、Git（`git_status`/`git_diff`/`git_log`/`git_commit`）、计划面板（`update_plan`）、按需技能加载（`load_skill`） | `internal/tools/fs.go`, `internal/tools/search.go`, `internal/tools/shell.go`, `internal/tools/jobs.go`, `internal/tools/git.go` |
| **子代理（Subagents）** | 通过 `task` 工具委托任务；内置 `general`/`explore`；支持 `.aglet/agents/*.md` 自定义与工具白名单/模型覆写；并发信号量上限 4；独立内存会话与 Plan 面板 | `internal/agent/subagent_executor.go`, `internal/agent/task_tool.go`, `internal/subagents/subagents.go` |
| **扩展与生态** | MCP 客户端（stdio/SSE/Streamable HTTP）、Claude 兼容生命周期 Hooks（6 种事件）、`SKILL.md` 发现、项目指令文件（`AGLET.md`/`AGENTS.md`/`CLAUDE.md`）、自定义斜杠命令（`.aglet/commands/*.md`） | `internal/mcp/manager.go`, `internal/hooks/hooks.go`, `internal/commands/commands.go` |
| **Web 工具** | `web_fetch`（含 Dial 阶段 SSRF 防护、重定向检查、HTML 转纯文本）、`web_search`（Tavily / Brave / SearXNG） | `internal/web/fetch.go`, `internal/web/search.go` |
| **权限与审批** | 4 种模式（`ask`/`read-only`/`auto-edit`/`full-auto`）+ `allow`/`require`/`deny` 规则 + 会话级授权 + 统一 Diff 预览 | `internal/permissions/policy.go` |
| **多端交互与持久化** | Headless 流式文本 / JSONL 模式、Bubble Tea v2 TUI（Markdown 渲染、Plan 面板、审批弹窗、`!` Shell 转义、斜杠命令）、纯 Go SQLite 会话持久化与恢复 | `internal/cli/cli.go`, `internal/headless/run.go`, `internal/tui/model.go`, `internal/session/store.go` |

---

## 二、代码架构评价

### 架构优点
- **分层清晰、单向事件流**：`ADK Event -> agent.Mapper -> emitterHub -> Headless / TUI`，前后端解耦清晰。
- **低依赖与纯 Go 跨平台**：使用 `glebarez/sqlite`（纯 Go）+ `vendor/` 目录，支持 `CGO_ENABLED=0` 离线构建与跨平台编译。
- **扩展点设计统一**：MCP 工具、本地工具、`task` 子代理均封装为 ADK `functiontool`，共享同一套 `permissions.Policy` 和 `hooksBridge` 插件体系。
- **可测试性良好**：核心逻辑支持 `Options.ModelLLM`、`hooks.Executor` 注入，可在无真实 API Key 下完成端到端工具调用循环测试。

### 架构短板（历史基线 f30e0c7）

截至审计快照 `a29817f`，平台进程封装已合并到 `internal/proc`，TUI 已支持 `/mcp reload`。下列行数和短板描述保留为原始评审记录。

- **大文件集中度偏高**：`internal/tui/model.go`（803 行）、`internal/config/config.go`（778 行）、`internal/cli/cli.go`（758 行）、`internal/agent/runtime.go`（558 行）职责偏重。
- **跨平台进程封装重复**：`internal/tools/shell_{unix,windows,other}.go`、`internal/tools/sysproc_{unix,windows,other}.go` 与 `internal/proc/cmd_{unix,windows,other}.go` 逻辑高度重复。
- **启动期强绑定、无热加载**：配置、MCP 连接、Hooks、Skills、Subagents、Commands 全部在 `agent.New` 时一次性加载，且 MCP Server 串行连接。

---

## 三、缺陷清单（按优先级排序）

### P0 — 功能正确性 / 安全缺陷（必须优先修复）

- [x] **P0-1：多步工具循环下 `Mapper` 静默丢弃助手文本**
  - **位置**：`internal/agent/events.go:63-138`
  - **原因**：`Mapper` 的 `streamed` 与 `sawPartial` 在整个 `Runtime.Run()` 生命周期中从未重置。第 1 步流式输出并触发工具调用后，`sawPartial` 保持 `true`、`streamed` 保留第 1 步文本；第 2 步模型若返回非流式（`Partial=false`）响应，不满足 `strings.HasPrefix(final, m.streamed.String())`，文本会被完全丢弃。
  - **修复建议**：在非 `Partial` 事件处理完成后（或遇到 `FunctionCall`/`FunctionResponse` 边界时）调用 `m.Reset()`，并补充多步流式+非流式混合回归测试。

- [x] **P0-2：`git_diff` 存在 Git 参数注入风险（可绕过 `read-only` 模式写文件）**
  - **位置**：`internal/tools/git.go:73-75`（以及 `internal/cli/cli.go:529-531`）
  - **原因**：`args.Base` 直接拼接到 `git diff --no-color` 后，未校验是否以 `-` 开头。模型可传入 `--output=/path/to/file` 等 Git 选项覆盖任意文件，绕过 `read-only` 限制和 `write_file` 审批。
  - **修复建议**：拒绝任何以 `-` 开头的 `base`（或先通过 `git rev-parse --verify --end-of-options <base>` 校验合法性）；同时 `git_diff`/`git_log` 的 `args.Path` 应通过 `resolvePath` 校验工作区边界。

- [x] **P0-3：`auto-edit` 模式违反文档声明的权限优先级**
  - **位置**：`internal/permissions/policy.go:113-141`
  - **原因**：`ApprovalAutoEdit` 分支直接返回 `classAllow` / `classAsk`，完全跳过了 `p.require` 和 `p.auto` 匹配检查（例如 `require_approval: ["web_fetch"]` 或 `auto_approve: ["mcp_docs_*"]` 在 `auto-edit` 下全部失效），违反 README 声明的优先级 `deny > mode > require_approval > auto_approve > ask`。
  - **修复建议**：调整 `decide()` 逻辑，在 `auto-edit` 模式下仅将 `write_file`/`edit_file` 视作默认 allow，仍遵循 `deny > require_approval > auto_approve` 规则（或明确区分模式与规则覆盖语义并同步文档与测试）。

- [x] **P0-4：MCP Server 配置项 `require_confirmation: false` 为死代码**
  - **位置**：`internal/mcp/manager.go:152-168`
  - **原因**：正常运行时 `policy` 恒非空，始终走 `if policy != nil` 分支，`else if needsConfirm` 永不执行。
  - **修复建议**：当 `s.RequireConfirmation != nil && !*s.RequireConfirmation` 且工具不在 `deny`/`require_approval` 中时允许免确认，或将其整合进 `permissions.Policy` 决策逻辑。

- [x] **P0-5：TUI 模式下 `slog` 直接写 `os.Stderr` 导致终端花屏**
  - **位置**：`internal/cli/cli.go:192-194`, `internal/cli/cli.go:342`
  - **原因**：Bubble Tea v2 运行于 AltScreen，但 `startTUI` 仍将 `Logger` 输出到 `os.Stderr`，运行期 MCP/Hook/Subagent 警告日志会直接冲刷破坏 TUI 界面。
  - **修复建议**：TUI 启动时将 `slog` 重定向至日志文件（支持 `--log-file`）或 `io.Discard`，必要警告通过 `emitterHub.Notice` 在 TUI 内展示。

---

### P1 — 体验 / 性能 / 稳定性缺陷

- [x] **P1-1：`edit_file` 与 `read_file` 换行符不一致导致 CRLF 文件编辑失败**
  - **位置**：`internal/tools/fs.go:111` vs `internal/tools/fs.go:196-200`
  - **原因**：`read_file` 将 `\r\n` 规范化为 `\n` 返回给模型，但 `edit_file` 对原始字节精确匹配，导致 Windows/CRLF 文件编辑必报 `old_string not found`。
  - **修复建议**：`edit_file` 检测到原文件为 CRLF 时，若原始匹配失败则将 `old_string`/`new_string` 转换为 CRLF 匹配替换，保持原文件换行风格。

- [x] **P1-2：Session 列表与 `--continue` 存在 N+1 全量加载，且 SQLite 缺少 WAL/`busy_timeout`**
  - **位置**：`internal/session/store.go:49-61`, `internal/session/store.go:89-125`
  - **原因**：`List()` 对每个 Session 都调用 `s.Get()` 全量读取事件；`--continue` 也调用 `List()`；SQLite 未开启 WAL 与 `busy_timeout`，多实例并发易报 `SQLITE_BUSY`。
  - **修复建议**：连接串添加 `?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)`；新增轻量 `LatestID()` 方法并用 SQL 聚合查询替代 `List()` 的 N+1 拉取。

- [x] **P1-3：`runRipgrep` 输出无内存上限，且 `walkGrep` 无法取消、路径格式不一致**
  - **位置**：`internal/tools/search.go:59-178`
  - **原因**：`rg` 使用无界 `bytes.Buffer` 接收输出且 `--max-count 50` 是单文件限制，大仓库易 OOM；`rg` 输出绝对路径而 `walkGrep` 输出相对路径；`walkGrep` 未传入 `ctx` 无法取消。
  - **修复建议**：为 `rg` 使用 `limitedBuffer`（或流式按行读取到 200 条即 kill 进程）、统一输出工作区相对路径，并为 `walkGrep` 增加 `ctx.Err()` 检查。

- [x] **P1-4：TUI 审批弹窗长 Diff 溢出屏幕；流式输出强制滚底导致无法翻阅历史**
  - **位置**：`internal/tui/model.go:768-781`, `internal/tui/render.go:164-223`
  - **原因**：审批框最多渲染 80 行 Diff 但未缩小 `viewport` 高度；`refresh()` 每次 delta 都强制 `m.vp.GotoBottom()`。
  - **修复建议**：根据当前 `m.height` 动态裁剪审批框高度并调整 `vpHeight`；仅在用户处于底部（`m.vp.AtBottom()`）时自动跟随滚底。

- [x] **P1-5：TUI `/review` 永久修改 `approvalMode` 为 `read-only` 且不恢复**
  - **位置**：`internal/tui/model.go:527-538`
  - **修复建议**：记录执行 `/review` 前的原模式，在 `EventDone` / `cancelRun` 时自动恢复。

- [x] **P1-6：`bash_output` 等待期间忽略 `context.Context` 取消**
  - **位置**：`internal/tools/jobs.go:152-164`
  - **修复建议**：`JobManager.Read` 接收 `ctx`，在 `select` 中监听 `<-ctx.Done()`。

- [x] **P1-7：Headless 交互式审批阻塞在 `ReadString('\n')`，不响应 `Ctrl+C`**
  - **位置**：`internal/headless/run.go:95`
  - **修复建议**：异步读取 stdin 并与 `<-ctx.Done()` 做 `select`。

- [x] **P1-8：自定义命令 `$1..$9` 与 `$ARGUMENTS` 存在二次展开 Bug，且不支持引号参数**
  - **位置**：`internal/commands/commands.go:187-212`
  - **修复建议**：改为单遍扫描替换（避免参数值中的 `$2`/`$ARGUMENTS` 被再次展开），并支持基本单/双引号分词。

- [x] **P1-9：多处按字节截断字符串，破坏 UTF-8 多字节字符（如中文）**
  - **位置**：
    - `internal/agent/subagent_executor.go:158`
    - `internal/mcp/manager.go:299`
    - `internal/hooks/hooks.go:334`
    - `internal/commands/commands.go:138`
    - `internal/subagents/subagents.go:181`
    - `internal/cli/cli.go:545`
    - `internal/headless/run.go:83`, `internal/headless/run.go:213`
    - `internal/tools/fs.go:377`
    - `internal/tui/model.go:800`, `internal/tui/render.go:232`
    - `internal/tui/actions.go:92`
  - **修复建议**：抽取公共 `internal/textutil` 提供统一的 UTF-8 安全按字节/按 Rune 截断函数，全库替换。

---

### P2 — 细节缺陷与一致性问题

- [x] **P2-1**：`internal/tools/git.go:149-150` 丢弃了 `truncated` 返回值，`gitTextResult.Truncated` 恒为 `false`。
- [x] **P2-2**：`internal/hooks/hooks.go:243-250` 在 `decision: "block"` 时提前返回，丢失同次输出的 `systemMessage`。
- [x] **P2-3**：`internal/agent/hooks_bridge.go:89-115` 的 `denied`/`preContext` `sync.Map` 在工具调用异常中断未触发 `afterTool` 时不会清理，存在内存泄漏隐患。
- [x] **P2-4**：`internal/web/fetch.go:159-165` 每次请求新建 `http.Transport` 未调用 `CloseIdleConnections()`；`blockedCIDRs` 未拦截 `0.0.0.0/8`。
- [x] **P2-5**：`internal/mcp/manager.go:53-82,132` 串行连接 MCP Server 拖慢启动；`ListTools` 未处理 `NextCursor` 分页；`ListTools`/`CallTool` 无独立超时。
- [x] **P2-6**：`internal/tools/fs.go:155-219` `write_file`/`edit_file` 缺少原子写入（临时文件 + rename）及审批等待期间的文件变更（TOCTOU）检测。
- [x] **P2-7**：文档与实现不一致——README 称自定义命令解析了 `allowed-tools` 与 `model` frontmatter，但 `internal/commands/commands.go:28-31` 未定义对应字段。

---

## 四、功能缺失清单

| 类别 | 缺失项 | 影响 |
|---|---|---|
| **模型与 Provider** | 无原生 Anthropic / Gemini Provider；无运行时 `/model` 热切换；无 429/5xx 自动重试退避；无上下文窗口占用估算 | 限流或网络抖动直接中断；换模型需改配置重启 |
| **会话管理** | 无 `sessions delete` / `export` / `fork` / `rename`；恢复会话后 Plan 面板不还原；TUI 无历史输入翻阅（上下键） | 会话库只增不减；恢复会话体验不完整 |
| **权限粒度** | 会话级授权仅按工具名（授权一次 `run_command` 放行全部命令），无命令前缀/路径级规则，无撤销授权能力 | 安全与效率难以兼顾 |
| **TUI 体验** | 无鼠标滚轮滚动、无斜杠命令/路径补全、无代码语法高亮、无工具输出折叠/展开、无中断追问队列（steering） | 长输出与复杂任务交互受限 |
| **工具与生态** | 无专用文件删除/移动工具；无多模态/图片输入；无 LSP 诊断集成；MCP 不支持 Resources/Prompts/动态重载 | 现代 Coding Agent 进阶工作流缺失 |
| **可观测性** | 无 `--log-file` / `--debug` 结构化日志落盘；无汇总耗时/token 统计 | 排查工具或 Hook 问题困难 |

---

## 五、可维护性评估

- **总体评分**：7.5 / 10（代码风格整洁、包职责清晰、无过度抽象）。
- **待改进项**：
  1. **测试覆盖盲区**：`internal/tui`（1,224 行）、`internal/cli`（758 行）、`internal/proc`（71 行）完全无单测文件。
  2. **代码重复**：`internal/tools/shell_*.go` + `sysproc_*.go` 与 `internal/proc/` 重复；截断函数在十余处重复手写。
  3. **死代码清理**：`internal/tui/render.go:248`（`truncateLines`）、`internal/tui/model.go:91`（`m.err` 只写不读）、`internal/mcp/manager.go:152`（`needsConfirm`）。
  4. **工程化基建**：缺少 `.github/workflows` CI（`go test -race` + `go vet` + 交叉编译检查）与 `.golangci.yml`。

---

## 六、风险评估与接手执行顺序（Roadmap）

### 主要风险
1. **安全边界风险（高）**：`git_diff` 的 `base` 参数可被注入写文件标志；`web_fetch`/`web_search` 在 `read-only` 下默认放行存在 Prompt Injection 数据外泄面；`run_command` 的 `always` 授权粒度过粗且无 OS 沙箱。
2. **数据与稳定性风险（中）**：`Mapper` 多步丢文本；非原子写文件 + TOCTOU；SQLite 并发锁库；`rg` 无界缓冲与 `sessions.List` N+1 内存膨胀。
3. **跨平台风险（中）**：Windows 未在真机验证测试，叠加 `edit_file` CRLF 缺陷，Windows 实际可用性存在风险。

### 推荐接手执行顺序
1. **第一阶段（P0 修复）**：修 `events.go` Mapper 重置 -> 修 `git.go` 参数注入 -> 修 `policy.go` `auto-edit` 优先级与 `mcp/manager.go` `require_confirmation` -> 修复 TUI `slog` 写 stderr 问题。
2. **第二阶段（P1 稳定性与体验）**：`edit_file` CRLF 兼容 + 原子写 + TOCTOU -> 抽取 `internal/textutil` 替换全库字节截断并合并 `tools/shell_*` 到 `internal/proc` -> SQLite WAL/busy_timeout + 消除 `store.List` N+1 -> 修复 `runRipgrep` 内存上限、`jobs.Read` ctx 取消、TUI 审批高度与智能滚底、`/review` 模式恢复、自定义命令单遍展开。
3. **第三阶段（测试与功能补齐）**：补齐 `internal/tui` / `internal/cli` 单元测试与 CI -> 增加 LLM 重试退避、命令前缀级权限、`/model` 热切换、Session 管理命令与 Plan 持久化。
