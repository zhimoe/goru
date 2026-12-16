# 基于 zhimoe/mote 的 Local TUI 与 Cloud Web 文件分析平台架构与实施计划

> 历史草案。文中的接口、限额、依赖、时间估算与技术选型保留原提案表述，可能已过时。实施前请查阅[当前方案](../2026-12-15-cloud-agent.md)和 [Web API](../../web-api.md)。

> 2026-12-16 更新：Windows 原生 OS 沙箱为明确非目标，不做也不排期；相关历史设想不再执行。

> **适用版本基准**：`zhimoe/mote` v2.0.2（纯 Go 单仓库 Agent 平台，基于 Google ADK for Go v2 与 Bubble Tea v2）
> **目标形态**：一套核心引擎同时支撑 **Local TUI Agent** 与 **Cloud Web 文件上传对话分析平台**
> **前置合规提醒**：截至调研日，`zhimoe/mote` GitHub 仓库未声明开源 License（`license: None`）。在进入商用或对外分发前，必须先联系作者确认授权方式。

---

## 1. 总体架构与职责边界

设计该系统的第一原则是：**不要把多租户控制面硬塞进 Mote 内核**。

Mote 的本质是“单工作区执行沙箱”（Single-Workspace Execution Kernel），它已经把模型调度、工具执行、权限审批、SQLite 持久化、SSE/WS 断线重连和基础文件产物契约封装好了。将其用于云端多用户场景时，正确做法是由 **Web 平台层（Python/JS 业务控制面 + 容器调度 + 对象存储）** 负责多租户隔离与调度，把每个 `mote serve` 实例作为受控的单租户/单工作区执行单元来运行。

```mermaid
flowchart TB
    subgraph Client["前端与本地入口"]
        WebUI["Web 前端 (React / Next.js)\n对话 / 上传 / 富文档预览 / 审批卡片"]
        LocalTUI["本地开发者终端\nmote TUI / -p / ACP"]
    end

    subgraph ControlPlane["Web Agent 平台控制面 (Python FastAPI 或 Node BFF)"]
        Auth["用户认证 / RBAC / 配额限流"]
        Gateway["有状态流式网关\nHTTP / SSE / WS 代理"]
        FileSvc["文件服务\nPresigned URL / 产物归档"]
        Scheduler["沙箱编排器\n容器启停 / 路由表 / 空闲回收"]
    end

    subgraph Infra["基础设施与存储"]
        PG[("PostgreSQL\n用户 / 会话归属 / 账单")]
        Redis[("Redis\nsession_id 路由 / 分布式锁")]
        OSS[("对象存储 S3 / OSS\n上传文件 / 生成产物 / SQLite 快照")]
    end

    subgraph Sandbox["隔离执行沙箱 (Docker / K8s / MicroVM，一租户一实例)"]
        Mote["mote serve --files\n单工作区 Agent 内核 + SQLite"]
        MCP["业务分析 MCP 套件 (Python)\nPDF/Office 解析 + pandas/图表"]
        WorkDir[("独立挂载工作区\n/workspace")]
    end

    WebUI --> Auth
    Auth --> Gateway
    Auth --> FileSvc
    Gateway <--> Redis
    Gateway <-->|"HTTP + SSE (内部随机 Token)"| Mote
    FileSvc <--> OSS
    FileSvc -->|"按需同步/挂载"| WorkDir
    Scheduler <--> PG
    Scheduler <--> Redis
    Scheduler -->|"动态启停 / 出口网络策略"| Sandbox
    Mote <-->|"stdio / local HTTP"| MCP
    Mote <--> WorkDir
    MCP <--> WorkDir
    LocalTUI -.->|"共用同一套内核与 MCP/Skills"| MCP
```

### 职责分层总表

