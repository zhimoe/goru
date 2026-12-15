# Goru TUI 命令与附件

本文档对应 `goru` 交互式 TUI。命令只在单行输入以 `/` 开头时触发；`@path` 和图片附件会随下一次普通 prompt 发送。

## 权限模式

| 模式 | 行为 |
|---|---|
| `ask` | 默认。读工具放行；写和执行需要审批。 |
| `auto` | 自动放行读和工作区内写；执行仍需审批。 |
| `plan` | 只读硬边界：写和执行直接拒绝。`/plan` 和 `/review` 使用。 |
| `yolo` | 跳过审批，但危险命令、显式 deny、protected path 仍然拦截。 |

不保留别名：`auto-edit`、`read-only`、`full-auto` 会报 invalid mode。模式随会话保存。用 `goru tui --session ID` 启动会加载当前分支。显式传入 `--approval` 会更新该会话模式，已处于 plan 的会话需先用 `/plan off` 退出。计划草稿与之前的权限模式只在当前视图保留，重新打开计划会话后退出回到 ask。

`goru -p --session ID --approval plan "检查改动"` 对已有会话只覆盖本轮，下一轮恢复保存的模式。已保存的 plan 不能通过单轮参数放宽。新建会话以启动模式为初始值。

## 会话与工作区

| 命令 | 说明 |
|---|---|
| `/status` | 工作区、git 分支、session、provider/model、mode、sandbox、trust、tools、usage。 |
| `/session` | 当前 session 的 ID、标题、时间、消息数、usage。 |
| `/name <title>` | 重命名当前 session。 |
| `/new` | 新建 session；不删除旧 session。 |
| `/resume [id]` | 打开最近 session picker，或直接恢复指定 ID。 |
| `/changes [id]` | 列出当前分支每个文件的最新快照，传完整 ID 查看编号代码块。 |
| `/changes reject <id> [编号…]` | 撤销快照中的选定代码块，省略编号撤销整个文件的这次改动。 |
| `/rewind [message-id]` | 选择/指定消息，恢复文件快照并把 branch 移到该消息；plan mode 下禁用。 |
| `/diff [staged\|path]` | 显示 git diff；使用 `--no-ext-diff --no-textconv --no-pager`。 |
| `/copy [last\|user\|tool\|selection\|code]` | 复制 transcript/选中文本/最近代码块到 OSC52 + 系统剪贴板。 |
| `/tools [+name\|-name\|reset]` | 列出/切换当前 session 的工具；关闭的工具不会出现在模型 schema，也会被 gate 拒绝。选择在同一 TUI 进程内随会话恢复，fork 复制后独立调整。 |
| `/trust [status\|allow\|deny]` | 查看/修改 workspace trust；信任后需重启加载项目配置/插件/MCP。 |
| `/logout [provider]` | 删除已保存的 provider 凭据；环境变量 key 不会被删除。 |
| `/clear` | 清空当前显示 transcript，不创建新 session。 |
| `/compact` | 压缩较早的上下文。 |
| `/fork [title]` | 从当前 branch 创建 fork。 |

## 计划、审查、任务、子代理

