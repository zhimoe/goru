# 同一套文件分析工具用于 TUI 和 Web

在仓库根目录执行以下命令，虚拟环境放在工作区之外。

```sh
uv venv /tmp/mote-office-venv
uv pip install --python /tmp/mote-office-venv/bin/python -r examples/office/requirements.txt
```

将以下字段合并到用户配置。将 /repo 和 /workspace 替换为实际绝对路径。启动 TUI 和 serve 时都使用相同的 --workspace。只在信任的单工作区启用。工具仅接受工作区顶层、inputs 和 Mote 上传目录中的普通文件。

```json
{
  "files": {"max_upload_bytes": 52428800, "max_session_artifacts": 128},
  "skills_dirs": ["/repo/examples/office/skills"],
  "mcp_servers": {
    "analysis": {
      "enabled": true,
      "required": true,
      "transport": "stdio",
      "command": "/tmp/mote-office-venv/bin/python",
      "args": ["/repo/examples/office/analysis_server.py", "/workspace"],
      "require_confirmation": true
    }
  }
}
```

启动 Web 前设置固定的 `MOTE_SERVE_TOKEN`，运行 `mote serve --files --workspace /workspace`。用 `GET /readyz` 检查必需的 MCP 是否能列出工具。用带 Bearer 令牌的 `GET /api/v1/doctor` 查看 `file_limits`。上述配置允许单个上传或发布文件最大 50 MiB，内置编辑与回退仍限 8 MiB。

例如，上传 sales.xlsx 或将它放在工作区根目录，然后要求 Agent 使用 file-analysis 技能，列出工作表，核对“销售”表的标题，从第 2 行开始汇总第 3 列并报告空值数。Web 中可以另请 Agent 写 Markdown 并发布下载。

`analysis_server.py` 是只读分析服务，支持 50 MiB 以内的 UTF-8 CSV、XLSX 和文字 PDF。表格预览每次最多 20 行、24 列、每格 128 字符。求和读取指定列到表末，支持最多 12 位整数和 6 位小数。公式仅读缓存。PDF 不做 OCR。

`server.py` 是写操作的办公生成服务，可在配置的 `mcp_servers` 中另行添加：

```json
{
  "office": {
    "enabled": true,
    "required": true,
    "transport": "stdio",
    "command": "/tmp/mote-office-venv/bin/python",
    "args": ["/repo/examples/office/server.py", "/workspace"],
    "require_confirmation": true
  }
}
```

提供 `docx`（标题、段落、要点、表格）、`pptx`（封面和内容页，含要点和备注）、`chart`（PNG 柱状/折线/饼图）和 `settlement`。生成文件写入工作区下新建的 `document-*`、`slides-*`、`chart-*` 或 `settlement-*` 目录并返回相对路径，不覆盖已有文件。文本和数值有长度与数量上限，文件名不得越出工作区；输出文件字节数受 Mote 发布/文件配置限制。`settlement` 的输入 CSV 固定限制为 8 MiB（与分析服务及上传配置无关），大于 8 MiB 的样本请使用分析 MCP 读取后再生成其他文档。Web 会话中对返回路径调用 `publish_artifact` 后下载；TUI 直接使用本地路径。

### 20 MiB 对照验收

1. 使用上面的配置（`files.max_upload_bytes` 为 50 MiB）。在工作区根目录放一个约 20 MiB 的 CSV，并在 Web Terminal 上传同一文件；或直接以工作区根目录路径（TUI）和 `mote-upload-*` 路径（Web）调用 `sum_column`。
2. 两次调用应返回相同的 `total`、`count` 和 `blanks`，并报告来源路径与范围。随后用 `chart`/`docx`/`pptx` 基于核对后的数值生成文件，Web 端发布并刷新后再次下载，核对 SHA-256。
3. 自动化回归：`python -B -m unittest discover -s examples/office -v` 覆盖 20 MiB 根目录/上传目录求和一致性与文档生成；Go 测试 `TestTwentyMiBUploadPublishAndRestartDownload` 覆盖 20 MiB 上传、发布及重启后下载。

解析不可信文档前应在独立受限容器中运行，限制 CPU、内存、网络及可访问目录。示例本身不提供租户隔离。
