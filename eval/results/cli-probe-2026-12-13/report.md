# CLI 可用性与稳定性探针报告

> 日期：2026-12-13 · 模型：`deepseek/deepseek-flash` thinking=high
> 版本：mote 2.0.0 · niya 0.8.6 · pi 1.8.0
> 数据：[`probes.json`](probes.json) · 摘要：[`summary.md`](summary.md)
> 脚本：[`../../cli/probe.py`](../../cli/probe.py)

## 1. 目的

这部分不测“会不会写代码”，而测 **CLI 作为自动化工具是否可用、是否稳定**：

- 能否正常启动、打印版本/帮助；
- 参数错误是否明确、非零退出；
- headless JSON 是否可解析；
- 中文 prompt 是否正常；
- 坏模型是否快速失败、可被 CI 捕获；
- 大 stdin 是否正常处理；
- SIGINT 是否能退出、不挂死；
- 两个并发 headless 调用是否都能完成。

所有探针使用同一模型/thinking；mote 使用独立配置目录，niya/pi 使用 `--no-session` 和禁用可选扩展的干净参数。

## 2. 结果

| Probe | mote | niya | pi |
| --- | ---: | ---: | ---: |
| version | ✅ 0.0s | ✅ 0.0s | ✅ 0.2s |
| help | ✅ 0.0s | ✅ 0.0s | ✅ 0.4s |
| unknown_flag | ✅ 0.0s | ✅ 0.0s | ✅ 0.4s |
| headless_json | ✅ 0.5s | ✅ 0.3s | ✅ 0.7s |
| unicode_prompt | ✅ 0.6s | ✅ 0.4s | ✅ 0.6s |
| bad_model | ✅ 0.3s | ✅ 0.2s | ❌ 0.5s |
| large_stdin | ✅ 0.6s | ✅ 0.5s | ✅ 0.7s |
| sigint | ✅ 0.9s | ✅ 0.8s | ✅ 0.9s |
| concurrent | ✅ 0.8s | ✅ 0.4s | ✅ 0.7s |

总计：mote 9/9、niya 9/9、pi 8/9。

## 3. 关键发现

### 3.1 基础可用性：三家都合格

- `--version` / `--help` 均 exit 0；帮助文本长度 mote 1,455、niya 4,706、pi 11,191 字符。
- 未知参数均明确报错并返回非零：mote exit 2，niya/pi exit 1。
- headless JSON 均可解析，简单 prompt 返回 `OK`。
- 中文 prompt 均返回 `好的`，UTF-8 输入输出正常。
- 18KB stdin 均被接受，返回 `DONE`，没有挂起。

### 3.2 唯一失败：pi 对坏模型返回 exit 0

探针把模型设为 `deepseek-does-not-exist`，DeepSeek 返回 400。三家的行为：

- **mote**：exit 1，stderr 包含完整 provider 错误；
- **niya**：exit 1，stderr 包含 HTTP 400 和模型名；
- **pi**：JSONL 里记录了 assistant `stopReason=error` 和 `errorMessage=400 ...`，但进程 **exit 0**。

对 CI/脚本来说这是危险的：调用方只看 exit code 会把一次完全失败的模型调用当成成功。建议 pi 在 headless/JSON 模式下遇到不可恢复的模型错误时返回非零，或提供 `--fail-on-error`；至少应在文档中明确“退出码不代表模型成功”。

> 备注：pi 先打印 “Model ... not found ... Using custom model id”，随后收到 400。它把这个错误作为事件记录而不是进程错误，可能是设计选择；但从 CLI 可用性角度，仍建议提供严格退出码模式。

### 3.3 SIGINT：三家都能退出，无挂死

在 0.8s 时向进程组发送 SIGINT：

- mote：exit 1，墙钟 0.85s；
- niya：exit -2（被 SIGINT 终止），0.82s；
- pi：exit -2，0.86s。

三家都没有挂死，也没有留下长时间运行的子进程。mote 的 exit 1 更像“被取消后按错误退出”，niya/pi 是默认信号退出；对 CI 来说都可接受，但 mote 可以进一步区分“用户取消”和“真实错误”的退出码。

### 3.4 并发：三家都能完成

同一 agent 同时启动两个 headless 调用（独立工作区、同一 key）：

- mote：两个都 exit 0，0.84s / 0.70s；
- niya：0.39s / 0.38s；
- pi：0.74s / 0.71s。

本轮没有触发 429/锁冲突。更严格的并发（同 workspace、多会话、长时间任务）仍需专项测试。

## 4. 对“CLI 可用性和稳定性”的结论

- **niya**：本轮 9/9，错误退出码、Unicode、stdin、SIGINT、并发都符合自动化预期。
- **mote**：9/9，但 SIGINT 以 exit 1 退出，且真实 coding 任务中复合命令审批会造成大量 denial；建议在 headless 模式提供更明确的“取消”退出码和自动审批路径。
- **pi**：8/9，唯一但重要的问题是**坏模型仍 exit 0**；用于 CI 时必须额外解析 JSONL 事件中的错误，不能只看退出码。

## 5. 局限与下一步

- 每个探针只跑 1 次；SIGINT/并发/429 需要多次重复才能估计稳定性。
- 未覆盖：TUI 交互、会话 resume/rewind、长任务取消、同 workspace 并发、网络超时/重试、输出截断、MCP 启动失败、Windows 控制台。
- 建议把 `bad_model`、`sigint`、`concurrent` 提升为每次全量测评的固定探针，并增加：
  - 429/5xx 注入下的重试与退出码；
  - 同一 workspace 两会话的锁/隔离；
  - 超过上下文或超过 max_tokens 的行为；
  - 结构化输出 schema 校验失败时的退出码。
