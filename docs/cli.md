# 命令行与脚本

从仓库根目录构建 `go build -o bin/goru ./cmd/goru`。下列命令使用本地二进制，已安装时可替换为 `goru`。交互式操作见 [TUI 命令](tui-commands.md)。

## 单次调用

```sh
# Headless scripting
./bin/goru -p "Summarize this repository" --output-format json
./bin/goru --print "Summarize @README.md" --output-format text
./bin/goru -p "Describe this diagram" --image /path/to/diagram.png --json

# Validate output against inline JSON Schema or a schema file
./bin/goru --output-schema '{"type":"object","required":["summary"]}' -p 'Reply as JSON with a summary field'

# ACP mode for editors
./bin/goru acp

# Diagnostics and audit
./bin/goru doctor
./bin/goru audit
```

`-p`、`run`、`exec` 只支持同步委派。`--json` 输出单个结果对象，`--output-format stream-json` 输出逐行事件。没有位置参数时从 stdin 读取，超过 2 MiB 拒绝。已有会话的单次 `--approval` 只作用于当前轮次，交互模式则保存设置。已保存的计划在退出前保持只读。

用 `goru acp` 为编辑器提供 ACP 服务，用 `goru rpc` 启动双向 JSON-RPC 2.0 stdio 服务。嵌入示例见 [SDK](sdk.md)。

## 审查与回退

先用 `/changes` 查看当前分支的文件快照。需要撤销局部改动时，按 [TUI 操作说明](tui-commands.md#本地修改与回退)选择文件或代码块。要回到指定消息，可执行下列命令，先把两个环境变量设为实际 ID。

```sh
goru sessions rewind "$SESSION_ID" "$MESSAGE_ID"
```

回退先检查必需的快照和已记录的内容摘要。每个文件版本最多 8 MiB。文件全部恢复后才移动会话分支。若替换或分支更新失败，Goru 会尝试逆序恢复已经写入的文件。并发修改会阻止覆盖，进程崩溃也可能留下部分改动。

新建的编辑记录在写入前保存原始内容和权限。未完成的记录需要核对实际文件，旧快照可能缺少摘要或权限信息。Shell、上传和外部 MCP 的副作用不在回退范围内。
