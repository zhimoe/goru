# CLI Coding Agent 功能面对照（文档快照）

> 以下内容保留测评时的版本和范围。后续新增的[工作树合并、交互终端与补丁审查](../docs/tui-commands.md)未计入这次对照。

> 快照日期：2026-12-13 · mote 2.0.0 · niya 0.8.6 · pi 1.8.0
>
> 方法：阅读各自仓库 README/docs、`--help`、`doctor` 输出，并做少量冒烟验证。
> 图例：✅ 内置且有文档/已抽查　◐ 需 MCP、扩展、配置或外部工具　❌ 未见内置　? 未确认
> 本表是**产品能力面**，不等于任务成功率；定量结果见 `results/pilot-3x-2026-12-13/report.md`。

## 1. 接口与集成

| 能力 | mote | niya | pi |
| --- | --- | --- | --- |
| 交互式 TUI | ✅ Bubble Tea v2 | ✅ 全屏 diff 渲染 | ✅ TUI |
| Headless 文本输出 | ✅ `-p/--print` | ✅ `-p` | ✅ `-p` |
| 单对象 JSON 结果 | ✅ `--json` | ❌ 仅 JSONL 事件 | ❌ 仅 JSONL 事件 |
| JSONL 事件流 | ✅ `--output-format stream-json` | ✅ `--mode json` | ✅ `--mode json` |
| 双向 RPC | ✅ `mote rpc` | ✅ `--mode rpc` | ✅ `--mode rpc` |
| ACP 编辑器协议 | ✅ `mote acp` | ✅ `--acp`（v1/v2） | ❌ 未见原生 |
| HTTP + SSE 服务 | ✅ `mote serve` | ✅ `niya serve` | ❌ 内置（可用 SDK 自建） |
| 内嵌 Web UI | ✅ Web Terminal Chat | ❌ 仅 API | ❌ |
| 进程内 SDK | ✅ Go + Python（HTTP/RPC） | ✅ Nim | ✅ TypeScript |
| OpenAI-compatible provider | ✅ | ✅ | ✅ |
| 会话 resume / fork / compact | ✅ | ✅ | ✅ |
| 文件级 rewind | ✅ | ✅（崩溃安全快照） | ❌ 未见内置 |
| 图片输入 | ✅ 粘贴/`@path` | ✅ 拖拽/粘贴 | ✅ 粘贴/`@path` |
| 多平台 | ✅ macOS/Linux/Windows | ✅ macOS/Linux/Windows | ✅ macOS/Linux/Windows |

## 2. Agent 与工具能力

| 能力 | mote | niya | pi |
| --- | --- | --- | --- |
| 内建文件/搜索/shell/git | ✅ 31 个活跃工具 | ✅ | ✅ 核心 4 工具 + 扩展 |
| 并行工具调度 | ✅ 只读并行、写串行 | ✅ | ✅ |
| 子代理 | ✅ 同步/后台 `spawn_agent` | ✅ `--subagents`，深度 2、4 并发、worktree | ❌ 核心不含（README 明示） |
| 后台 shell | ✅ `bash_output`/`kill_shell` | ✅ `/tasks` + 后台 bash | ◐ 扩展/SDK |
| Plan mode | ✅ | ✅ | ❌ 核心不含（可用扩展） |
| Goal verifier | ❌ | ✅ `--goal` | ❌ |
| 中途 steering | ✅ `Steer` | ✅ 实时 steering | ✅ RPC 可控制 |
| MCP | ✅ stdio/HTTP、延迟发现 | ✅ stdio/HTTP、OAuth、延迟发现 | ✅ MCP 扩展/内置 |
| Skills | ✅ `SKILL.md` | ✅ 复用 Pi skills | ✅ skills |
| JS/TS 插件 | ✅ MoeJS 沙箱 | ❌ 计划中（NimoJS） | ✅ extensions + npm 包 |
| Hooks | ✅ 插件 `before_tool` 等 | ✅ 4 类生命周期 hooks | ✅ 扩展事件 |
| Codemode 沙箱脚本 | ✅ | ❌ 仅 MCP 的 codemode exposure | ✅ |
| LSP 诊断 | ❌ 路线图 | ✅ 可选 | ◐ 扩展 |
| Web 搜索/抓取 | ✅ 内置 | ◐ 通过 MCP | ◐ 扩展/MCP |
| 浏览器自动化 | ✅ agent-browser | ◐ MCP/外部 | ◐ 扩展/MCP |
| 轮次/成本/超时预算 | ✅ | ✅ | ✅ |

