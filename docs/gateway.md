# 多租户网关（mote-gateway）

`mote serve` 仍是单工作区执行单元：一个实例、一个受信任工作区、一个服务令牌。需要把互不信任的租户放到同一入口时，使用独立控制面 `platform/gateway` 与 `cmd/mote-gateway`。网关不把多租户逻辑塞进内核：它维护用户、租户、角色、工作区归属、会话归属、配额和对象存储，并只把已授权的请求转发给每个工作区独立的 `mote serve` worker；worker 令牌只存在于网关与执行环境，不下发浏览器。

## 启动

```sh
go build -o bin/mote-gateway ./cmd/mote-gateway
MOTE_GATEWAY_SIGNING_KEY='replace-with-32+-random-bytes' \
  ./bin/mote-gateway \
  --listen 127.0.0.1:8090 \
  --data-dir /var/lib/mote-gateway \
  --worker-image mote:latest \
  --worker-network mote-workers \
  --worker-bind 127.0.0.1 \
  --secure-cookies
```

- 网关默认监听回环地址，放在 TLS 反向代理后；`--secure-cookies` 默认开启。未配置 `MOTE_GATEWAY_SIGNING_KEY` 时每次启动随机生成密钥，重启后旧的上传/下载签名 URL 失效。
- 未提供 `--worker-image` 时仍可登录和查看状态，但创建工作区会返回 503。
- 元数据默认使用 `<data-dir>/gateway.db`（SQLite WAL），对象存储在 `<data-dir>/objects`，临时上传在 `<data-dir>/tmp`，快照在 `<data-dir>/backups`。对象、临时文件与备份均按敏感数据保护。
- 实际部署应把网关放在受控的容器/主机内，限制管理端口；单网关进程适合基础部署，高可用与多实例共享需要外部数据库和对象存储。

## 身份、角色与归属

| 接口 | 说明 |
|---|---|
| `POST /api/auth/register` | `{email,password,name,tenant_name}` 创建用户、个人租户和 owner 成员关系，返回 Bearer 令牌并设置 HttpOnly `SameSite=Strict` Cookie。`--disable-registration` 可关闭自助注册。 |
| `POST /api/auth/login` | 校验密码，签发带过期时间的会话令牌（默认 7 天），返回令牌并设置 Cookie。密码使用 PBKDF2-SHA256 加盐哈希。 |
| `POST /api/auth/logout` | 撤销当前令牌并清除 Cookie。 |
| `GET /api/auth/me` | 返回用户及其租户成员关系。 |
| `GET/POST /api/tenants/{tid}/members` | owner/admin 列出或创建成员（`viewer`、`member`、`admin`、`owner`）。只有 owner 能创建 owner。 |
| `GET/POST /api/tenants/{tid}/workspaces` | 租户成员可列出工作区；owner/admin 可创建工作区。 |

角色权限自低到高为 `viewer < member < admin < owner`：

- 所有读写会话接口都要求调用者是**该会话的创建者**；同一工作区内的其他用户（包括租户 owner/admin）看到的是 404，不泄露会话是否存在。
- 创建/提示/上传/审批需要 `member` 及以上；只读状态、消息、事件和下载允许 `viewer`（仍需会话归属）。创建工作区、删除工作区和管理成员需要 `admin` 及以上。
- 使用 Cookie 认证的非只读请求若带 `Origin`，必须与当前 Host 同源；跨站 Cookie 请求被拒绝。API 客户端可使用 `Authorization: Bearer <token>`。
- 所有会话、工作区、交互和文件操作都先校验租户成员关系与会话归属。跨租户访问返回 403，跨账号访问其他用户的会话返回 404。

## 配额

工作区创建时可指定 `quotas`，零值使用默认：

| 字段 | 默认 | 作用 |
|---|---|---|
| `max_sessions` | 50 | 网关记录的会话数上限，超出返回 429 `quota_exceeded`，不发起 worker 创建请求。 |
| `max_storage_bytes` | 512 MiB | 工作区上传与归档产物总字节数上限。 |
| `max_daily_prompts` | 500 | 每工作区每 UTC 日提示次数。相同会话与幂等键的成功请求重放不重复计数，改变输入返回 409。worker 非 2xx 时回滚本次新增计数。 |
| `max_upload_bytes` | 50 MiB | 单个上传和签名上传上限。新建 Docker worker 以 `--max-upload-bytes` 同步该配置，已运行的旧 worker 需更新启动参数。 |

`GET /api/workspaces/{wid}/usage` 返回会话数、存储字节、当日提示次数、日期和配额。并发/模型费用计费尚未在网关实现，按部署需要接入外部计费系统。

## 会话、SSE 与审批代理

升级时先更新 worker，再更新网关。网关使用 `If-None-Match: *` 请求独占创建，并检查 worker 的 `Mote-Session-Created: true` 回执。旧 worker 不提供回执，网关会拒绝登记。直接调用 worker 时省略该请求头仍可恢复已有会话。创建与 Fork 均预留配额，成功后登记归属。

工作区路由集中在 `/api/workspaces/{wid}/...`，网关转发到该工作区 worker 的 `/api/v1/...`：

