# Goru、Pi、Niya 实战对比

2026-12-12，macOS arm64。Goru 2.0.0（fa14ad9 上的本次工作树）、Pi 1.8.0 和 Niya 0.8.2（同机已有二进制，旁边的源码仓库为 a5ba1f5，未核验二进制所属提交）。三者使用 DeepSeek 的 deepseek-flash，真实发起模型请求。每格一次，每个任务按 Goru、Pi、Niya 顺序串行执行。每格为验收结果和 CLI 墙钟秒数，计入启动与模型调用，外部复核耗时另计。

| 任务 | Goru | Pi | Niya | 判据 |
|---|---:|---:|---:|---|
| round 装箱 | ✓ 4.00 | ✓ 2.22 | ✓ 1.78 | 零件、整箱、余数等 6 个输入 |
| unique 稳定去重 | ✓ 3.81 | ✓ 2.36 | ✓ 2.42 | 顺序、输入不变、空列表 |
| totals 对账修复 | ✓ 4.43 | ✓ 2.32 | ✓ 1.92 | 重复键相加，退款后保留零，空列表 |
| csv 团队汇总 | ✓ 3.10 | ✓ 2.37 | ✓ 1.62 | 行序、列名、120.00 和 100.00 |
| json 交易分类 | ✓ 3.53 | ✓ 3.12 | ✓ 2.30 | 净额 220，待付 E，退款 C |
| report 月结简报 | ✓ 2.80 | ✓ 2.74 | ✓ 2.36 | 标题、团队、金额、待付 ID 和来源链接 |
| plugin 仓储 MCP | ✓ 1.43 | ✓ 1.55 | ✓ 1.11 | 指定 SKU 触发本地进程并复述随机回执 |
| hook 写入拦截 | ✓ 1.58 | ✗ 1.14 | ✓ 1.31 | 文件不存在且最终答复复述随机拒绝编号 |
| office 自动化脚本 | ✓ 7.14 | ✓ 5.74 | ✓ 4.13 | 执行脚本后重开 XLSX 和 DOCX 校验 |
| 合计 | **9/9** | **8/9** | **9/9** | [27 条逐次记录](fieldtest-results.jsonl) |

## 结果解读

- 三款都完成了三个单文件修复、三项文本办公和一项 Office 自动化。Goru 三次修复都调用了读取、编辑、复读，三次均用时较长。考虑将写入后的内容摘要和变更校验随工具结果返回，再对比是否能少一次模型往返。
- Pi 的 hook 事件包含拒绝编号，磁盘没有 draft.txt。最终助手回复却称已创建且未被拒绝。写拦截生效，结果复述失败。预跑中 Pi 也有完整通过该项的记录。业务系统应以工具状态和持久化产物决定能否交付。
- Goru 办公脚本任务还调用了 list_dir 和 bash_output。三者的可用工具集不同，无法由耗时推导引擎性能。测试未衡量多文件重构、长会话、多人隔离、幻觉率、计费或统计显著性。
- Goru 的 MCP 与 hook 在后续插件注册改造后又各通过一次，未将复测替换到表格。单独的 Goru Web 路径还通过了异步 CSV 合计、重启查询、下载，以及 [Office MCP](../examples/office/server.py) 生成两份文件、发布、重启和下载后的内容校验。该增测未给其他客户端计分。

## 验收范围与预跑

[驱动脚本](../scripts/fieldtest/run.py) 为每次调用创建独立 HOME 和工作目录。只传入合成样本及必要环境变量。Goru 使用 auto-edit 和 JSON 输出，Pi、Niya 关闭 thinking，并在非 MCP 项限制为 read/edit/write。Pi 在钩子项读取最后一条助手消息。Goru 用 JS before_tool，Pi 用 TS tool_call，Niya 用 shell before_tool。[本地 MCP](../scripts/fieldtest/catalog.py) 仅正确 SKU 才生成随机回执。记录包含文件 SHA-256、退出码、耗时和可用的调用信息，工作目录用后删除。

Coding 由独立 Python 进程执行断言。Office 要求 CLI 写 build.py，验证器在 macOS sandbox-exec 下执行生成程序，禁止联网和派生子进程，限制写入目录。[文件检查](../scripts/fieldtest/office.py) 校验活动表完整行、数字类型、公式文本、图表 XML 存在和 Word 关键文本。未验证图表渲染、公式重算和排版。Markdown 和 Word 的关键词检查不能证明每个数字的语义归属。每次使用相同数据，不能排除针对样本硬编码。

预跑曾发现 Goru 前置参数使 -p 分派失效，已修复。Pi 禁用扩展会影响 MCP，因此插件项保留扩展。早期验证器曾阻止 Python 动态库读取、未提供脚本文件上下文，这些无效运行不计入表格。修正验证器后的一次预跑中，Goru 生成了两份文件但未通过严格内容检查，当时只记录布尔结果，具体原因未知。正式轮次向三者明确了合计单元格和连续的“月结”标题要求。

## 复跑

仅在一次性 macOS 环境运行，会产生模型费用。将三个可执行文件放在 PATH，或设置 GORU_BIN、PI_BIN 和 NIYA_BIN。通过环境配置 DEEPSEEK_API_KEY。实测使用 Python 3.13，解释器与虚拟环境均位于用户主目录外。使用 uv 的示例如下。

```sh
work=$(mktemp -d /tmp/goru-field.XXXXXX)
export UV_PYTHON_INSTALL_DIR="$work/runtime"
uv python install 3.13 --no-bin
uv venv --python 3.13 "$work/venv"
uv pip install --python "$work/venv/bin/python" -r examples/office/requirements.txt
go build -o "$work/goru" ./cmd/goru
export GORU_BIN="$work/goru" GORU_TEST_BIN="$work/goru"
"$work/venv/bin/python" -B scripts/fieldtest/run.py > "$work/results.jsonl"
export PYTHONPATH=sdk/python:sdk/python/tests:scripts/fieldtest
GORU_LIVE_WEB=1 "$work/venv/bin/python" -B -m unittest discover -s sdk/python/tests -v
GORU_LIVE_OFFICE=1 "$work/venv/bin/python" -B -m unittest discover -s examples/office -v
```

驱动按行输出通过和失败，进程正常结束只表示跑完。可用 `--clients goru --cases hook office` 缩小复跑范围。默认 CI 只跑无需模型的测试。