| 架构层级 | 负责组件 | 核心职责 | 明确不负责的事项 |
| :--- | :--- | :--- | :--- |
| **Agent 执行内核** | `zhimoe/mote` (Go) | LLM 调度、工具执行、审批流、子代理、会话事件流、单工作区 SQLite 持久化、OS 沙箱 | 多租户鉴权、跨容器路由、对象存储管理、SaaS 计费 |
| **业务工具扩展层** | Python MCP 套件 | PDF/DOCX/XLSX/PPTX 解析、pandas 数据清洗与统计、图表/报告生成 | 会话管理、用户鉴权、流式推送 |
| **Web 平台控制面** | FastAPI (Python) 或 Node BFF | 用户登录与 RBAC、会话归属校验、大文件上传与预览、配额计费、有状态流式代理 | 重复造 LLM 工具循环或上下文压缩引擎 |
| **基础设施层** | Docker / K8s / Firecracker + S3 + VPC | 租户级容器与工作区隔离、网络出口白名单（防 SSRF）、空闲回收与快照恢复、监控日志采集 | 业务审批逻辑与对话状态解析 |

---

## 2. 第一部分：Mote（Agent 内核）需要补齐的功能与方案

以下能力属于 Agent 引擎自身短板，无论用于本地 TUI 还是云端沙箱均会遇到，按优先级分为 **P0（上线必改）**、**P1（核心体验）**、**P2（长期演进）**。

### G1（P0）：解除文件硬上限、支持外部挂载注册与磁盘清理

- **现状限制**：
  - `internal/transport` 上传接口与 `internal/tools/coding` 内置文件工具写死单文件 **8 MiB**、每会话输入+输出合计 **32 个文件**的硬上限。
  - `DELETE /api/v1/sessions/{id}` 仅清理 SQLite 中的会话与产物记录，**不会删除工作区磁盘上的 `mote-upload-*` 和输出文件**。
- **改造方案**：
  1. **限额配置化**：在 `internal/config` 中增加 `files.max_upload_bytes`（如默认 50 MiB，可配）、`files.max_session_artifacts`（如默认 128），替换 `internal/transport` 与 `internal/tools/coding` 中的硬编码常量。
  2. **外部文件引用注册接口**：新增 `POST /api/v1/sessions/{id}/uploads/register`，允许平台先将 S3 大文件同步至沙箱的 `/workspace/inputs/<file>`，再直接把相对路径与 SHA-256 注册为会话输入记录，避免大文件经控制面 HTTP 二次中转。
  3. **联动磁盘清理**：扩展 `DELETE /api/v1/sessions/{id}?purge_files=true`，在删除 SQLite 记录后安全清理该会话专属的 `mote-upload-<session_id>/` 与临时产物目录（严格校验路径在工作区根目录内，防止路径穿越）。
- **涉及模块**：`internal/config`、`internal/transport`、`internal/store`、`internal/tools/coding`。

### G2（P0）：同会话消息排队与中断恢复策略

- **现状限制**：
  - 同一会话同时仅接受一个活跃轮次，前端用户连续发送多条消息时无法自动排队，只能调用 `steer` 插话或等待结束。
  - 进程崩溃后，已领取但未结束的轮次被标记为 `interrupted`，不会自动续跑。
- **改造方案**：
  1. **每会话 FIFO 队列**：在 `internal/store` 的 SQLite 队列表中增加会话内顺序号，在 `POST /api/v1/sessions/{id}/prompt` 请求体新增可选字段 `queue_mode`（`reject` 保持兼容默认、`steer` 插话、`enqueue` 排队）。
  2. **队列管理端点**：新增 `GET /api/v1/sessions/{id}/queue` 与 `DELETE /api/v1/sessions/{id}/queue/{turnID}`，支持前端展示“排队中消息”并允许用户撤回。
  3. **明确的断点续跑契约**：保留写工具中断不自动重放的安全底线；新增 `POST /api/v1/sessions/{id}/runs/{turnID}/retry` 显式接口，供平台/前端在识别到 `interrupted` 状态后一键发起安全重试（携带新的 `Idempotency-Key`）。
- **涉及模块**：`internal/core`、`internal/store`、`internal/transport`。

### G3（P0）：云端运维探针、结构化日志与指标暴露

- **现状限制**：
  - 已有 `mote doctor` 与 `/api/v1/audit`，但缺少容器编排标准探针与 Prometheus 指标，平台难以自动感知容器健康度与负载。
