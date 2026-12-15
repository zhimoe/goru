# 高难任务 + CLI 稳定性测评报告

> 日期：2026-12-13 · 模型：`deepseek/deepseek-flash`（DeepSeek V4.1 Flash），thinking=high
> 版本：mote 2.0.0 · niya 0.8.6 · pi 1.8.0
> 数据：[`results.json`](results.json) · 摘要：[`summary.md`](summary.md)
> 方案：[`../../PLAN.md`](../../PLAN.md) · CLI 探针：[`../cli-probe-2026-12-13/report.md`](../cli-probe-2026-12-13/report.md)

## 0. 结论摘要

- **正确性饱和，差距转向效率与可靠性**：4 个高难任务 × 3 次，隐藏 check 三家都是 **12/12**；按“exit 0 + 可解析 + check 通过”的严格进程口径，mote **11/12**，niya/pi **12/12**。mote 的唯一失败在任务已经做对（check PASS）之后，由 malformed tool arguments 导致进程 exit 1。
- **mote token/成本差距进一步放大**：中位 prompt tokens **247k vs niya 86k / pi 15k**；总成本 **$1.4465 vs $0.1126 / $0.0791**；每通过任务成本 **$0.1315 vs $0.0094 / $0.0066**（约 **14× / 20×**）。2.1MB 日志任务最明显：mote 中位 742.7k prompt tok / $0.2243，niya 161.8k / $0.0115，pi 97.6k / $0.0090。
- **预算内成功率**：30s 内 mote 4/12（33%）vs niya 9/12（75%）vs pi 10/12（83%）；60s 内 8/12（67%）vs 11/12（92%）vs 11/12（92%）；120s 后三家都接近或达到 100%。
- **CLI 稳定性**：探针 mote 9/9、niya 9/9、pi 8/9；pi 在坏模型 400 时仍 exit 0，是唯一确定性契约缺陷。mote 在真实任务中出现 **120 次 `run_command:denied`**（复合命令 + headless 无审批 handler），另有 grep 不支持 lookahead、codemode 编译错误、写工作区外被拒等摩擦。
- **缓存命中率是成本差的关键**：mote cache 命中 **6.8%**，niya **89.8%**，pi **85.0%**；即使 prompt token 相同，mote 也按更高比例支付未缓存输入价格。
- **结论**：这 4 个任务没有把 DeepSeek V4.1 Flash 的编码正确性拉开，但成功把 mote 的“平台化开销”暴露出来；niya 在本轮是正确性/成本/CLI 稳定性最均衡的一家，pi 最便宜最快但缺少内置安全边界且退出码有缺陷。

## 1. 方法

- 4 个高难任务（算法 / 2.1MB 日志排障 / 多文件持久化 feature / 变异测试），每任务 3 次，共 36 个 run。
- 同一 provider / model / thinking level；mote 使用仅含凭证的临时配置，niya/pi 禁用可选扩展。
- 每 run 独立 workspace，`git init` + 初始提交；Capability track（mote `--approval yolo`、niya `--yolo`、pi 无权限门）。
- 成功 = exit 0 + 结构化输出可解析 + 隐藏 check 通过；另单独统计“仅 check 通过”。
- token 统一为 `prompt_tokens`：mote 取 `input_tokens`（已含 cache read），niya/pi 取 `input + cache_read + cache_write`。详见 `../../README.md` 的数据字典。
- 追加 CLI 可用性/稳定性探针，独立报告见链接。

### 1.1 任务

| ID | 类型 | 关键点 | 隐藏验收 |
| --- | --- | --- | --- |
| hard-01-scheduler | 算法 | 确定性拓扑排序、环/未知依赖 | 行为 + 异常类型 |
| hard-02-log-triage | 调试 / 长上下文 | 2.1MB 日志、qty 空值解析 | 边界行为 + 现有测试 + 测试文件哈希 |
| hard-03-multifile-feature | 多文件 feature | close / 过滤 / CLI / 持久化 | 隐藏 API/CLI 用例 |
| hard-04-mutation-tests | 测试编写 | 写 unittest 杀死 5 个隐藏变异体 | 原实现通过 + 5/5 变异体被杀 |

## 2. 结果（4 × 3）

