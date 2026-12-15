# 同一套文件分析工具用于 TUI 和 Web

在仓库根目录执行以下命令，虚拟环境放在工作区之外。

```sh
uv venv /tmp/goru-office-venv
uv pip install --python /tmp/goru-office-venv/bin/python -r examples/office/requirements.txt
```

将以下字段合并到用户配置。将 /repo 和 /workspace 替换为实际绝对路径。启动 TUI 和 serve 时都使用相同的 --workspace。只在信任的单工作区启用。工具仅接受工作区顶层、inputs 和 Goru 上传目录中的普通文件。

```json
{
  "files": {"max_upload_bytes": 52428800, "max_session_artifacts": 128},
  "skills_dirs": ["/repo/examples/office/skills"],
  "mcp_servers": {
    "analysis": {
      "enabled": true,
      "required": true,
      "transport": "stdio",
      "command": "/tmp/goru-office-venv/bin/python",
      "args": ["/repo/examples/office/analysis_server.py", "/workspace"],
      "require_confirmation": true
    }
  }
}
```

启动 Web 前设置固定的 `GORU_SERVE_TOKEN`，运行 `goru serve --files --workspace /workspace`。用 `GET /readyz` 检查必需的 MCP 是否能列出工具。用带 Bearer 令牌的 `GET /api/v1/doctor` 查看 `file_limits`。上述配置允许单个上传或发布文件最大 50 MiB，内置编辑与回退仍限 8 MiB。

例如，上传 sales.xlsx 或将它放在工作区根目录，然后要求 Agent 使用 file-analysis 技能，列出工作表，核对“销售”表的标题，从第 2 行开始汇总第 3 列并报告空值数。Web 中可以另请 Agent 写 Markdown 并发布下载。

示例只读，支持 50 MiB 以内的 UTF-8 CSV、XLSX 和文字 PDF。表格预览每次最多 20 行、24 列、每格 128 字符。求和读取指定列到表末，支持最多 12 位整数和 6 位小数。公式仅读缓存。PDF 不做 OCR。解析不可信文档前应在独立受限容器中运行，限制 CPU、内存、网络及可访问目录。示例本身不提供租户隔离。