- **改造方案**：
  1. **健康探针**：在 `internal/transport` 增加免 Token（或独立内网端口）的 `GET /healthz`（进程存活）与 `GET /readyz`（校验 SQLite 排他锁已获取、工作区可写、必要 MCP 已就绪）。
  2. **Prometheus 指标**：新增 `GET /metrics`，暴露核心指标：`mote_active_turns`、`mote_queue_depth`、`mote_llm_request_duration_seconds`、`mote_llm_tokens_total{provider,model,type}`、`mote_tool_calls_total{tool,status}`。
  3. **结构化日志关联**：统一输出 JSON 日志，强制透传平台注入的 `X-Request-ID` 以及 `session_id`、`turn_id`，便于云端日志系统（Loki/ELK）串联排查。
- **涉及模块**：`internal/transport`、`internal/core`、`internal/llm`。

### G4（P1）：文件对话分析工具链（采用 MCP 扩展，保持 Go 内核轻量）

- **现状限制**：
  - Mote 无内置 PDF / DOCX / XLSX / PPTX 解析器，仅在 `examples/office/` 提供一个 CSV 月结 Python MCP 样例。
- **方案设计（不污染 Go 内核，用标准化 Python MCP 套件补齐）**：
  在每个沙箱镜像中预置一套受控的 Python MCP 服务（配置 `require_confirmation: false` 给只读解析工具，`true` 给写/执行工具），供 Local TUI 与 Cloud 共享：
  1. **文档解析 MCP（`doc-parser`）**：
     - `inspect_file(path)`：返回文件类型、大小、页数/Sheet 列表、表头预览与编码，供 Agent 先探查再按需读取，避免一次性把几万行灌进上下文。
     - `read_pdf(path, pages, extract_tables)`：基于 `pdfplumber` / `pypdf` 按页提取文本与表格，附带页码坐标供引用溯源。
     - `read_spreadsheet(path, sheet, row_range)`：基于 `openpyxl` / `pandas` 读取 Excel/CSV 指定区域及数据类型摘要。
     - `read_docx(path)` / `read_pptx(path)`：按章节/幻灯片提取结构化 Markdown 与表格。
  2. **数据分析与产物生成 MCP（`data-analyst`）**：
     - `run_python_analysis(code, input_files)`：在沙箱子进程（`bwrap` + 内存/CPU 限制 + 禁用外网）中执行 `pandas`/`numpy`/`matplotlib`/`seaborn` 分析脚本，捕获 stdout、摘要统计与生成的图表/表格文件路径。
     - 分析完成后由 Agent 调用 Mote 内置的 `publish_artifact`，将生成的图表 PNG、清洗后的 CSV/XLSX 或分析报告发布为会话产物。
  3. **配套分析 Skill（`SKILL.md`）**：
     - 编写内置 `file-analysis/SKILL.md`，规范 Agent 的标准分析流程：先 `inspect_file` 探查结构 -> 制定分析计划 -> 分片读取或用 Python 脚本聚合计算 -> 生成可视化图表并 `publish_artifact` -> 回答时标注页码/Sheet/公式依据。

### G5（P1）：命令实时流式输出与外部进程回收

- **现状限制**：
  - `run_command` 缺少实时 stdout/stderr 流式推送，跑耗时 30 秒以上的 Python 分析脚本时前端长时间无反馈。
  - `agent-browser` 在异常退出后的进程清理与下载产物闭环尚未完善。
- **改造方案**：
  1. **工具进度事件流**：在 `internal/tools/coding` 中将子进程 stdout/stderr 按行节流（如每 200ms 批量发送）写入事件总线，SSE/WS 新增 `tool_output_delta` 事件，前端可折叠查看实时执行日志。
  2. **进程组与看门狗回收**：在 `internal/proc`（Linux 下结合 `PR_SET_PDEATHSIG` 与独立进程组 `PGID`）确保 `mote serve` 退出或会话被取消时，强制回收所有关联的 MCP 子进程、分析脚本进程与浏览器进程。

### G6（P2）：本地与长期演进项