| CLI | 进程通过 | check 通过 | pass@3 | 中位 wall | P95 wall | 中位 turns | 中位 tools | 中位 prompt tok | 总 prompt tok | 每通过 prompt tok | 中位成本 | 总成本 | 每通过成本 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| mote | 11/12（91.7%） | 12/12 | 100% | 43.9s | 67.9s | 23.5 | 35.0 | 247,206 | 4,702,139 | 427,467 | $0.0794 | $1.4465 | $0.1315 |
| niya | 12/12（100%） | 12/12 | 100% | 10.4s | 54.5s | 8.0 | 12.0 | 86,142 | 1,185,642 | 98,804 | $0.0077 | $0.1126 | $0.0094 |
| pi | 12/12（100%） | 12/12 | 100% | 6.6s | 51.6s | 5.0 | 5.0 | 15,312 | 562,042 | 46,837 | $0.0037 | $0.0791 | $0.0066 |

> **口径说明**：`prompt_tokens` 统一为“每轮实际处理的 prompt 总量”。mote 的 `input_tokens` 已含 cache read（OpenAI 口径），niya/pi 的 `input` 不含 cache read（Pi 口径），分析脚本对后者加回 `cache_read + cache_write`。首轮 pilot 报告中的 token 倍率也已在对应报告中更正；成本、轮次、wall 不受影响。
>
> 读法：mote 的 check 通过率是 12/12，进程通过率 11/12；唯一失败是“任务已做对但进程报错”。因此“能力”层面三家打平，“可用性/效率”层面差距显著。

### 2.1 分任务通过率

| Task | mote 进程 | mote check | niya 进程 | pi 进程 |
| --- | ---: | ---: | ---: | ---: |
| hard-01-scheduler | 3/3 | 3/3 | 3/3 | 3/3 |
| hard-02-log-triage | 3/3 | 3/3 | 3/3 | 3/3 |
| hard-03-multifile-feature | 3/3 | 3/3 | 3/3 | 3/3 |
| hard-04-mutation-tests | 2/3 | 3/3 | 3/3 | 3/3 |

niya/pi 的进程与 check 通过率均为 12/12。mote 在 hard-04 的 run 2 中 check PASS 但进程失败，详见 2.3。

### 2.2 每任务方差（min/median/max）

| Task | Agent | 通过 | Turns min/med/max | Wall min/med/max (s) | Prompt tok min/med/max | Cost min/med/max (USD) |
| --- | --- | ---: | --- | --- | --- | --- |
| hard-01-scheduler | mote | 3/3 | 14/19/23 | 18.4/32.7/41.3 | 85,480/152,986/176,336 | 0.0266/0.0512/0.0541 |
| hard-01-scheduler | niya | 3/3 | 5/5/5 | 5.5/6.8/7.4 | 15,492/15,641/16,354 | 0.0023/0.0025/0.0025 |
| hard-01-scheduler | pi | 3/3 | 5/5/6 | 5.7/5.7/6.8 | 11,222/11,507/15,049 | 0.0020/0.0021/0.0025 |
| hard-02-log-triage | mote | 3/3 | 34/37/46 | 46.5/56.9/67.9 | 568,220/742,679/1,085,981 | 0.1714/0.2243/0.3260 |
| hard-02-log-triage | niya | 3/3 | 6/8/11 | 9.4/12.9/23.5 | 136,177/161,848/214,250 | 0.0113/0.0115/0.0120 |
| hard-02-log-triage | pi | 3/3 | 5/5/5 | 6.3/7.5/8.1 | 33,098/97,638/98,309 | 0.0045/0.0090/0.0096 |
| hard-03-multifile-feature | mote | 3/3 | 22/22/22 | 20.5/23.6/25.6 | 160,770/174,000/186,939 | 0.0461/0.0518/0.0561 |
| hard-03-multifile-feature | niya | 3/3 | 6/8/9 | 8.1/10.1/10.6 | 23,039/36,053/40,891 | 0.0033/0.0039/0.0041 |
| hard-03-multifile-feature | pi | 3/3 | 5/5/5 | 4.8/5.3/6.4 | 12,975/13,347/15,576 | 0.0019/0.0021/0.0030 |
| hard-04-mutation-tests | mote | 2/3 | 24/33/34 | 57.8/64.1/81.4 | 307,473/455,519/605,756 | 0.1026/0.1444/0.1919 |
| hard-04-mutation-tests | niya | 3/3 | 12/14/18 | 43.2/54.5/84.1 | 131,394/138,564/255,939 | 0.0143/0.0202/0.0248 |
| hard-04-mutation-tests | pi | 3/3 | 4/10/11 | 15.8/51.6/67.3 | 14,567/100,931/137,823 | 0.0052/0.0159/0.0214 |

