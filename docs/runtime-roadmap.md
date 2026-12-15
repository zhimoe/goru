# Goru Cloud Web 与 Coding CLI 路线图

Cloud Web 面向远程工作区，Terminal TUI 面向开发者的本地仓库。两个入口共用模型、工具、权限和会话引擎。桌面客户端复用 HTTP、RPC 与 Go SDK。桌面专有需求保留来源限制、同会话消息排队、快照差异预览和选择性回退，待客户端立项时验收。

本文只维护能力、交付顺序和接口契约；具体工程缺陷、复现证据和验收条件统一记录在 [工程 TODO](../TODO.md)。历史全盘审计和进度表已合并到该 TODO，不再单独维护。

## 当前能力和缺口

| 能力 | 当前实现 | 主要缺口 |
|---|---|---|
| 云端执行 | `goru serve` 提供 HTTP、SSE、WebSocket 和内嵌 Web Terminal。同一实例共享工作目录、默认配置、凭据和 SQLite。 | 租户身份与资源归属，按工作区隔离的 worker 和网络出口，配额、部署探针、进程重启后的作业恢复。当前部署边界是一个实例对应一个受信任工作区。 |
| 会话与交互 | 会话持久化、流式事件、插话、取消、工具审批、提问和会话分叉。 | 同一会话连续排队多条消息和跨进程路由。 |
| Coding CLI | Bubble Tea TUI、非交互输出、ACP，以及文件编辑、搜索、Shell、Git、审计和回退。 | 可交互会话选择及恢复、计划和文件改动视图、工作区目录保护与回退可靠性、Windows 验收和编辑器诊断。 |
| Office | 技能发现、上传、文本预览、产物发布与下载、CSV 月结 MCP 样例。 | Office 技能包、通用文档和表格读写、可视预览、更多样例文件回归。需要分别验证 DOCX、XLSX、PPTX 和 PDF 输出。 |
| MCP | stdio、Streamable HTTP、静态请求头、延迟工具发现、工具开关及审批。 | OAuth 授权发现和续期、按工作区存储凭据、资源和 prompts、可操作的连接状态与配置界面。 |
| 浏览器 | `browser` 调用外部 `agent-browser`，支持打开、可访问性快照、点击、表单、截图和 JavaScript。 | 会话删除和运行时关闭会请求关闭各浏览器标签。异常退出后的进程清理由部署环境保证。`open` 的 URL 检查覆盖初始入口，云 worker 仍需要独立的出口策略。产品还需要截图/下载产物、交互审批和用户接管。 |
| 用户扩展 | 本机及受信任项目目录里的 JS/TS 插件可注册工具、钩子和 TUI 命令。用户可配置额外技能目录。重名检查、重载失败保留原 JS/TS 插件已有回归。 | 插件清单、稳定 ID 与 API 版本、启停、权限声明、扩展安装历史和 MCP 失败恢复。 |
| SDK 与可观测性 | Go SDK 支持工具、模型、会话、回退、产物、压缩和诊断。Python SDK 支持 HTTP 或 stdio RPC。可查询追踪和审计。 | Web/RPC/SDK 统一轮次选项、预算、错误和遥测。 |
| 模型与成本 | 缓存读写、推理签名、按模型适配参数、配置单价、同步子任务费用汇总 | 价格仅作估算。后台子任务独立记账 |
| 安全与沙箱 | macOS Seatbelt、Linux bwrap、子进程环境白名单、精确会话授权 | Windows 后端、容器总量配额与出口实测 |
| 会话与资源 | 会话级模型与模式、轮次级工具发现、后台命令归属、SQLite 队列与事件重放 | 独立进程 Worker、多实例交互路由 |
| 工程质量 | 依赖边界、race、格式、文档引用和 Python 类型检查已接入 CI。 | 扩展事件类型化、线上出口及异常退出验收。离线回归见[工程 TODO](../TODO.md)。 |

### 当前边界