- **跨会话检索（RAG）**：不要在 Mote 内核里硬做向量数据库，而是由 Web 平台维护文档切片与向量索引，通过 MCP 向 Mote 暴露 `search_project_docs(query, top_k)` 工具。
- **Windows 本地 TUI 沙箱**：不提供原生 Windows 沙箱，也不列入后续评估；需要 OS 级隔离请使用 **WSL2 + Linux `bwrap`** 或容器。
- **SDK 补齐**：在 `sdk/python/mote_sdk` 中增加基于 `httpx.AsyncClient` 的异步客户端（当前为同步客户端，直接放 FastAPI 异步路由中会阻塞事件循环）。

---

## 3. 第二部分：Web Agent 平台需要补齐的能力与方案

以下能力属于多用户 Web 产品与云原生平台职责，与 Agent 内核解耦。

### W1（P0）：用户认证、多租户控制面与配额计费

- **核心数据模型（PostgreSQL）**：
  - `users` / `tenants`：用户身份、所属组织、套餐等级、月度 Token/费用上限。
  - `workspaces`：逻辑工作区（绑定租户、对象存储前缀 `s3://bucket/tenants/{tid}/ws/{wid}/`）。
  - `sessions`：`platform_session_id`、`mote_session_id`、`workspace_id`、`user_id`、`status`、`created_at`。
  - `files`：`file_id`、`session_id`、`direction`（`upload` / `artifact`）、`s3_key`、`filename`、`mime_type`、`size_bytes`、`sha256`、`preview_status`。
  - `usage_ledger`：按 `turn_id` 记录 `provider`、`model`、`input_tokens`、`output_tokens`、`cache_read_tokens`、`estimated_cost_usd`。
- **安全鉴权原则**：
  - 浏览器仅持有平台的 JWT 或 HttpOnly Session Cookie，**永远不暴露 Mote 的 Bearer Token**。
  - 每次创建沙箱实例时，调度器生成高熵随机 `MOTE_SERVE_TOKEN` 注入容器环境变量并存入 Redis，仅限控制面网关内部调用使用。
  - 所有对话、上传、审批、下载请求必须先经控制面校验 `session.user_id == current_user.id`（或同租户权限），再转发给对应沙箱。

### W2（P0）：沙箱隔离编排与生命周期管理

- **隔离粒度选择**：

| 隔离模式 | 安全性 | 冷启动延迟 | 成本 | 适用阶段 |
| :--- | :--- | :--- | :--- | :--- |
| **按租户/工作区独立容器**（推荐起步） | 高（不同租户完全隔离） | 1–3 秒（配合预热池 <500ms） | 适中 | 内部团队 / 初期 SaaS |
| **按会话独立容器 / MicroVM** | 最高（会话间零交叉） | 1–5 秒（Firecracker <300ms） | 较高 | 强合规公网 SaaS |
| 单容器多租户共享 | **不可接受**（官方明禁） | 0 | 最低 | 禁止用于多租户 |

- **容器安全基线（Docker / K8s）**：
  - 镜像内嵌 `mote-server` 二进制 + Python MCP 环境 + `bwrap`/`prlimit`。
  - 容器运行参数：`--user 1000:1000`（非 root）、`--cap-drop=ALL`、`--security-opt=no-new-privileges`、CPU/内存/PIDs 严格配额（如 1 vCPU、2 GiB RAM、256 PIDs）。
  - **网络出口隔离（Egress Policy）**：通过 K8s `NetworkPolicy` 或独立出口代理（Squid/Envoy），**明确拒绝访问 RFC1918 私网、回环及 `169.254.169.254` 云元数据服务**，仅放行配置的 LLM API 域名与必要外网白名单。
- **状态持久化与空闲回收（Scale-to-Zero）**：
  1. 活跃沙箱每轮对话结束后，后台异步将工作区 SQLite（使用 SQLite Online Backup API 避免锁冲突）与产物增量同步至对象存储。
  2. 沙箱连续空闲达到阈值（如 20 分钟）且无运行中任务时，调度器执行最终同步并优雅销毁容器，释放算力。
  3. 用户再次打开历史会话时，调度器从预热池分配容器、拉取该工作区的 SQLite 与文件卷、启动 `mote serve` 并更新 Redis 路由表。