| 命令 | 说明 |
|---|---|
| `/plan` | 进入/显示 plan mode。 |
| `/plan <task>` | 以只读方式生成计划，模型会调用 `update_plan`。 |
| `/plan approve` | 恢复原权限模式，并启动执行计划的普通 turn（仍走审批）。 |
| `/plan off` | 退出 plan mode，恢复原权限模式。 |
| `/review [staged\|path]` | 生成 diff 并启动只读 review turn；不修改文件。 |
| `/tasks [list\|log <id>\|stop <id>\|run <cmd>]` | 管理当前 session 的 background shell jobs；`run` 先走 policy（deny/ask/allow），ask 会弹确认。 |
| `/tasks tty <命令>` | 启动 Unix 交互终端。 |
| `/tasks send <id> <内容>`、`/tasks eof <id>` | 向本会话进程发送一行或 EOF。 |
| `/agents diff <id>` | 查看空闲子代理的独立改动。 |
| `/agents merge <id>`、`/agents discard <id>` | 确认合并或放弃子代理改动。默认选项为取消。 |
| `/agents` 或 `/agents list` | 打开子代理选择器或列出完整 ID 与待答问题。只显示当前会话直接委派的代理，排除 fork。 |
| `/agents report <id>` | 立即查看状态、待答问题或最新完成的报告。 |
| `/agents wait <id> [秒]` | 异步等待报告或问题，默认 30 秒，范围 0–120 秒。超时不会停止代理。 |
| `/agents answer <id> <问题ID> <回答>` | 回答指定问题。过期或已回答的 ID 不能再次使用。 |
| `/agents send <id> <任务>` | 在空闲子会话中开始新的后台轮次。 |
| `/agents steer <id> <指令>` | 纠正运行中的代理，在下一步边界注入指令。 |
| `/agents stop <id>` | 请求停止正在运行或等待回答的代理。 |
| `/search <query>` | 搜索当前 active branch；结果用 picker 展示。 |
| `/export [path]` | 导出当前 branch 为 `.md`、`.jsonl` 或 `.html`；默认 `goru-session-<id8>.md`。 |

## 本地修改与回退

每次用户请求是一个可选的回退点。内置文件工具在落盘前保存修改意图和原始内容。模型可以通过 tool_search 加载 apply_patch，提交带行号的统一文本补丁。使用 `--- a/path` 和 `+++ b/path`，新建或删除的一侧用 `/dev/null`。上下文与原文必须准确匹配。单批最多 128 个文件，原文合计最多 64 MiB，补丁和单文件各限 8 MiB。重命名请用 move_file。

修改默认保留。例如先执行 `/changes`，再用 `/changes <id>` 看改动。输入 `/changes reject <id> 2 4` 撤销第 2 和第 4 块，保留其余内容。操作会创建新快照，旧编号随之失效。创建、删除和大文件只支持按文件撤销。用 `/rewind` 选择用户消息可回退多轮。Shell 和外部工具的副作用不在快照内。

补丁、合并和回退先预检整批内容，逐文件替换。若执行失败，逆序恢复已写文件。外部并发修改会阻止覆盖和回滚，应根据错误检查相关文件。中途崩溃可能留下部分改动和待核对的快照。其他进程仍可看到中间状态。

## 交互终端

前台 run_command 和 `!命令` 显示实时输出。每个通道最多推送 64 KiB，完成后显示有界结果。模型可用 background=true 加 interactive=true 启用输入管道，或在 Unix 上设 tty=true。write_stdin 原样发送，提交命令时应包含换行。请勿通过工具发送密码。PTY 合并两路输出并使用固定的 120×32 窗口。

1. 输入 `/tasks tty sh -i`，通过审批后用 `/tasks list` 查看完整 ID。TUI 交互终端超时为 1 小时。
2. 输入 `/tasks send <id> cd src`，再输入 `/tasks send <id> pwd`。两次命令运行在同一进程中。
3. 用 `/tasks log <id>` 看最新输出，追加页码查看每页 16 KiB 的日志。只保留最新 256 KiB，窗口会随输出滚动。模型可用 bash_output 的 offset 和 limit。
4. 用 `/tasks eof <id>` 发送 EOF，或用 `/tasks stop <id>` 终止任务。取消按进程组处理，自行创建新会话的外部进程可能逃离原组。

## 后台代理协作

Git 根目录中的可写后台任务自动使用独立的 detached HEAD 工作树。起点为最近提交，不包含父目录未提交修改。只读代理保留只读约束。非 Git 目录的后台任务降为只读。同步委派保持原工作区，传 `isolation="worktree"` 可以显式隔离。需要工作树但创建失败时直接报错。

