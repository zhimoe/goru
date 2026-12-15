# Local TUI 与 Web Agent 开发清单

基于 Gemini 报告对照当前代码。按交付顺序推进，每阶段独立验收。单工作区共享信任边界，session 不能隔离租户。

## 第一阶段 · 内置 Web 与 TUI 共存

- [x] 基线核对。已有内嵌 Web 文件面板、SSE/WS、审批与提问、SQLite 快照下载和 /health。审批走 /approvals/{id} 和 /asks/{id}。保留现有 CLI、TUI 和 HTTP 契约。
- [x] G1 配置上传和发布大小、会话总数。验证两种存储的超限行为，Web 展示生效值。编辑、回退和本地导出仍限 8 MiB。
- [x] G3 增加存活和就绪探针，验证关闭、工作区不可写及数据库故障。
- [x] G1 注册 inputs 下的挂载文件，校验 SHA-256，保留不可变下载。显式清理仅覆盖托管上传，验证不会删除用户输出或外部源文件。
- [x] G4 [共享 MCP 和分析 Skill](../../examples/office/analysis.md) 已验证 CSV 求和、分区读取 XLSX 和分页 PDF。
- [ ] G4 追加 DOCX、PPTX 和图表生成。用同一组样本在 TUI 与 Web 比对结果，验证 20 MiB 文件和刷新后下载。

## 第二阶段 · 执行可靠性

- [x] G2 在既有 followup 队列上实现 FIFO 交接。HTTP 默认 reject，支持 steer 和 enqueue。SQLite 同事务出队、创建任务，保留排队 ID。测试覆盖并发幂等、撤回、取消、恢复、WebSocket 重连和过期租约显式重试。
- [x] G3 受保护的 Prometheus 指标和 JSON 轮次日志，测试鉴权、请求关联、排队计数和敏感信息。
- [ ] G5 验证 internal/proc 的进程组取消覆盖，补浏览器回收和限流脱敏的输出事件。测试长命令、断线和退出。
- [x] G6 [Python 异步 SDK](../../sdk/python/goru_sdk/async_client.py)。真实服务与模拟模型联测审批、队列、文件和 SSE 断线续传。
- [ ] G6 Windows 沙箱兼容性和可选检索 MCP。

## 第三阶段 · 独立 Web 平台

- [ ] W1/W3/W5 独立网关负责身份、归属、配额、SSE 重连和审批代理。验证跨账号访问拒绝。
- [ ] W2 每工作区独立容器、密钥和卷，限制出口与资源。验证空闲快照、唤醒和并发路由。
- [ ] W4 对象存储直传、扫描、归档和预览。验证销毁实例后恢复历史和产物。公网发布前完成隔离和压力测试。