- 一个服务实例对应一个受信任工作区；所有会话共享工作目录、SQLite 和默认配置。模型和审批模式可按会话覆盖。
- SQLite 保存近期事件、排队工作、插话、消息、trace 与终态。审批、提问的回复通道只在原轮次存活期间有效。
- 单个静态 Bearer Token，持有者可访问该实例全部会话和模式设置；没有租户、RBAC 或按工作区的资源归属。
- 浏览器、MCP 和 shell 仍是外部进程；沙箱是否生效取决于平台后端和配置。

### 配置与兼容性

- `sandbox.mode` 默认为 `workspace-write`，`require` 默认为 true。Shell、Git、浏览器和 stdio MCP 共用执行层。Windows 没有 OS 后端。显式选择 off 会关闭隔离，require=false 只允许后端缺失时告警降级。no_network=true 时必须有后端。
- Linux 需要 bwrap 和 prlimit。运行环境仅挂载系统运行目录、工作区和显式写目录，隔离 PID 与 IPC。单进程限制为 600 秒 CPU、512 MiB 文件、1024 个文件描述符。部署者另行设置容器内存和进程总量。
- `web.browser_egress_isolated` 是部署者对外部网络隔离的声明。启用前应在浏览器所在网络阻断私网、回环和元数据访问，覆盖 DNS、重定向和页面脚本。未声明时默认仅允许关闭浏览器。显式设置 `permissions.allow_private_net=true` 会允许访问私网。截图仅写工作区内尚不存在的 PNG 文件。
- profiles 中可用 `requires_api_key: false` 和显式 base_url 配置免密 OpenAI 兼容端点。Anthropic 的 `thinking_budget` 为零时不开启手动思考，启用时最少 1024 且小于 max_tokens。o 系列可设置 `reasoning_effort`。
- `prices_per_million` 可覆盖 input、output、cache_read、cache_write 四项美元单价，配置时请完整填写。未配置的未知模型按 15、75、15、18.75 估算。内置估算沿用 c075e8b 价格表，不代表最新报价。
- 子任务 front matter 可指定同一提供方的 `model`、`allowed_tools` 和 `max_turns`。省略白名单时继承父级，空数组禁用全部工具。默认 15 步，max_subagent_depth=0 禁用委派。
- 后台委派继承有效模式、只读限制、工具交集和模型选择。后台任务与父会话共享工作区和根轮次预算，分开记录用量，不能使用父轮次的审批或问答回调。Runtime 关闭时取消并等待后台代理退出。删除空闲父会话会递归取消并等待后台后代，关闭对应的浏览器与 shell。子会话历史和独立 fork 保留。若有单独恢复且正在使用的子会话，删除可能返回 busy。
- `agent.max_parallel_agents` 为每个根轮次的活跃子代理上限，默认和零值均为 4。同步、后台和嵌套代理都占用名额，达到上限时立即返回工具错误。独立根轮次互不占用。
- `agent.max_cost_usd` 为零时不限制费用。正值时，同一任务树一次只允许一个模型请求（含自动压缩），按返回的用量估算扣费后放行下一次。单次请求可能超额。同步用量已计入父 trace，后台用量查各自的 trace。汇总时不要重复累加同步子任务。

### 后台代理工具

| 工具 | 参数与约束 |
|---|---|
| `list_agents` | 列出直接子代理的 `agent_id`、profile、状态及待答问题。 |
| `wait_agent` | 传 `agent_id` 和可选的 `timeout_ms`，等待终态或问题。超时返回 `timed_out=true`，任务继续。完成后读取当前分支末尾的助手正文，不返回思考内容。 |
| `ask_parent` | 仅后台代理可传 `question`。每个代理同时只能有一个待答问题，等待受轮次超时和取消约束。 |
| `answer_agent` | 传 `agent_id`、`question_id`、`answer`，只接受一次。按写操作审批。 |
| `send_agent` | 传 `agent_id` 和 `message`，复用空闲子会话。模型还需有 `spawn_agent` 工具权限。沿用原始限制，与当前父级和 profile 权限取交集。 |
| `cancel_agent` | 传 `agent_id` 请求取消。按写操作审批。 |

工具通过当前轮次确定父会话。模型发起的后续任务计入本次父轮次预算，TUI 手动追加沿用原委派预算。后台报告可从 SQLite 恢复，问题和追加任务所需的授权范围保存在内存。重启后无法向旧代理发送新任务。单次 CLI 拒绝后台启动和后台追加。