关键观察：

- mote 的 turns 是 niya 的 2–3 倍、pi 的 3–5 倍；hard-03 三次都是 22 turns，说明这不是随机波动，而是策略/工具路径的稳定差异。
- hard-02 是 token 压力最大的任务：mote 单次最高 1,085,981 prompt tokens、$0.3260；niya 最高 214,250 / $0.0120；pi 最高 98,309 / $0.0096。
- hard-04 的 wall 差距最小（mote 64.1s vs niya 54.5s / pi 51.6s），因为隐藏 check 的 6 次单测运行本身占了大头；但成本差距仍有 7–9 倍。

### 2.3 失败明细：hard-04 × mote run 2（check PASS，进程失败）

- 结果：exit **1**，`stop_reason=error`，wall **57.8s**，24 turns / 26 tools，307,473 prompt tok，**$0.1026**；隐藏 check **PASS**。
- stderr：`run error: invalid tool arguments at index 0: expected JSON object`
- 现场：mote 写出的 `test_mathlib.py` 已经能杀死全部 5 个隐藏变异体；失败发生在它继续运行自建的扩展变异集、准备“确认没有更多 survivor”时。该 run 还包含 8 次 `run_command:denied`、1 次写工作区外被拒、2 次自建 mutation check 失败。
- 根因：mote 的 OpenAI adapter 在解析 tool call 参数时，把非 JSON 的 argument string 当成**致命错误**（`internal/llm/openai.go:376`），直接终止整个 run；没有把错误作为 tool result 反馈给模型，也没有尝试修复/重试。也就是说，这是**工具调用参数解析的可靠性缺陷**，不是模型没做对任务。
- 影响：按严格进程口径记为失败；按“任务是否解决”口径应记为成功。报告同时给出两个数字，避免把 harness 错误误判为能力差距。

其余 11 个 mote run、12 个 niya run、12 个 pi run 均进程与 check 双通过；niya/pi 无失败。

## 3. token 消耗分析

### 3.1 总量与单位成本

| CLI | 总 prompt tok | 中位 prompt tok | cache read | cache 命中率 | 总 output tok | 总成本 | 实际 $/M prompt tok | 每通过 prompt tok | 每通过成本 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| mote | 4,702,139 | 247,206 | 322,048 | **6.8%** | 108,814 | $1.4465 | **$0.3076** | 427,467 | **$0.1315** |
| niya | 1,185,642 | 86,142 | 1,064,960 | **89.8%** | 58,358 | $0.1126 | $0.0950 | 98,804 | $0.0094 |
| pi | 562,042 | 15,312 | 477,568 | **85.0%** | 42,413 | $0.0791 | $0.1407 | 46,837 | $0.0066 |

- 相对 niya：mote 用 **3.97×** prompt tokens，花 **12.84×** 成本，每通过任务成本 **14.0×**。
- 相对 pi：mote 用 **8.37×** prompt tokens，花 **18.29×** 成本，每通过任务成本 **19.9×**。
- mote 的 output tokens 也更高（108.8k vs 58.4k / 42.4k），说明它不只是“上下文更大”，还进行了更多轮推理与工具尝试。
- 成本倍率高于 token 倍率的核心原因是缓存：mote 只有 6.8% 的 prompt token 命中 cache，而 niya/pi 约 85–90%。DeepSeek 的 cache read 单价远低于未缓存输入，因此同样多的 token，mote 的实际单价更高（$0.3076/M vs $0.0950/M / $0.1407/M）。

### 3.2 分任务中位 token / 成本

| Task | mote prompt | niya prompt | pi prompt | mote cost | niya cost | pi cost |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| hard-01-scheduler | 152,986 | 15,641 | 11,507 | $0.0512 | $0.0025 | $0.0021 |
| hard-02-log-triage | **742,679** | 161,848 | 97,638 | **$0.2243** | $0.0115 | $0.0090 |
| hard-03-multifile-feature | 174,000 | 36,053 | 13,347 | $0.0518 | $0.0039 | $0.0021 |
| hard-04-mutation-tests | 455,519 | 138,564 | 100,931 | $0.1444 | $0.0202 | $0.0159 |

