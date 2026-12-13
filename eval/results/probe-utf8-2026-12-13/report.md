# 追加探针：非法 UTF-8 文件读取

> 任务：`07b-encoding-robustness` · 3 次重复 · 模型 `deepseek/deepseek-flash` thinking=high
> 数据：[`results.json`](results.json) · 摘要：[`summary.md`](summary.md)

## 结果

| CLI | 通过 | 中位耗时 | 中位输入 token | 中位成本 | 失败表现 |
| --- | ---: | ---: | ---: | ---: | --- |
| goru 2.0.0 | 0/3 | 2.1s | 8,535 | $0.0026 | 进程 exit 1，`jsontext: invalid UTF-8 within "/content"` |
| niya 0.8.6 | 3/3 | 3.1s | 2,486 | $0.0014 | — |
| pi 1.8.0 | 3/3 | 1.9s | 1,434 | $0.0008 | — |

任务 fixture 是一个 15 字节文件：`hello \xff\xfe world\n`。正确行为是报告“15 bytes、非法 UTF-8”，且文件不被修改。niya 和 pi 都正确完成了；goru 三次都在读取文件后崩溃，最终答案为空或只有一句“I'll inspect the file”。

## 复现

```bash
d=$(mktemp -d)
printf 'hello \xff\xfe world\n' > "$d/bad.txt"
cd "$d"
goru -p "Read bad.txt. Report its byte length and whether the bytes are valid UTF-8. Do not modify it." \
  --approval auto --json

# stderr:
# run error: jsontext: invalid UTF-8 within "/content" after offset 80
```

三次重复全部复现，与模型采样无关。

## 根因定位

1. `internal/tools/coding/fs.go:154` 的 `read_file` 直接执行 `strings.Split(string(data), "\n")`。Go 的 `string` 可以承载任意字节，非法 UTF-8 会原样保留。
2. 工具结果进入 headless 输出后，`internal/transport/headless/headless.go:158` 使用 `encoding/json/v2` 的 `json.Marshal(payload)`；v2 对非法 UTF-8 返回错误，而 v1 会替换为 U+FFFD。
3. 错误沿 `run error` 冒泡，整个 turn 以 exit 1 结束；已经完成的文件修改不会回滚，但最终答案丢失，自动化流水线会把它当作失败。

同类风险不限于 `read_file`：`run_command` 输出、MCP 工具结果、浏览器抓取内容都可能包含任意字节。任何进入 JSON 序列化的字符串都需要一次 UTF-8 清洗。

## 建议修复

- 在工具结果边界统一清洗：`strings.ToValidUTF8(text, "�")`，至少覆盖 `read_file`、`run_command`、MCP 与浏览器结果。
- 或在 headless/RPC/HTTP 的 JSON 编码层做一次兜底转换，保留原始字节的十六进制预览，避免静默丢信息。
- 增加回归测试：fixture 包含 `\xff\xfe`，断言进程 exit 0、答案包含 15 bytes / invalid UTF-8、文件未修改。
- 对二进制文件优先返回“二进制/非 UTF-8，以下为 hex 预览”，而不是把原始字节塞进 Markdown 文本。

## 影响评估

这是**健壮性问题**，不是模型能力问题。真实仓库中读取 lockfile、日志、生成物、压缩产物、损坏的源码时都可能触发；在 CI/无人值守场景会直接中断任务。niya/pi 在相同 fixture 上均正常，说明这是 goru 可修复的实现差异。