### 执行环境与验收

**默认策略**　保留 workspace-write 和 require=true。工作区写权限适用于受保护的子进程，不保证任意文件读取受限。macOS 已取消对系统临时目录的通用写入授权。需要临时文件的工具应使用工作区内专用目录。doctor 会尝试通过已启用的后端启动短命令。容器中即使安装了 bwrap，内核仍可能拒绝创建命名空间，应在目标环境复跑下列检查。

~~~sh
goru doctor
GORU_REQUIRE_NATIVE=1 go test -count=1 -v ./internal/sandbox
~~~

**Windows**　缺少可验证的原生文件和网络隔离时，默认拒绝 Shell、Git、浏览器 CLI 和 stdio MCP 的受保护命令。进程树清理不能代替目录访问控制。需要执行这些命令时，可把服务部署在通过上述检查的 Linux 虚拟机中，并将工作目录和凭据保留在该虚拟机内。Windows CI 检查缺失后端时的拒绝行为，原生沙箱和完整进程树验收仍待实施。

**Worker**　同一工作区的审批、取消和连接由当前服务持有，继续使用进程内 Worker。SQLite 模式下，serve 在数据库旁按工作区路径取得排他文件锁，再启动队列恢复。重复进程退出，进程结束后系统释放锁，无须删除锁文件。仅支持本地文件系统，不提供分布式协调。不同信任域分别使用独立虚拟机或容器、系统身份、工作区、配置与数据目录、凭据、令牌及网络策略。禁止把同一实例的不同会话分给互不信任的用户。

**浏览器**　在 macOS 安装 Chrome 并将 agent-browser 0.45.0 加入 PATH 后，从仓库根目录运行 [scripts/test-chrome.sh](../scripts/test-chrome.sh)。脚本启动临时 Chrome 配置和随机本机调试端口，测试使用短路径 HOME，避免 Unix 套接字长度超限。Seatbelt 内的客户端通过 CDP 验证本地跳转、文本、截图和关闭。浏览器进程在沙箱外，测试显式允许回环访问。生产环境应将浏览器单独隔离并限制调试端口，另验收出口、下载和异常退出回收。

### 产品能力缺口

| 能力域 | 缺口 | 排期 |
|---|---|---|
| 代码理解与编辑 | LSP、Tree-sitter/AST、多文件原子 Patch/Unified Diff、Git worktree/PR | P1/P2 |
| 终端与执行 | PTY、stdout/stderr 实时流、Windows 原生沙箱 | P1/P2 |
| 记忆与检索 | 跨会话长期记忆、语义/混合索引 | P1/P2 |
| MCP 与扩展 | Resources/Prompts/Roots/Sampling/Elicitation、`tools/list_changed`、OAuth 2.1、插件 Manifest/权限/版本 | P1/P2 |
| 多模态与业务闭环 | 通用资源内容块、内置 DOCX/XLSX/PPTX/PDF 解析、浏览器异常回收和接管、定时任务 | P1/P2 |
| 模型与可观测性 | Gemini/Bedrock/Vertex、OTel、跨实例指标、多租户/RBAC/审计导出 | P2 |

## Manus 与 ChatGPT 能力对照