### W3（P0）：有状态流式网关与交互审批代理

- **路由与状态管理**：
  - Redis 维护 `route:ws:{workspace_id} -> {endpoint, token, status, last_active_at}`。
  - 若目标沙箱处于休眠状态，网关挂起请求（带分布式锁防并发重复拉起），等待调度器唤醒并 `/readyz` 通过后再转发。
- **流式协议选型建议**：
  - **首选 HTTP + SSE**（对应 Mote 的 `POST /api/v1/sessions/{id}/prompt` + `GET /api/v1/sessions/{id}/events`）。SSE 天然支持 `Last-Event-ID` 断线续传，在 Nginx、ALB、Cloudflare 下兼容性远好于 WebSocket，且鉴权与限流逻辑简单。
  - 若前端必须使用 WebSocket，则由控制面 BFF 校验用户 Cookie/JWT 后，代为请求 Mote 的 `POST /api/v1/sessions/{id}/ws-ticket` 并建立服务端到沙箱的 WS 双向透传。
- **审批与提问卡片闭环**：
  - 网关在代理 SSE 流时透传 `approval_required` 与 `ask_question` 事件；用户刷新页面时，前端先调 `GET /api/v1/sessions/{id}/state` 恢复未决的审批单和提问单，点击确认后经控制面权限校验转发至 Mote 的 `/approve` 或 `/answer`。

### W4（P0/P1）：大文件上传、对象存储闭环与富文件预览

- **上传链路（不经过控制面内存瓶颈）**：
  1. 前端请求控制面 `POST /api/files/presign`（校验文件大小、后缀白名单与租户容量配额）。
  2. 浏览器直传 S3/OSS（支持分片上传，轻松突破 8 MiB 限制）。
  3. 上传完成后回调控制面 `POST /api/files/complete`，触发格式校验/病毒扫描，并将文件拉取到对应沙箱的 `/workspace/inputs/`，再调用 Mote 的注册/上传接口绑定到会话。
- **产物回流（防容器销毁丢文件）**：
  - 网关监听 SSE 中的产物发布事件（或在轮次结束时轮询 `GET /api/v1/sessions/{id}/artifacts`），自动将新产物拉取并持久化到 S3/OSS，更新 `files` 表。前端下载始终走对象存储短期签名链接。
- **前端富媒体预览组件**：
  - 替代 Mote 自带的 64 KiB 纯文本面板，按 MIME 类型路由渲染：
    - PDF：`pdf.js`（支持按 Agent 引用的页码直接跳转高亮）。
    - Excel / CSV：虚拟滚动表格（如 TanStack Table / Univer），支持多 Sheet 切换。
    - 分析图表与报告：图片灯箱、Markdown + KaTeX 数学公式 + Mermaid + 代码 Diff 对比视图。

### W5（P1）：Web 技术栈选型建议（Python vs. JS/TS）

| 选型方案 | 架构组合 | 优势 | 注意事项 |
| :--- | :--- | :--- | :--- |
| **方案 A（推荐）** | **前端 Next.js (React + TS) + 控制面后端 Python (FastAPI)** | 1. 直接复用/异步化改造 `mote/sdk/python`；2. 数据分析/文档解析 MCP 均为 Python，团队技术栈统一；3. FastAPI 原生支持异步 SSE（`StreamingResponse`）与 Pydantic 强类型校验 | 需将官方同步 `MoteHTTPClient` 改为 `httpx.AsyncClient` 避免阻塞事件循环 |
| **方案 B** | **全栈 TypeScript (Next.js / NestJS + React)** | 前后端共享类型定义，BFF 代理 SSE/WS 开发体验极佳 | 官方无 JS SDK，需自行封装约 10 个 Mote REST/SSE 接口（工作量约 1–2 天）；分析类 MCP 仍需独立 Python 镜像运行 |

---

## 4. 分阶段实施路线图与验收标准

### Phase 1（第 1–2 周）：单租户 MVP 与文件分析闭环