隔离代理使用独立的文件、搜索和协作工具。仅在系统支持强制只读沙箱时提供命令验证；不继承绑定到父目录的插件或 MCP。主代理用 agent_changes 获得预览和摘要，再用 merge_agent 传入同一摘要。也可在 TUI 用 /agents diff、merge、discard。合并按文件校验父目录原始内容，冲突则整批拒绝，两个代理修改同一文件时需人工协调。合并进入父会话的回退记录，不自动提交。

退出时清理空工作树，保留未解决的修改并记录临时路径。重启后不会自动恢复子代理权限。可用 `git worktree list` 查找保留的目录，及时保存需要的修改。工作树隔离写入，不能用于分隔不可信租户。

例如，父代理委派了一次目录审查。输入 `/agents list` 找到子代理 ID，再用 `/agents wait <id>`。当子代理调用 `ask_parent` 时，状态变为 `waiting`，界面显示问题和带有两个 ID 的答复命令。将末尾的 `<answer>` 换为实际答案，提交后再次等待。报告完成后，可用 `/agents send <id> 追加检查测试覆盖率` 延续原会话。父轮次忙时也能查看和回答问题，发送新任务需等父轮次结束。

模型通过 `spawn_agent` 默认同步委派。指定 `background=true` 会返回子会话 ID。模型可以调用 `list_agents`、`wait_agent`、`answer_agent`、`send_agent` 和 `cancel_agent`。模型的等待参数 `timeout_ms` 使用毫秒，默认 30000，范围 0–120000。0 表示立即查询。模型答复和取消按写操作审批。后台代理不能使用父轮次的用户交互回调，需要用户审批的操作会被拒绝。

后台费用记录在子会话，同一根轮次共享费用上限和并发名额。删除空闲父会话会取消并等待后台后代，关闭关联浏览器和 shell，保留子会话历史和独立 fork。退出 Goru 会取消并等待后台代理。`-p`、`run` 和 `exec` 单次调用只支持同步委派。

正常完成显示 `completed`，失败显示 `failed`，取消显示 `cancelled`，没有终态记录时显示 `interrupted`。费用或步数耗尽时显示 `cost_limit` 或 `max_turns`。重启后可读取 SQLite 已保存的最终报告。待答问题和原始授权范围只在进程内有效，重启后请重新委派。

## 附件

### `@file`

- `@README.md`、`@src/main.go`、`@"docs/a b.md"`。
- 只接受 workspace 内相对路径；拒绝绝对路径、`~`、Windows drive/UNC、`..`、控制字符。
- 单文件最多 64 KiB，总计 256 KiB，最多 20 个。
- 二进制、目录、策略拒绝（deny/ask）或不存在文件会跳过，并在 attachment 块中提示。
- 文件内容用 `<untrusted-data>` 包裹；`Message.Metadata` 保留 `original_prompt` 和 `mentions`。
- Tab 补全 workspace 路径；带空格的路径会插入 `@"..."`。

### 图片

- macOS/Linux：`Ctrl+V` 或 `/paste` 读剪贴板 PNG。
- Windows：`Alt+V` 或 `/paste`；`Ctrl+V` 保留文本粘贴。
- `/paste clear` 清除草稿图片。
- 只接受 PNG，最大 10 MiB；附件行显示数量/文件名，不渲染 base64。
- 图片随 `TurnInput.Images` 发送给支持视觉的 provider。

## 导出与隐私

`/export` 只在 workspace 内写文件，权限 0600，最大 8 MiB。导出内容是原始 session 数据，可能包含敏感信息；不会自动上传，也不会嵌入图片 base64。

## Windows/CMD

- 启动时保存并设置 console code page 65001，退出时恢复。
- 推荐 Windows Terminal；CMD 下使用 `goru --version`、`goru doctor` 等 smoke 检查。
- 原生 OS sandbox 不可用；`sandbox.require=true` 需要改为 `off` 或允许 fallback。
- CI 运行 `scripts/test-windows.ps1`，覆盖 `--help`、`run --help`、`doctor --json`、`cmd.exe` 启动和 `--prompt` 拒绝路径。
