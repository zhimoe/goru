# 子代理与工作树

`spawn_agent` 默认同步运行，沿用父工作区。需要隔离可写任务时传 `isolation: "worktree"`。单次 CLI 只支持同步委派。TUI 中可用 `background: true` 启动后台任务。

已有提交的 Git 根目录中的可写后台任务自动使用独立的 detached HEAD 工作树。起点为最近提交，不包含父目录未提交修改。只读代理保留只读约束。工作区根目录没有 `.git` 时，后台任务默认降为只读，包括从仓库子目录启动的情况。需要工作树但创建失败时直接报错。

隔离代理使用独立的文件、搜索和协作工具。仅在系统支持强制只读沙箱时提供命令验证；不继承绑定到父目录的插件或 MCP。主代理用 agent_changes 获得预览和摘要，再用 merge_agent 传入同一摘要。也可在 TUI 用 /agents diff、merge、discard。合并按文件校验父目录原始内容，冲突则整批拒绝，两个代理修改同一文件时需人工协调。合并进入父会话的回退记录，不自动提交。

退出时清理空工作树，保留未解决的修改并记录临时路径。重启后不会自动恢复子代理权限。可用 `git worktree list` 查找保留的目录，及时保存需要的修改。工作树隔离写入，不能用于分隔不可信租户。

## 父会话工具

| 工具 | 参数与约束 |
|---|---|
| `agent_changes` | 传 `agent_id` 查看空闲子代理的工作树差异和摘要。 |
| `merge_agent` | 传 `agent_id` 和预览返回的 `digest` 确认合并。父目录文件冲突或摘要失效时重新审查。 |
| `list_agents` | 列出直接子代理的 `agent_id`、profile、状态及待答问题。 |
| `wait_agent` | 传 `agent_id` 和可选的 `timeout_ms`，等待终态或问题。超时返回 `timed_out=true`，任务继续。完成后读取当前分支末尾的助手正文，不返回思考内容。 |
| `ask_parent` | 仅后台代理可传 `question`。每个代理同时只能有一个待答问题，等待受轮次超时和取消约束。 |
| `answer_agent` | 传 `agent_id`、`question_id`、`answer`，只接受一次。按写操作审批。 |
| `send_agent` | 传 `agent_id` 和 `message`，复用空闲子会话。模型还需有 `spawn_agent` 工具权限。沿用原始限制，与当前父级和 profile 权限取交集。 |
| `cancel_agent` | 传 `agent_id` 请求取消。按写操作审批。 |

工具通过当前轮次确定父会话。模型发起的后续任务计入本次父轮次预算，TUI 手动追加沿用原委派预算。后台报告可从 SQLite 恢复，问题和追加任务所需的授权范围保存在内存。重启后无法向旧代理发送新任务。单次 CLI 拒绝后台启动和后台追加。

并发、费用与白名单见[运行参数](configuration.md#运行参数)。完整交互示例见 [TUI 后台代理协作](tui-commands.md#后台代理协作)。