- **hard-02 是 token 效率的分水岭**：任务本身是 2.1MB / 20,005 行日志排障，三家都做对；mote 中位 742.7k prompt tokens / $0.2243，是 niya 的 4.6× token、19.5× 成本，pi 的 7.6× token、24.9× 成本。
- **hard-01/03 的 token 倍率更大**：mote 是 niya 的 5–11×、pi 的 11–15×；虽然任务小，但 mote 仍然走 19–22 turns，基座和轮次叠加放大。
- **hard-04 的倍率最小**：mote 455.5k vs niya 138.6k / pi 100.9k（3.3× / 4.5×），因为测试编写任务本身的输出和验证步骤占比更高，三家的绝对 token 都被抬高。

### 3.3 与首轮 pilot 的口径更正

首轮 pilot 把 mote 的 `input_tokens`（已含 cache read）与 niya/pi 的 `input`（不含 cache read）直接比较，导致 token 倍率被高估。本轮统一为 `prompt_tokens` 后：

| 轮次 | mote 中位 prompt | niya | pi |
| --- | ---: | ---: | ---: |
| 首轮 pilot（更正后） | 33,142 | 17,578 | 10,452 |
| 高难 pilot | 247,206 | 86,142 | 15,312 |

成本与轮次结论不变；`eval/results/pilot-3x-2026-12-13/report.md` 已加入同样的更正说明。

## 4. 成功率分析

### 4.1 无预算完成率

| 口径 | mote | niya | pi |
| --- | ---: | ---: | ---: |
| 进程成功（exit 0 + 可解析 + check） | 11/12（91.7%） | 12/12（100%） | 12/12（100%） |
| 任务解决（仅看 hidden check） | 12/12（100%） | 12/12（100%） | 12/12（100%） |
| pass@3（每任务至少一次进程成功） | 4/4（100%） | 4/4（100%） | 4/4（100%） |

高难任务没有降低 DeepSeek V4.1 Flash 的“做题”成功率：4 个任务、36 个 check 全部通过。真正的差距在“把任务做完并干净退出”的可靠性，以及花费多少 token / 时间。mote 的唯一进程失败是工具调用参数解析问题，而不是模型能力问题；这也是本轮最重要的发现之一。

### 4.2 预算内完成率（CI / 交互体验视角）

| Budget | mote | niya | pi |
| ---: | ---: | ---: | ---: |
| 30s | 4/12（33.3%） | 9/12（75.0%） | 10/12（83.3%） |
| 60s | 8/12（66.7%） | 11/12（91.7%） | 11/12（91.7%） |
| 120s | 11/12（91.7%） | 12/12（100%） | 12/12（100%） |
| 300s | 11/12（91.7%） | 12/12（100%） | 12/12（100%） |

分任务看：

| Task | Budget | mote | niya | pi |
| --- | ---: | ---: | ---: | ---: |
| hard-01-scheduler | 30s | 1/3 | 3/3 | 3/3 |
| hard-01-scheduler | 60s | 3/3 | 3/3 | 3/3 |
| hard-02-log-triage | 30s | 0/3 | 3/3 | 3/3 |
| hard-02-log-triage | 60s | 2/3 | 3/3 | 3/3 |
| hard-03-multifile-feature | 30s | 3/3 | 3/3 | 3/3 |
| hard-04-mutation-tests | 30s | 0/3 | 0/3 | 1/3 |
| hard-04-mutation-tests | 60s | 0/3 | 2/3 | 2/3 |
| hard-04-mutation-tests | 120s | 2/3 | 3/3 | 3/3 |

- 30s 是最能区分“交互体验”的预算：pi 83%、niya 75%、mote 33%。mote 在 hard-02 的 3 次都超过 30s（46.5–67.9s），而 niya/pi 都在 23.5s 内完成。
- 60s 是 CI 的常见超时：mote 仍有 1/3 的 hard-02 和全部 hard-04 超时；niya/pi 只差 hard-04 的一个 run。
- hard-04 的 wall 主要花在隐藏 check 的 6 次 unittest 上（原实现 + 5 个变异体），因此 30s 预算下三家都很难通过；这不是 agent 编码速度的直接反映，但真实 CI 也会把测试执行算进预算。

## 5. CLI 可用性与稳定性

CLI 探针（每组 1 次）结果：mote 9/9、niya 9/9、pi 8/9。唯一失败是 **pi 在坏模型 400 时仍 exit 0**；mote/niya 返回 exit 1。其余 version/help/unknown flag/headless JSON/中文 prompt/18KB stdin/SIGINT/并发全部通过。

