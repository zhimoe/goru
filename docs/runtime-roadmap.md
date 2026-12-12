# Goru Cloud Web 与 Coding CLI 路线图

Cloud Web 面向远程工作区，Terminal TUI 面向开发者的本地仓库。两个入口共用模型、工具、权限和会话引擎。桌面 sidecar 的专有事项见 [GUI 客户端路线图](gui-kernel-plan.md)。

## 当前能力和缺口

| 能力 | 当前实现 | 主要缺口 |
|---|---|---|
| 云端执行 | `goru serve` 提供 HTTP、SSE、WebSocket 和内嵌 Web Terminal。同一实例共享工作目录、模型、权限配置、凭据和 SQLite。 | 租户身份与资源归属，按工作区隔离的 worker 和网络出口，配额、部署探针、进程重启后的作业恢复。当前部署边界是一个实例对应一个受信任工作区。 |
| 会话与交互 | 会话持久化、流式事件、插话、取消、工具审批、提问和会话分叉。 | 可取消的消息队列、跨重启事件重放和请求幂等。 |
| Coding CLI | Bubble Tea TUI、非交互输出、ACP，以及文件编辑、搜索、Shell、Git、审计和回退。 | 可交互会话选择及恢复、计划和文件改动视图、工作区目录保护与回退可靠性、Windows 验收和编辑器诊断。 |
| Office | 技能发现、上传、文本预览、产物发布与下载、CSV 月结 MCP 样例。 | Office 技能包、通用文档和表格读写、可视预览、更多样例文件回归。需要分别验证 DOCX、XLSX、PPTX 和 PDF 输出。 |
| MCP | stdio、Streamable HTTP、静态请求头、延迟工具发现、工具开关及审批。 | OAuth 授权发现和续期、按工作区存储凭据、资源和 prompts、可操作的连接状态与配置界面。 |
| 浏览器 | `browser` 调用外部 `agent-browser`，支持打开、可访问性快照、点击、表单、截图和 JavaScript。 | 已按实例和会话分配名称，仍需回收浏览器进程。`open` 的 URL 检查覆盖初始入口，云 worker 仍需要独立的出口策略。产品还需要截图/下载产物、交互审批和用户接管。 |
| 用户扩展 | 本机及受信任项目目录里的 JS/TS 插件可注册工具、钩子和 TUI 命令。用户可配置额外技能目录。重名检查、重载失败保留原 JS/TS 插件已有回归。 | 插件清单、稳定 ID 与 API 版本、启停、权限声明、扩展安装历史和 MCP 失败恢复。 |
| SDK 与可观测性 | Go SDK 可注册工具、注入模型并运行轮次。Python SDK 支持 HTTP 或 stdio RPC。可查询追踪和审计。 | Go SDK 补齐会话和回退，Web/RPC/SDK 统一轮次选项、结构化输出、预算、错误和遥测。 |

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
| `GET /api/v1/sessions/{id}/runs/{turnID}` | 查询接受时间、运行状态和已记录的终止原因。正常关闭时取消活动轮次并等待写入终态。默认 SQLite 在进程重启后仍可查询。上一实例中未记录终态的轮次显示 `interrupted`，后续可以由用户发起新轮次。 |
| `GET /api/v1/sessions/{id}/state` | 返回 `busy`、`active_turn_id`、`last_seq`、待审批、待回答，以及最新运行记录和已持久化的轮次摘要。 |
| `GET /api/v1/sessions/{id}/events` | SSE 使用 `Last-Event-ID` 续传。服务端按实际发布顺序分配每个会话的游标，覆盖提问和计划等事件。 |
| `GET /api/v1/sessions/{id}/ws` | 同源连接可以传入 `last_seq`。服务先重放缓冲内事件，再发送 `session_state` 和实时事件。游标失效时收到 `resync_required`。嵌入式 Web Terminal 通过 `POST /api/v1/sessions/{id}/ws-ticket` 取得 30 秒内有效的单次连接凭证。 |

实时重放缓冲和待审批状态属于当前进程。持久化的运行记录可用于查询终态。跨重启继续执行、持久化事件、队列、计划触发和重试策略是后续工作。SQLite 对应一个活跃的服务实例，租户数据和 worker 隔离仍待实现。

这一批还让项目技能遵循工作区信任，CLI 和 TUI 显示技能来源。`read_skill_resource` 支持按需读取技能目录中不超过 128 KiB 的 UTF-8 文件。`agent-browser` 的默认会话和可选标签按运行时实例及 Goru 会话分配，已用本机 Chrome 和 `agent-browser` 0.45.0 验证同名标签下的 Cookie 隔离。托管浏览器后端、进程回收、网络出口和用户接管继续按 P1 验收。Windows 路径匹配和沙箱测试已修正，原生 Windows CI 仍待运行。

## 文件与月结报告

文件路由默认关闭。通过环境注入固定 GORU_SERVE_TOKEN，运行 `goru serve --files --workspace /srv/work`。HTTP 使用 Authorization Bearer，Web Terminal 可通过 URL 片段 #token=... 初始化，凭据留在该站点的浏览器本地存储。禁止将工作区给不同租户共用。持有服务令牌的用户能访问该实例下的所有会话和模式设置。