- **目标**：验证“网页上传 PDF/Excel/CSV -> 对话分析 -> 生成图表/报告并下载”的端到端体验。
- **关键任务**：
  1. 封装包含 `mote-server` + `doc-parser` MCP + `data-analyst` MCP + `file-analysis` Skill 的标准 Docker 镜像。
  2. 补齐 Mote 的 G1（文件限额配置化）与 G3（`/healthz`、`/readyz`）。
  3. 用 FastAPI（或 Node BFF）搭建最小控制面，接通 SSE 流式对话、文件上传、产物下载与审批卡片。
  4. 搭建 React 对话前端，支持文件拖拽上传、流式 Markdown 输出、图表图片内联展示与表格/PDF 基础预览。
- **验收标准**：上传 20 MiB 以内的多 Sheet Excel 与多页 PDF，Agent 能准确完成统计分析、生成 PNG 图表与摘要报告，刷新页面后可恢复历史对话与产物下载。

### Phase 2（第 3–5 周）：多租户隔离、对象存储与沙箱调度

- **目标**：具备面向多用户公网内测的安全与隔离能力。
- **关键任务**：
  1. 落地 PostgreSQL 核心表与用户认证/RBAC，实现所有接口的会话归属校验。
  2. 实现沙箱调度器（Docker API 或 K8s Job/Deployment + 预热池），为每个工作区分配独立容器、独立随机 Token 与独立卷。
  3. 配置容器网络出口白名单（验证沙箱内无法 `curl` 云元数据地址与宿主机内网）。
  4. 接入 S3/OSS 直传与产物自动回流，落地空闲 20 分钟自动快照与容器销毁、再次进入自动唤醒。
  5. 落地 Mote 的 G1 外部路径注册与 `?purge_files=true` 磁盘清理。
- **验收标准**：两个不同账号并发上传同名文件并运行分析脚本，验证文件与会话 100% 隔离、内网探测被阻断、容器销毁后历史产物仍可正常下载且重新提问可无缝唤醒。

### Phase 3（第 6–8 周）：生产级体验、内核增强与可观测性

- **目标**：达到正式对外服务（GA）的稳定性、成本可控性与交互完成度。
- **关键任务**：
  1. 补齐 Mote 的 G2（同会话消息排队与显式中断重试）、G3（`/metrics` 与结构化日志）、G5（命令实时 stdout 流与进程组看门狗）。
  2. 平台侧接入租户级 Token/费用账单与限流熔断，对接 Prometheus + Grafana 监控面板与告警。
  3. 前端升级双栏工作台（左侧对话 + 右侧 PDF 页码联动预览 / Excel 交互预览 / 产物版本切换）。
  4. 如有跨文档知识库需求，在平台侧补齐向量检索服务并通过 MCP 注入 `search_project_docs`。
- **验收标准**：压测 20+ 并发活跃沙箱无路由串线与孤儿进程泄漏；单租户超额自动触发配额拦截；异常杀死沙箱容器后，前端能清晰展示中断状态并一键重试。

---

## 5. 关键风险与规避清单

| 风险项 | 影响级别 | 规避措施 |
| :--- | :--- | :--- |
| **`zhimoe/mote` 仓库无 License** | 极高 | 正式投入业务前联系作者获取明确开源协议或商业授权；架构上严格通过 HTTP/SSE/MCP 契约解耦，保留未来替换内核的可行性 |
| **分析脚本或浏览器触发 SSRF / 宿主机逃逸** | 高 | 严禁仅依赖应用层校验；必须在容器网络层阻断内网与元数据 IP，并开启 `bwrap` + 非 root + 只读根文件系统 |
| **大文件直接塞进 LLM 上下文导致成本失控与截断** | 中高 | 通过 `doc-parser` MCP 强制“先探查元信息，再按页/按区域读取或用 Python 脚本聚合”，配合 `agent.max_cost_usd` 限制单次任务费用 |
| **同步 Python SDK 阻塞 FastAPI 事件循环** | 中 | 平台控制面禁止直接同步调用 `MoteHTTPClient.stream_events`，需封装异步 `httpx.AsyncClient` 版本或在独立线程池中消费 |