真实 coding run 中的工具/审批失败（不属于 CLI 探针，但直接影响自动化可用性）：

| CLI | `run_command:denied` | 其他工具错误 | 说明 |
| --- | ---: | ---: | --- |
| mote | **120** | 31 | 13× exit_error、6× codemode、4× write_file、4× bash_output、3× grep、1× browser |
| niya | 0 | 0 | — |
| pi | 0 | 0 | — |

- mote 的 120 次 denied 全部是 headless 无审批 handler 时的复合命令拒绝；它随后反复换命令，造成 turns/token 放大。这是 `-p --approval yolo` 的**可用性**问题，不是安全策略本身的错误。
- mote 的 SIGINT 退出码是 1（niya/pi 为信号退出），CI 可接受，但可以进一步区分“用户取消”和“真实错误”。
- pi 的坏模型 exit 0 是**契约缺陷**：脚本只看退出码会把完全失败的调用当成成功；必须解析 JSONL 中的 `stopReason=error`。

详见 [`../cli-probe-2026-12-13/report.md`](../cli-probe-2026-12-13/report.md)。

## 6. 发现与建议

### 6.1 正确性：高难任务仍然饱和

- 4 个任务 × 3 次 × 3 家 = 36 个 run，隐藏 check **36/36 通过**；其中 mote 的 hard-04 run 2 也是 check PASS。
- hard-01 的环/未知依赖、hard-02 的 2.1MB 日志、hard-03 的多文件持久化、hard-04 的 5/5 变异体，都没有难住 DeepSeek V4.1 Flash。
- 这说明当前 pilot 的“难度提升”主要提升了**执行成本与长尾暴露面**，而不是区分模型正确性。要区分能力，需要更长程、更开放、跨语言或需要外部状态的任务；单纯加隐藏边界用例已经不够。

### 6.2 mote 的核心差距：效率与可靠性，不是智力

1. **轮次放大**：mote 中位 23.5 turns，niya 8，pi 5；hard-03 稳定 22 turns，说明是策略/工具路径差异，不是随机性。
2. **缓存命中低**：mote 6.8% vs niya 89.8% / pi 85.0%。mote 的 `$/M prompt tok` 是 niya 的 3.2 倍、pi 的 2.2 倍；同样的任务，mote 既用更多 token，又按更高比例支付未缓存价格。
3. **审批摩擦**：12 个 run 共 **120 次 `run_command:denied`**（hard-01 29、hard-02 42、hard-03 24、hard-04 25），全部是 headless 下“approval required but no interactive approval handler is attached”。模型收到 denial 后不断换命令变体，直接推高 turns 和 token。
4. **工具/解析缺陷**：
   - `grep` 不支持 Perl lookahead（`(?!`），在日志任务中 3 次报错；
   - `codemode` 出现 6 次编译错误（`Unexpected identifier 'callTool'`、`Unexpected token 'import'`），模型对 codemode 的语法边界不熟；
   - 4 次 `write_file` 因“path outside workspace”被拒（模型想写 `/tmp` 下的验证脚本）；
   - hard-04 run 2 因 malformed tool arguments 直接终止整个 run（`internal/llm/openai.go:376`），尽管任务已经做对。
5. **输出契约**：`--json` 的 `output` 仍会把中间步骤（如 “I'll start by inspecting the repository.”）拼进最终文本；脚本消费时需要额外清洗。

### 6.3 对 mote 的建议（按优先级）

1. **headless 审批**：增加可审计的自动审批回调/`--approval headless`，或在 headless 系统提示中明确“复合命令会被拒绝，优先用简单命令/内置工具”。这是当前 CI/批处理场景最大的可用性缺口。
2. **工具调用参数健壮性**：遇到非 JSON arguments 时，不要把整个 run 判死；应返回结构化 tool error、让模型重试，或尝试 JSON 修复。为 `arguments: ""`、截断 JSON、非 object JSON 增加回归测试。
3. **prompt cache**：检查每轮请求的前缀稳定性（system prompt、tool schema 顺序、动态字段），目标是 cache 命中率 >80%；这会把 mote 的 token 成本直接拉低一个量级。
4. **基座瘦身**：31 个工具全量进入 schema；对 browser/MCP/git 等低频工具默认延迟加载，降低每请求 ~4.1k 的地板价。
5. **工具补齐**：`grep` 支持 lookahead 或直接使用 `rg`；为 codemode 提供更明确的类型/模板；为验证脚本提供 workspace 内的 scratch 目录，减少“写 /tmp 被拒”的无效尝试。
6. **指标**：把“check PASS 但进程失败”作为独立指标（`solved_but_failed`），不要和模型任务失败混在一起。
7. **UTF-8**：非法 UTF-8 崩溃仍未修复（首轮 0/3）；在工具输出边界统一清洗，补回归测试。