- `GET/POST /api/workspaces/{wid}/sessions`：列出当前用户会话或创建会话（自动记录创建者）。`DELETE /api/workspaces/{wid}/sessions/{sid}` 删除会话并清理网关文件快照与对象。清理失败返回 503 `cleanup_pending`，保留清理记录，再次调用 DELETE 可重试。
- `POST .../sessions/{sid}/prompt`、`/cancel`、`/steer`、`/compact`、`/fork`、`/rewind`、`/rename` 转发到 worker；`prompt` 预留当日配额，`Idempotency-Key` 与 `X-Request-ID` 透传。
- `GET .../sessions/{sid}/state`、`/messages`、`/traces`、`/queue`、`/runs/{turnID}` 透传；`/state` 同时记录待审批/待提问的归属。
- `GET .../sessions/{sid}/events` 透传 SSE，保留 `Last-Event-ID` 重连；网关逐行转发并在观察到 `approval_required`/`ask_required` 时记录交互归属，在 `approval_resolved`/`ask_resolved`/`done` 时清理。
- `POST /api/workspaces/{wid}/approvals/{id}` 与 `/asks/{id}`：只有对应会话的拥有者和记录过的交互 ID 才能回复；未记录或属于他人的交互返回 404。页面刷新后先查 `/state` 会重建待处理交互归属。重复回复返回 404。
- 网关只透传 `Content-Type`、`Idempotency-Key`、`X-Request-ID` 与 `Last-Event-ID`，不转发浏览器端凭证；WebSocket 暂未代理，客户端使用 HTTP + SSE。

## 文件与对象存储

文件保存到对象存储并通过短期 HMAC 签名 URL 传输；网关在解引用前校验会话归属，worker 不可直接访问平台令牌：

| 接口 | 说明 |
|---|---|
| `POST .../sessions/{sid}/uploads?name=...` | 直接上传：流式写入临时文件并限制大小，写入对象存储后转发到 worker `/uploads`，记录文件路径、大小与 SHA-256。 |
| `POST .../sessions/{sid}/uploads/init` | `{name,size,sha256}` 预留文件并返回短期 `upload_url`（`/api/object-upload/{token}`）。 |
| `PUT /api/object-upload/{token}` | 无须 Bearer，仅凭签名 URL PUT 原始字节；校验声明大小与 SHA-256，不匹配删除对象并返回 400。 |
| `POST .../sessions/{sid}/uploads/{fileID}/complete` | 会话拥有者确认后把对象内容转发到 worker `/uploads`，记录 worker 路径，状态变为 `complete`。重复确认幂等。 |
| `GET .../sessions/{sid}/artifacts` | 读取 worker 产物列表，把未归档产物拉取到对象存储并记录；待完成上传不显示。 |
| `GET .../sessions/{sid}/artifacts/{artifact}` | 按网关文件 ID 或 worker 产物 ID 从对象存储下载，支持 `ETag` 与 `If-None-Match`（304）。 |
| `POST /api/workspaces/{wid}/files/{fileID}/download-url` | 校验工作区成员及会话归属后签发短期下载 URL。 |
| `GET /api/object-download/{token}` | 无须 Bearer，仅凭签名 URL 下载对象；过期或篡改返回 403。 |

当前对象存储实现是本地目录（原子写入、`os.Root` 路径约束、0600 文件/0700 目录）；`ObjectStore` 接口可替换为 S3/OSS。尚未实现恶意文件扫描、媒体预览界面、对象生命周期清理任务与多实例对象一致性。删除工作区会删除容器/卷并尽力清理对象；删除会话会清理对应文件记录与对象。

## 容器隔离与生命周期

`DockerRunner` 为每个工作区创建：

- 独立命名卷 `mote-ws-<workspace-id>`，挂载到 `/var/lib/mote`（包含 `/var/lib/mote/work`、`data`、`config`）。
- 独立容器 `mote-ws-<workspace-id>`，`--restart unless-stopped`，限制 `--cpus`、`--memory`、`--pids-limit`，启用 `--cap-drop ALL`、`--security-opt no-new-privileges`、`--read-only` 根文件系统和 `--tmpfs /tmp:rw,noexec,nosuid,size=64m`。
- 仅绑定回环地址的配置范围内空闲端口到容器 4096，网关通过该端口访问 worker；创建后可等待 `/readyz` 成功再发布工作区，失败时销毁 worker。
- `Snapshot`/`Restore` 使用禁用网络（`--network none`）的辅助容器对卷执行 `tar` 备份与恢复，拒绝备份目录外的路径和非法文件名字符。
- 工作区删除时 `Destroy` 删除容器和卷。`MOTE_SERVE_TOKEN` 通过容器环境注入，不会出现在 API 响应或浏览器端。

仍需在目标环境完成：真实 Docker/容器运行时集成测试、出口网络策略（`--worker-network` 只能指定网络，阻断私网/元数据/外网需由容器网络或防火墙实现）、空闲快照/唤醒调度、并发路由压测和卷备份定期验证。`platform/gateway` 的测试使用假 worker 覆盖路由/权限/对象流程，并用注入的 docker 命令验证参数与快照命令构造；见 [网关回归](../platform/gateway/gateway_test.go) 与 [运行器测试](../platform/gateway/runner_test.go)。