| 接口 | 契约 |
|---|---|
| POST /api/v1/sessions/{id}/uploads?name=sales.csv | 会话需已存在。请求体为原始字节，文件名用 URL 编码。201 返回输入记录和相对路径。只读模式拒绝上传。 |
| GET /api/v1/sessions/{id}/artifacts | 返回 artifacts 数组。输入和输出共享每会话 32 个记录限额，单个最多 8 MiB。重复发布生成新 ID。 |
| GET /api/v1/sessions/{id}/artifacts/{artifact} | 按记录读取快照字节，ETag 为带引号的 SHA-256。Web 面板以纯文本预览前 64 KiB 的 md、txt、csv、json、log 文件。 |

上传文件在工作区的独立 goru-upload- 目录下。publish_artifact 是写风险工具，可将工作区内已有普通文件复制成输出快照。所有会话共享工作区，因此只在同一信任域内使用。删除会话会清除数据库内的产物，磁盘上的输入和生成目录由部署方管理。快照、日志和 SQLite 均应按敏感数据管理。文件回退仅跟踪内置编辑工具。

### 可选 Office MCP

运行 `python3.13 -m venv /opt/goru-office` 与 `/opt/goru-office/bin/python -m pip install -r examples/office/requirements.txt`。以下为用户配置片段，请将三个绝对路径替换为实际值。最后一个参数必须与服务工作区相同。只启用审核过的本地进程，MCP 子进程会继承宿主环境。

```json
{
  "mcp_servers": {
    "office": {
      "enabled": true,
      "command": "/opt/goru-office/bin/python",
      "args": ["-I", "/opt/goru/examples/office/server.py", "/srv/work"],
      "require_confirmation": true
    }
  }
}
```

在 Web Terminal 上传 UTF-8 CSV，包含 team、amount、status 三列。要求 Agent 对上传路径调用 mcp__office__settlement，再分别对两个返回路径调用 publish_artifact。默认 ask 模式逐次审批。插件把 paid 退款合计到团队净额，排除 pending，拒绝未知状态、超过两位小数的金额以及不安全的团队名。输出为带公式和图表的 XLSX 与含来源路径和摘要的 DOCX。该样例不解析用户上传的二进制 Office 文件。[实测与复跑](cli-fieldtest.md)给出验收边界。

## P0 上线基础

1. **持久化任务控制。** 首批交付同源 WebSocket、审批安全渲染、内存重放、待交互恢复和运行终态查询。接下来增加持久化队列、创建请求幂等键、任务租约、跨重启事件和调度状态。验收覆盖进程退出、队列恢复、取消、重复提交和执行幂等。
2. **执行与数据边界。** 先按工作区部署独立 worker，分离配置、密钥、SQLite、文件和浏览器资源。租户身份与会话、工具、产物授权随后接入。校验 worker 生命周期、限流、退出和配额。工作区路径与回退先关掉审计缺口，并补齐 Windows 原生 CI。 [工程审计](../工程审计.md)
3. **资源与产物。** 提供限额、任务截止时间、会话预算、上传清理和独立租户授权。办公和浏览器共用产物通道。验收覆盖流式大文件、并发上传、会话归属和清理。

## P1 办公、浏览器与 Coding CLI

1. **技能包与 Office。** 沿用现有工作区信任、技能来源和资源读取能力。在 CSV 月结示例基础上扩展 DOCX/XLSX 的读写路径和真实文件回归，再做 PPTX/PDF、文档预览及大文件回退。技能描述工作流，文件工具负责解析、生成和验证，产物通道负责交付。参考 [Agent Skills 规范](https://agentskills.io/specification)。
2. **浏览器会话。** 在会话名称隔离基础上限制输出和生命周期。云端在 worker 层实施网络出口和浏览器进程隔离。之后接截图、下载、表单提交授权和用户接管。验收覆盖 Cookie 隔离、并行会话、取消与资源清理。参考 [agent-browser 命令参考](https://agent-browser.dev/commands)。
3. **远程 MCP。** 先做连接管理与按工作区保存凭据，再支持资源元数据发现、授权服务器发现、PKCE、资源绑定、续期和撤销。第一个端到端验收使用模拟授权服务器，之后再接入用户授权的办公服务。参考 [MCP 授权规范](https://modelcontextprotocol.io/specification/2025-11-25/basic/authorization)。
4. **Coding CLI。** 完成会话恢复、审批 diff、计划视图、显式排队和回退结果，覆盖本地 TUI、非交互和 ACP。将代码诊断和测试结果接入工具层。

## P2 扩展管理与对外契约

1. 给用户插件引入清单、命名空间、版本和权限，保留兼容的本地 JS/TS 加载路径。先支持本地安装、启停与 MCP 重载恢复，再建设工作区级 Web 管理和扩展来源管理。
2. 补齐 Go SDK 和 Python SDK 的会话、产物、交互和诊断接口。稳定 HTTP/RPC 事件契约，并将 headless 已有的 JSON Schema 输出校验扩展到其他入口。
3. 完成任务指标、审计导出、故障定位、运维手册和多节点执行前的容量压测。