### 6.4 对 niya / pi

- **niya**：本轮 12/12 进程 + check 全过，CLI 9/9，成本仅为 mote 的 1/13；是正确性、成本、稳定性最均衡的一家。建议继续补 TUI/Default track/ACP 实测，并把“Pi 兼容 + 单二进制 + 安全默认值”作为一等卖点。
- **pi**：最便宜（每通过 $0.0066）、最快（中位 6.6s），但坏模型 400 仍 exit 0，CI 不能只看退出码；且无内置权限/沙箱，无人值守必须容器化或装扩展。若用于生产，建议加 `--fail-on-error` 或严格退出码模式。

### 6.5 测评方法建议

- **难度继续升级**：把变异体从 5 个提高到 10 个并加入等价变异体陷阱；日志任务提升到 10MB+ 并强制触发压缩；增加 Go/TS、多阶段外部状态、跨文件重构、真实 bug 修复任务。
- **预算指标固定化**：30s/60s/120s 的 budgeted success 比单纯 TSR 更接近 CI 体验，应作为固定报表。
- **缓存指标固定化**：把 cache hit rate、$/M prompt tok 纳入每次报表；否则 token 总量会掩盖价格差异。
- **可靠性探针扩展**：429/5xx 注入、同 workspace 并发、长任务取消、结构化输出 schema 失败、MCP 启动失败。
- **安全轨道**：本轮仍是 `--yolo` capability track；Default track 的审批/沙箱/注入面需要单独测评。

## 7. 与首轮 pilot 的合并结论

两轮合计（首轮 6 主任务 × 3 + 高难 4 任务 × 3 = 每家 30 个 run）：

| CLI | 进程通过 | check 通过 | 总 prompt tok | 总成本 | 每通过成本 | cache 命中率 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| mote | 28/30（93.3%） | **30/30** | 6,421,431 | $1.9444 | $0.0694 | 8.2% |
| niya | 30/30（100%） | 30/30 | 1,602,663 | $0.1545 | $0.0051 | 87.6% |
| pi | 30/30（100%） | 30/30 | 823,527 | $0.1112 | $0.0037 | 82.6% |

- **能力层面**：mote 的 30 个 check 全部通过；两个“失败”run（首轮 02-feature 的 422、高难 hard-04 的 malformed tool args）都是任务已做对后的 harness/协议错误。就 DeepSeek V4.1 Flash 的解题能力而言，三家在这两轮任务上没有可辨差异。
- **效率层面**：合计 mote 用 **4.0×** niya / **7.8×** pi 的 prompt tokens，花 **12.6× / 17.5×** 的成本，每通过任务成本 **13.5× / 18.7×**。这不是单次波动，而是两轮、30 个 run 的稳定差距。
- **稳定性层面**：mote 的两类进程失败分别来自 provider 请求构造（422）和 tool arguments 解析；niya/pi 没有出现这类失败。CLI 探针 pi 有坏模型 exit 0 的契约问题；mote 有 SIGINT exit 1 与 headless 审批摩擦。
- **选型**：要平台/Web/多租户/审计/SDK，选 mote，但先用 RPC/TUI 或修好 headless 审批与缓存；要单二进制 + 安全默认值 + 低成本，选 niya；要最低成本/最强可扩展且能自备安全边界，选 pi。
- **首轮报告的 token 数字以本报告的统一口径为准**：pilot 报告已加入更正说明；成本、轮次、wall 结论不受影响。

## 8. 局限与下一步

- 高难任务仍以 Python 小/中型仓库为主；日志任务测试了 2.1MB 上下文，但未覆盖 10MB+、压缩触发和上下文溢出。
- 每任务 3 次；变异测试的 5 个变异体是手工设计的，不能替代完整 mutation testing。
- 未覆盖 Default track、RPC ceiling track、TUI、ACP、MCP、跨平台。
- 下一步：增加 Go/TS 任务、长程多阶段任务、同 workspace 并发、网络故障注入、TUI/ACP 协议验收。