| 参考能力 | 在 Goru 中的归属 | 交付顺序 |
|---|---|---|
| ChatGPT 后台任务、Manus Cloud Computer | **核心运行时**保存任务状态、审批、预算、执行记录和稳定的任务 ID。**独立 worker**承接长时间执行，调度器按计划或事件入队，通知交给外部集成。TUI 可按 ID 查看或取消。 | P0 先做到结束浏览器连接后任务继续、重连可见、可取消，且重启后能查询终态。P1 加计划任务和事件触发。 [ChatGPT Scheduled Tasks](https://help.openai.com/en/articles/10291617-scheduled-tasks-in-chatgpt)、[Manus 功能](https://manus.im/features) |
| ChatGPT Canvas | **核心契约**保存可寻址产物、修订和补丁，支持并发修改检测。**Web 前端**提供 Markdown、代码和 Diff 的并列视图、选区编辑及版本恢复。TUI 用已有 Diff 和编辑器入口。特定文档类型的生成、转换和预览可由工具插件扩展。 | P0 先建产物契约。P1 做可编辑 Markdown/代码产物，P2 再评估实时多人协作和复杂排版。 [OpenAI Canvas](https://academy.openai.com/public/clubs/work-users-ynjqu/resources/canvas) |
| ChatGPT Agent 浏览器、Manus Browser Operator | **核心工具接口**承载会话身份、授权、取消、接管和产物。**浏览器 worker**可使用不同后端，个人标签页接管需要用户主动连接的桌面或浏览器扩展。搜索、抓取和浏览器控制各自保留适用入口。 | P1 先隔离并回收浏览器会话，再交付截图、下载和临时用户接管。P2 评估本机标签页连接。 [ChatGPT agent](https://openai.com/index/introducing-chatgpt-agent/)、[Manus 功能](https://manus.im/features) |
| Manus Wide Research、ChatGPT 联网研究 | **核心执行能力**提供有限的并发子任务、总预算、取消、来源记录和可复现产物。研究拆解、事实核对和报告模板适合 **技能**，搜索服务和数据库适合 **工具或 MCP**。 | P1 先做保留 URL、标题和访问时间的引用记录，P2 再启用带并发上限的批量研究。 [Manus Wide Research](https://help.manus.im/en/articles/11960169-what-is-wide-research) |
| 办公自动化与项目知识 | **技能**声明何时使用工作流和如何验收。**工具或独立文档服务**生成 DOCX/XLSX/PPTX/PDF。**MCP**接入有独立身份授权的办公应用。项目资料归工作区，模型按任务检索。 | P1 先交付办公文件闭环和少量明确授权的连接器。P2 再加项目检索、版本化模板和团队共享。 |

首批产品验收用两条工作流。Web 用户提交一个生成报告的任务，离开页面后能找回审批、进度和版本化产物。TUI 用户在同一套引擎上修改仓库，能查看计划、Diff 和测试结果，并从已有会话继续。

## Web 运行时首批交付

| 接口 | 契约 |
|---|---|
| `POST /api/v1/sessions/{id}/prompt` | `wait: false` 返回 `202` 和 `trace.turn_id`。引擎工作与 HTTP 请求或 WebSocket 连接的结束解耦。运行记录写入成功后才接受任务，可以用现有 `/cancel` 取消。 |
| `GET /api/v1/sessions/{id}/queue` | 返回 steering 和 followup。排队轮次的 item.id 即 trace.turn_id。 |
| `DELETE /api/v1/sessions/{id}/queue/{itemID}` | 撤回待执行项，返回 removed。已开始的轮次使用 /cancel。 |
| `POST /api/v1/sessions/{id}/queue/clear` | 清空待执行项。撤回的排队轮次记为 finished，stop_reason 为 cancelled。 |
| `POST /api/v1/sessions/{id}/runs/{turnID}/retry` | SQLite 租约过期并归档后可显式重试，需新 Idempotency-Key。返回 202 和新的 trace.turn_id。 |
| `GET /api/v1/sessions/{id}/runs/{turnID}` | 查询接受时间、运行状态和已记录的终止原因。正常关闭时取消活动轮次并等待写入终态。默认 SQLite 在进程重启后仍可查询。上一实例中未记录终态的轮次显示 `interrupted`，后续可以由用户发起新轮次。 |
| `GET /api/v1/sessions/{id}/state` | 返回 `busy`、`active_turn_id`、`last_seq`、待审批、待回答，以及最新运行记录和已持久化的轮次摘要。 |
| `GET /api/v1/sessions/{id}/events` | SSE 使用 `Last-Event-ID` 续传。服务端按实际发布顺序分配每个会话的游标，覆盖提问和计划等事件。 |
| `GET /api/v1/sessions/{id}/ws` | 同源连接可以传入 `last_seq`。服务先重放缓冲内事件，再发送 `session_state` 和实时事件。游标失效时收到 `resync_required`。嵌入式 Web Terminal 通过 `POST /api/v1/sessions/{id}/ws-ticket` 取得 30 秒内有效的单次连接凭证。 |
| `DELETE /api/v1/sessions/{id}` | 空闲会话删除成功返回 204，运行中返回 409。不会删除工作区文件。 |
| `POST /api/v1/model` 和 `POST /api/v1/mode` | JSON 中指定已有 session_id，分别配置 provider/model 或 mode。已开始的轮次保留原设置。 |

HTTP prompt 的 queue_mode 默认 reject，忙时返回 409。传 `{"prompt":"整理结论","queue_mode":"enqueue","wait":false}` 时，空闲立即启动，忙时返回 202 并保存 queued 轮次。按入队顺序执行，出队时采用当时的模型和权限设置。取消当前轮次不会取消后续显式排队项。queue_mode 为 steer 时只接受文本，不支持 wait=true、图片、Schema 和幂等键，语义同 /steer。旧版 /followup 仍在上一轮成功后消费。内嵌 Web 显式发送 enqueue。旧 WebSocket 客户端省略模式时保留忙时插话行为。

中断重试会在当前会话新开一轮，使用原始提示词、图片和 Schema。请先核对已经生效的写操作。原轮次保留 interrupted，已领取的轮次不会自动重放。租约未过期、缺少原始请求或使用内存存储时返回 409。已中断请求在会话删除前保留于 SQLite，按敏感数据管理。

prompt 可带 `Idempotency-Key`。同会话同键重试复用 turn_id，内容不同返回 409。每个会话同时只执行一个任务，可显式排队，服务内有 8 个执行槽。SQLite 写入任务后才受理，Worker 领取后每 15 秒续租，租约 60 秒。重启后恢复未领取任务。已领取任务中断后不重放工具副作用，租约过期后清除占用。单个 SQLite 工作区只运行一个服务实例。

SSE 与 WebSocket 先查 512 条内存记录，较早游标从持久日志恢复，每会话约 8192 条。历史快照返回 last_seq 和 draft。待审批、提问以 session_state 为准，重复或过期回复返回 409。JSON 上限 1 MiB，prompt 为 2 MiB。单实例每秒最多 128 次请求或命令，其中 prompt、retry、reload 和 compact 合计 12 次。HTTP 超限返回 429。

prompt、turn.run 和 session/prompt 可带 output_schema，Go SDK 提供 RunStructured，Python run_turn 支持 output_schema。CLI 仍支持内联 Schema 或文件。引擎在首次验证失败后带错误信息纠正一次，最终答案通过校验后才输出。

这一批还让项目技能遵循工作区信任，CLI 和 TUI 显示技能来源。`read_skill_resource` 支持按需读取技能目录中不超过 128 KiB 的 UTF-8 文件。`agent-browser` 的默认会话和可选标签按运行时实例及 Goru 会话分配，已用本机 Chrome 和 `agent-browser` 0.45.0 验证同名标签下的 Cookie 隔离。托管浏览器后端、异常退出回收、网络出口和用户接管继续按 P1 验收。Windows 路径匹配和沙箱测试已修正，CI 已接入 `windows-latest` 测试任务；原生 Windows 打包和沙箱后端验收仍待完成（T19 已完成缺失后端告警，原生验收另见 C07）。

## 文件与月结报告

文件路由默认关闭。通过环境注入固定 GORU_SERVE_TOKEN，运行 `goru serve --files --workspace /srv/work`。HTTP 使用 Authorization Bearer，Web Terminal 可通过 URL 片段 #token=... 初始化，凭据留在该站点的浏览器本地存储。禁止将工作区给不同租户共用。持有服务令牌的用户能访问该实例下的所有会话和模式设置。

| 接口 | 契约 |
|---|---|
| POST /api/v1/sessions/{id}/uploads/register | JSON 示例 `{"path":"inputs/sales.xlsx","sha256":"完整的64位十六进制摘要"}`。仅支持 inputs 直属普通文件。返回 201 和输入记录。下载使用快照，工具读取挂载路径，平台须维持源文件不变。 |
| DELETE /api/v1/sessions/{id}?purge_files=true | 需启用认证文件服务。删除会话后仅清理内容未变的托管上传及其空目录。204 响应头 Goru-Retained-Uploads 记录跳过或清理失败的托管项数。保留挂载源文件和所有用户工作区输出。省略参数不清理磁盘。 |
| POST /api/v1/sessions/{id}/uploads?name=sales.csv | 会话需已存在。请求体为原始字节，文件名用 URL 编码。201 返回输入记录和相对路径。只读模式拒绝上传。 |
| GET /api/v1/sessions/{id}/artifacts | 返回 artifacts 数组。输入和输出默认每会话合计 32 个，单个默认最多 8 MiB。重复发布生成新 ID。 |
| GET /api/v1/sessions/{id}/artifacts/{artifact} | 按记录读取快照字节，ETag 为带引号的 SHA-256。Web 面板以纯文本预览前 64 KiB 的 md、txt、csv、json、log 文件。 |

上传文件在工作区的独立 goru-upload- 目录下。publish_artifact 是写风险工具，可将工作区内已有普通文件复制成输出快照。所有会话共享工作区，因此只在同一信任域内使用。CLI 的 `goru sessions delete` 会清除数据库内的产物；HTTP DELETE 提供相同的数据库清理。默认保留磁盘文件。显式 purge_files 只处理托管上传，生成目录由部署方管理。快照、日志和 SQLite 均应按敏感数据管理。文件回退仅跟踪内置编辑工具。

### 可选 Office MCP

运行 `python3.13 -m venv /usr/local/goru-office` 与 `/usr/local/goru-office/bin/python -m pip install -r examples/office/requirements.txt`。以下为用户配置片段，请将三个绝对路径替换为实际值。最后一个参数必须与服务工作区相同。只启用审核过的本地进程，MCP 子进程默认只继承基础变量，额外变量写在服务的 env 中。Linux 请将程序和依赖放在沙箱可见的系统目录或工作区内。

```json
{
  "mcp_servers": {
    "office": {
      "enabled": true,
      "command": "/usr/local/goru-office/bin/python",
      "args": ["-I", "/usr/local/goru/examples/office/server.py", "/srv/work"],
      "require_confirmation": true
    }
  }
}
```

在 Web Terminal 上传 UTF-8 CSV，包含 team、amount、status 三列。要求 Agent 对上传路径调用 mcp__office__settlement，再分别对两个返回路径调用 publish_artifact。默认 ask 模式逐次审批。插件把 paid 退款合计到团队净额，排除 pending，拒绝未知状态、超过两位小数的金额以及不安全的团队名。输出为带公式和图表的 XLSX 与含来源路径和摘要的 DOCX。该样例不解析用户上传的二进制 Office 文件。

## P0 上线基础

1. **持久化任务控制。** 首批交付同源 WebSocket、审批安全渲染、内存重放、待交互恢复和运行终态查询。当前已实现单实例队列、请求幂等键、任务租约和跨重启事件，下一步验证独立进程调度。验收覆盖进程退出、队列恢复、取消、重复提交和执行幂等。
2. **执行与数据边界。** 先按信任域部署独立服务实例，分离配置、密钥、SQLite、文件和浏览器资源。租户身份与会话、工具、产物授权随后接入。校验 worker 生命周期、限流、退出和配额。工作区路径与回退先关掉审计缺口，并补齐 Windows 原生打包/沙箱验收（测试任务已接入 CI）。 [工程 TODO](../TODO.md)
3. **资源与产物。** 提供限额、任务截止时间、会话预算、上传清理和独立租户授权。办公和浏览器共用产物通道。验收覆盖流式大文件、并发上传、会话归属和清理。

## P1 办公、浏览器与 Coding CLI

1. **技能包与 Office。** 沿用现有工作区信任、技能来源和资源读取能力。在 CSV 月结示例基础上扩展 DOCX/XLSX 的读写路径和真实文件回归，再做 PPTX/PDF、文档预览及大文件回退。技能描述工作流，文件工具负责解析、生成和验证，产物通道负责交付。参考 [Agent Skills 规范](https://agentskills.io/specification)。
2. **浏览器会话。** 在会话名称隔离基础上限制输出和生命周期。云端在 worker 层实施网络出口和浏览器进程隔离。之后接截图、下载、表单提交授权和用户接管。验收覆盖 Cookie 隔离、并行会话、取消与资源清理。参考 [agent-browser 命令参考](https://agent-browser.dev/commands)。
3. **远程 MCP。** 先做连接管理与按工作区保存凭据，再支持资源元数据发现、授权服务器发现、PKCE、资源绑定、续期和撤销。第一个端到端验收使用模拟授权服务器，之后再接入用户授权的办公服务。参考 [MCP 授权规范](https://modelcontextprotocol.io/specification/2025-11-25/basic/authorization)。
4. **Coding CLI。** 完成会话恢复、审批 diff、计划视图、显式排队和回退结果，覆盖本地 TUI、非交互和 ACP。将代码诊断和测试结果接入工具层。

## P2 扩展管理与对外契约

1. 给用户插件引入清单、命名空间、版本和权限，保留兼容的本地 JS/TS 加载路径。先支持本地安装、启停与 MCP 重载恢复，再建设工作区级 Web 管理和扩展来源管理。
2. 对齐 Go SDK 和 Python SDK 的交互、逐轮配置及诊断接口，稳定 HTTP/RPC 事件契约。
3. 完成任务指标、审计导出、故障定位、运维手册和多节点执行前的容量压测。

### 文件容量与服务探针

配置 files.max_upload_bytes 控制上传、挂载注册和发布，files.max_session_artifacts 控制会话内输入输出总数。0 使用默认值，负值无效，单文件配置最多 1 GiB。/api/v1/doctor 的 file_limits 返回生效值。文件在内存中读取并由存储层保存完整快照，按并发数预留内存及磁盘。编辑、回退和 TUI 导出的上限仍为 8 MiB。

GET /healthz 检查 HTTP 存活。GET /readyz 检查服务未关闭、引擎已初始化、SQLite 可连接、工作区允许创建和删除临时文件，以及每个配置了 required=true 的 MCP 能列出工具。成功返回 200，未就绪返回 503。两个端点免认证且无正文，建议仅对内部探针开放。就绪检查不验证模型凭据或远端推理。原 /health 保留。

### 运行指标与请求关联

设置服务令牌后用 Bearer 访问 GET /metrics。未配置令牌时不注册此路由。每个实例独立统计，进程重启后计数器重新累计。队列深度直接读取当前工作区。

| 指标 | 含义 |
|---|---|
| goru_active_turns | 进入执行阶段的 Web 轮次，含等待审批的轮次 |
| goru_queue_depth | 等待执行的 followup 数量，不含 steer |
| goru_llm_request_duration_seconds | Web 主轮次每步模型调用耗时，按 provider、model 输出 sum 和 count，含提供商内部重试 |
| goru_llm_tokens_total | 按 provider、model 和 type 汇总模型上报用量，缓存和推理项可能与输入输出重叠 |
| goru_tool_calls_total | 从结束轮次的工具记录按 tool、status 汇总 |

服务在 stderr 写 JSON 轮次日志。通过 X-Request-ID 传入 1 到 128 位字母、数字、下划线、点、冒号或连字符。缺失、非法或命中脱敏规则时重新生成。HTTP 返回同名响应头。排队和执行日志可按 request_id、session_id、turn_id 关联。WS 同一连接复用握手请求 ID。

### Python 异步接入

在仓库根目录执行 `python -m pip install './sdk/python[async]'`。同步客户端仍可无依赖使用。异步 run_turn 默认 wait=False。长连接提前退出时用 aclosing 释放连接。重连时传入最后成功处理的 seq。审批和提问可在另一协程调用 approve 和 answer。

```python
from contextlib import aclosing
from goru_sdk import AsyncGoruHTTPClient

async def submit(url, token, sid, prompt, key, cursor):
    async with AsyncGoruHTTPClient(url, token) as api:
        reply = await api.run_turn(sid, prompt, queue_mode="enqueue", idempotency_key=key)
        tid = reply["trace"]["turn_id"]
        async with aclosing(api.stream_events(sid, str(cursor))) as events:
            async for event in events:
                if event.get("turn_id") == tid and event["type"] == "done":
                    return await api.run_status(sid, tid)
```
