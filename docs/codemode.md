# Goru Codemode 完整教程与实战 Demo

## 1. 什么是 Codemode？为什么需要它？

在传统 ReAct / Tool-Use 循环中，如果 Agent 需要：
1. 用 `glob` 找出 30 个 Go 文件，
2. 逐一 `read_file` 统计每个文件的行数与包名，
3. 再调用某个 MCP / 插件工具做汇总计算，

模型通常要来回发起 **10~30 轮 LLM 请求**，且把几十 KB 的中间文件内容全部塞进上下文窗口，既慢又费 Token。

**Goru Codemode**（内置工具 `codemode`，实现见 [internal/tools/codemode/codemode.go](file:///Users/zhimoe/code/goru/internal/tools/codemode/codemode.go)）借鉴了 `pi-codemode` 与 `oi` 的设计：
- 模型在**单次工具调用**中编写一小段 JavaScript / TypeScript 代码；
- Goru 在全新隔离的 **MoeJS 沙箱**中执行该脚本，并通过 `callTool(name, args)` 串联调用任意内置工具、MCP 工具或插件工具；
- 中间数据全部在 JS 沙箱内存中过滤、聚合、计算，**只将精炼后的最终结果返回给 LLM 上下文**！

---

## 2. 安全与审计保证（不绕过任何防线）

Codemode **不是**“后门 Shell”，每一次内部调用都经过完整控制面：

1. **独立沙箱隔离**：每次 `codemode` 调用都创建全新的 `moejs.Runtime`，默认限制 `64 MB` 内存、禁用 `eval`/`new Function`，并强制超时中断（默认 `30s`，最大 `120s`）。
2. **禁止递归**：脚本内禁止嵌套调用 `callTool("codemode", ...)`。
3. **全链路门控**：脚本内每一次 `callTool(name, args)` 都直接走 `Engine.ExecuteToolGate`：
   - 触发插件 `before_tool` / `after_tool` 钩子；
   - 触发 `PolicyEngine` 权限判断与人类审批（`ask` / `auto-edit` / `read-only` / `full-auto`）；
   - 触发敏感密钥脱敏（`Redactor`）与 `<untrusted-data>` 污点包裹；
   - 写入 SQLite 追加式**安全审计日志**（`goru audit` 可查到每一条内部调用记录）。

---

## 3. Codemode 工具接口与脚本 API

### 工具入参（JSON Schema）

| 参数 | 类型 | 说明 |
| :--- | :--- | :--- |
| `code` | `string`（必填） | 要执行的 JS 或 TypeScript 函数体（支持 `return` 返回值） |
| `timeout_sec` | `integer`（可选） | 执行超时秒数，默认 `30`，上限 `120` |

### 脚本内可用全局函数

- `callTool(toolName: string, args?: Record<string, any>): string`
  调用任意已注册工具（如 `glob`、`read_file`、`grep`、`git_status`、`mcp__*`、自定义插件工具等），返回该工具的字符串输出。
- `print(...args: any[]): void`
  将日志输出收集到标准输出缓冲区，随结果一并返回给模型。
- `return value`
  返回值会自动序列化为 `Result: <JSON>` 附加在输出末尾。

---

## 4. 典型使用场景示例

### 场景 A：单轮统计代码仓库各目录文件数与总行数（省 90%+ Token）

```ts
const raw = callTool("glob", { pattern: "internal/**/*.go" });
const files = raw.split("\n").filter((f: string) => f.trim().endsWith(".go"));

let totalLines = 0;
const byPkg: Record<string, number> = {};

for (const f of files) {
  const content = callTool("read_file", { path: f, start_line: 1, end_line: 2000 });
  const lines = content.split("\n").length;
  totalLines += lines;
  const pkg = f.split("/").slice(0, 2).join("/");
  byPkg[pkg] = (byPkg[pkg] || 0) + 1;
}

print("Scanned Go files:", files.length);
return { file_count: files.length, total_lines: totalLines, packages: byPkg };
```

### 场景 B：串联内置工具 + MoeJS 插件工具做发布前评估

```ts
const status = callTool("git_status", {});
const changedFiles = status.split("\n").filter((l: string) => l.trim().length > 0);
const estimate = callTool("estimate_story_points", {
  files: Math.max(1, changedFiles.length),
  complexity: changedFiles.length > 5 ? "high" : "medium"
});
return { changed_count: changedFiles.length, estimate: JSON.parse(estimate) };
```

### 场景 C：批量调用 MCP 业务工具并做数据聚合（业务 Agent 场景）

当业务 Agent 挂载了数据库/CRM/OA MCP Server 后，模型可直接用 `codemode` 拉取多个接口结果并在沙箱中做 Join/过滤/统计，最后只把结构化 JSON 交给模型生成汇报。

---

## 5. 在 CLI、Web Terminal 和 Go/Python 中如何触发 Codemode

### 方式 1：CLI / Web Terminal 对话直接要求模型使用

```bash
# 终端 TUI 或无头模式
goru -p "请使用 codemode 工具统计本仓库 internal/ 下所有 Go 文件数量和最大文件，不要逐个 read_file"
```

### 方式 2：运行仓库内置的可执行 Demo（零 API Key 即可跑通！）

我们提供了一个完整的可运行 Go Demo：[examples/codemode/main.go](file:///Users/zhimoe/code/goru/examples/codemode/main.go)，它会：
1. 初始化一个真实的 Goru Runtime（使用模拟 LLM 触发真实 `codemode` 工具，无需外部 API Key）；
2. 动态加载示例插件 [examples/plugins/git_guard.js](file:///Users/zhimoe/code/goru/examples/plugins/git_guard.js)；
3. 在一轮 Turn 内让模型执行一段 TypeScript Codemode 脚本，串联调用 `glob` + `read_file` + 插件工具 `estimate_story_points`；
4. 打印流式事件、Codemode 聚合后的精炼输出，以及 SQLite/Memory 中自动落盘的**安全审计日志**（展示每一次内部 `callTool` 的审计记录）。

运行命令：

```bash
go run ./examples/codemode
```