## 3. 安全与治理

| 能力 | mote | niya | pi |
| --- | --- | --- | --- |
| 权限模式 | ✅ ask/auto/plan/yolo | ✅ auto/yolo + 规则 | ❌ 无内置权限门 |
| 审批规则 | ✅ allow/ask/deny + 保护路径 | ✅ `permissions.allow/ask/deny` | ❌ |
| OS 沙箱 | ✅ Seatbelt/bwrap（Windows 无后端） | ✅ Seatbelt/bwrap | ❌ 文档建议容器化 |
| 工作区信任 | ✅ `mote trust` | ✅ `--approve` / 项目配置门控 | ✅ `--approve` |
| 密钥脱敏 | ✅ 事件/工具参数/审计 | ✅ transcript safety | ? 文档未强调 |
| 不可信内容框架 | ✅ `<untrusted-data>` | ✅ taint framing | ? |
| 审计日志 | ✅ SQLite append-only | ❌ 未见内置（hooks 可外接） | ❌ |
| 网络隔离 | ✅ `sandbox.no_network` | ✅ 沙箱模式 | ❌ 无内置 |
| 危险命令拦截 | ✅ 即使 yolo 也拦黑名单/复合命令 | ✅ 默认 ask，yolo 仍保留硬边界 | ❌ 依赖 OS 用户权限 |

## 4. 工程与生态

| 能力 | mote | niya | pi |
| --- | --- | --- | --- |
| 分发形态 | Go 单二进制（CGO=0） | Nim 单二进制 | Node.js 22.19+ |
| 构建依赖 | Go 1.27+ | Nim 2.4+ / OpenSSL 3 | npm / 安装脚本 |
| 扩展生态 | JS/TS 插件 + MCP + skills | Pi 兼容 skills/settings/session + MCP + hooks | npm packages + TS extensions |
| 配置目录 | `~/.config/mote` | `~/.pi/agent` | `~/.pi/agent` |
| 许可证 | 仓库未见 LICENSE（需确认） | MIT | MIT |
| 特色定位 | 平台化：TUI + Server + Web + 双 SDK | Pi 兼容的轻量高安全单二进制 | 最小可扩展 harness |

## 5. 关键不对称（定性）

1. **mote 是平台，niya/pi 是单 Agent CLI。** mote 的 HTTP/SSE/WebSocket、Web Terminal、Go/Python SDK、审计与插件体系更完整；代价是系统提示和工具 schema 更重。
2. **niya 在安全与 Pi 兼容之间取平衡。** 沙箱、审批、taint/redaction、goal mode、subagents、ACP/HTTP/RPC 都在一个 Nim 二进制里；但没有 JS 插件运行时、Web UI，生态依赖 Pi 兼容层。
3. **pi 最小、最省 token、扩展性最强。** 核心只保留 read/bash/edit/write 与少量机制，子代理、plan mode、权限和沙箱都交给扩展/容器；这使其在受控任务上开销最低，但在无人值守安全场景需要额外工程。
4. **headless 能力 ≠ 交互能力。** mote 的 `-p --approval yolo` 仍会对复合命令要求审批，在无交互场景会拒绝；niya/pi 的 headless 路径没有同等摩擦。这是 pilot 中 mote 轮次/成本偏高的重要原因之一。
5. **迁移成本不同。** niya 直接复用 `~/.pi/agent` 的 auth/models/skills/settings 与 Pi v3 JSONL 会话，pi ↔ niya 切换几乎零迁移；mote 使用自己的 `~/.config/mote` + SQLite 会话，跨家迁移需要导出/重建。
