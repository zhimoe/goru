# Mote 全仓工程化审计与分批验收计划

审计日期为 2026-12-18，基线为 `main@2b9ed3f81cf794561cd490a275f7904e0672ffb8`。所有路径相对仓库根目录，行号对应审计基线。以下风险与验收标准保留审计时的描述，标注“现见”的引用对应修复版。实施结果见[分批实施与验收](#分批实施与验收)。

**P0-01 已修复。** 真实 HTTP Handler 与 SQLite 回归测试覆盖跨用户重名和登记失败。部署时先升级 worker，再升级网关。旧 worker 缺少独占创建回执，网关会拒绝登记，详见[升级说明](../gateway.md)。

| 优先级 | 项数 | 处理依据 |
|---|---:|---|
| P0 | 1 | 可能造成跨用户数据损失，建议阻断相关功能发布 |
| P1 | 9 | 权限、业务契约、并发正确性与数据一致性 |
| P2 | 13 | 架构、静态防线、测试可靠性与可观测性 |
| P3 | 6 | 代码洁净、文档和 Agent 指令维护 |

## 审计范围与证据

基线共 351 个受控文件，其中 Go 生产文件 153 个、测试文件 118 个。对全仓做结构盘点，对会话、权限、队列、存储、SDK 和 Agent 指令等关键链路做源码追踪。以下风险包括按代码路径推断的失败情形，尤其是并发、故障注入和重启场景，需用各项验收用例验证。

| 基线检查 | 结果 |
|---|---|
| Go 格式与仓内依赖图 | gofmt 通过。35 个生产包未发现包级环，未确认现有显式允许列表中的越层导入 |
| TypeScript 源码和测试类型检查 | 两套 tsconfig 的 tsc --noEmit 均通过 |
| 额外开启未使用符号检查 | 1 个未使用导入 |
| 单独开启 exactOptionalPropertyTypes | 29 个编译诊断 |
| 文档路径与行号 | CI 范围内的 verify-refs 检查通过 |
| 初次只读审计未执行 | Go 全量测试、Race、Vet、Lint、Python 与 Node 运行时集成测试、耗时基准 |

保留现有 Go 格式、Vet、Lint、Race、依赖边界、Windows、原生沙箱及交叉构建检查，保留 SDK 类型检查、配置样例测试和审计脱敏。改进重点是让资源归属、权限、版本比较和状态转换由实现强制执行，并让失败可追踪。

## P0 · 数据安全

### P0-01 创建重名会话可能删除其他用户已有的会话

**位置**　`platform/gateway/gateway.go:349-414`、`platform/gateway/store.go:421-436`、`internal/transport/httpapi/sessions.go:27-44`、`internal/core/engine/engine.go:287-305`、`internal/transport/httpapi/control.go:91-108`、`internal/core/runtime/runtime.go:186-193`。

**风险**　worker 的创建接口调用 EnsureSession，找到旧会话也返回 201。Gateway 随后登记归属，遇到重名、配额或数据库错误就请求删除该 ID。具备同工作区创建权限的成员提交已有 ID 时，补偿可能删除其他用户的空闲会话，留下失效的归属记录。补偿请求的响应体也未关闭。

**最小修复**　保留内部 EnsureSession 语义，为 Gateway 增加独占创建能力。先预留归属和配额，确认资源由本次请求新建才允许补偿。关闭响应体并记录补偿失败。

**验收**　真实 worker Handler 与 SQLite 联测。同用户重试、其他成员重名、配额已满均保留原会话、消息和归属。并发同 ID 至多成功一次。注入登记失败，仅回收本次新建资源。

## P1 · 业务正确性与可靠性

### P1-01 Fork 未登记子会话归属和配额

**位置**　`platform/gateway/gateway.go:110`、`platform/gateway/gateway.go:471-494`、`internal/transport/httpapi/sessions.go:287-304`、`internal/core/engine/branch.go:32-45`。

**风险**　通用代理直接返回 worker 新建的会话。Gateway 没有对应归属记录，用户可能无法访问分支，配额统计也会漏计。

**最小修复**　为 Fork 注册专用处理器，复用创建会话的配额预留、归属登记和失败补偿。

**验收**　创建者能列出、查询、继续使用和删除分支，其他成员无法访问。超额无孤儿会话。Python 与 TypeScript SDK 均有端到端覆盖。

### P1-02 重启后首次文件写入可能使用全局权限

**位置**　`internal/core/runtime/artifacts.go:30-39`、`internal/core/runtime/artifacts.go:119-128`、`internal/core/runtime/sessions.go:65-68`、`internal/core/runtime/sessions.go:228-245`、`internal/security/policy.go:164-170`、`internal/transport/httpapi/artifacts_test.go:30-68`。

**风险**　上传和输入注册先读取内存策略，未恢复时回退到全局模式。恢复路径还忽略 SetSessionMode 错误。现有 plan 测试配置的是全局模式，未覆盖单会话重启。

**最小修复**　统一写入前的会话权限解析，先校验持久化模式。权限无法确定时拒绝写入并报告原因。

**验收**　全局 auto、单会话 plan，重启后无需先查询状态，首次上传和注册均返回 403。无效模式不会放宽权限，其他会话不受影响。

### P1-03 队列版本比较与写入存在竞态

**位置**　`internal/core/runtime/queue.go:132-141`、`internal/core/runtime/queue.go:165`、`internal/core/runtime/queue.go:195`、`internal/transport/httpapi/host.go:260-290`、`internal/store/jobs.go:346-358`、`internal/store/jobs.go:493-513`。

**风险**　两个请求可同时通过旧版本校验并覆盖彼此的修改。HTTP 在更新后才获取 broker 锁，SQLite 也分开提交数据修改和版本递增。

**最小修复**　在同一存储事务或内存锁内完成比较、修改和版本递增，直接返回提交版本。删除、清空也要原子更新版本。

**验收**　相同版本并发编辑仅一个成功，另一个返回 409。故障时内容与版本共同回滚。内存和 SQLite 并发用例各重复 100 次通过。

### P1-04 存储配额检查与资源预留分离

**位置**　`platform/gateway/files.go:59-67`、`platform/gateway/files.go:119-175`、`platform/gateway/files.go:210-221`、`platform/gateway/files.go:392-435`、`platform/gateway/store.go:495-500`、`platform/gateway/store.go:575-579`。

**风险**　普通上传、签名上传和产物归档都可能读取同一份剩余容量，分别获准后总量超限。

**最小修复**　事务内检查容量并写入预留。实际写入失败、取消或预留过期时释放容量。

**验收**　100 字节配额下，并发两个 60 字节请求最多一个成功。混合上传和归档也不超额，失败或过期后容量可复用。

### P1-05 并发签名上传可能误删对象或重复创建产物

**位置**　`platform/gateway/files.go:247-275`、`platform/gateway/files.go:293-321`、`platform/gateway/objects.go:88-92`、`platform/gateway/store.go:583-604`、`platform/gateway/types.go:141-151`。

**风险**　多个请求可能同时看到 pending 并写同一对象键。后提交失败的请求会删除共享对象。多个 complete 也可能先后上传到 worker，覆盖已完成记录。

**最小修复**　用类型化状态和条件更新独占写入与完成操作。使用独立临时对象，只有当前操作者能提交或清理。为中断操作设置恢复路径。

**验收**　并发 PUT 后成功对象仍可读取且摘要正确。并发 complete 只产生一个有效产物，重放返回相同 ID、路径与摘要。非法转换被拒绝，中断可恢复。

### P1-06 删除会话静默忽略清理失败

**位置**　`platform/gateway/gateway.go:420-445`、`platform/gateway/store.go:606-615`。

**风险**　worker 删除后，查询文件、删除对象、文件记录、归属和交互记录的错误均被忽略，接口仍返回 204。可能留下孤儿数据、错误配额和无法重试的删除操作。

**最小修复**　本地记录在同一事务中清理，外部清理保存可重试的任务和对象键。区分清理中与删除完成。

**验收**　注入数据库和对象存储故障，失败可诊断、可重试。重复删除幂等，最终会话、文件、交互和配额一致。

### P1-07 Fork 失败可能留下半成品分支

**位置**　`internal/core/engine/branch.go:44-68`、`internal/core/engine/context.go:100-108`。

**风险**　先创建分支，再逐条复制消息，中途失败会留下部分数据。上下文替换记录的复制和保存也可能静默失败。

**最小修复**　为分支复制提供存储级原子操作，SQLite 用事务，内存后端完整校验后一次提交。明确处理替换记录失败。

**验收**　第 N 条消息或上下文复制失败时无残留分支。成功后 ParentID、HeadEventID 和替换映射正确，两种后端共享契约测试。

### P1-08 幂等重试可能重复消耗每日提示配额

**位置**　`platform/gateway/gateway.go:552-572`、`internal/transport/httpapi/turn.go:40-73`、`docs/gateway.md:50`、`docs/gateway.md:60`。

**风险**　Gateway 在 worker 幂等判断前计数，重试返回已有轮次时仍会增加用量。配额耗尽后，原请求的合法重放也可能被拒绝。

**最小修复**　建议按逻辑轮次计数，明确该契约后，以工作区、会话和幂等键为唯一标识，用请求摘要校验内容，事务内去重和预留。

**验收**　同键同内容并发重试仅执行并计数一次，达到上限仍可重放；同键不同内容返回冲突。

### P1-09 Gateway 和 worker 默认上传限制不一致

**位置**　`platform/gateway/types.go:62-68`、`platform/gateway/runner.go:162-185`、`internal/config/config.go:551-554`、`internal/transport/httpapi/artifacts.go:43-47`、`config.example.json:2`、`docs/gateway.md:51`。

**风险**　Gateway 默认 50 MiB，worker 和样例默认 8 MiB。DockerRunner 未下发对应限制，签名对象可能已存入但最终确认失败。

**最小修复**　启动 worker 时同步限制，或读取实际能力并对外公布两端有效上限的较小值。预留前执行检查。

**验收**　默认部署下，普通与签名上传分别验证 8 MiB、8 MiB 加 1 字节、50 MiB、50 MiB 加 1 字节。结果符合公布值，拒绝后无残留对象和配额。

## P2 · 架构、静态防线与测试

### P2-01 架构测试未覆盖全部分层规则

**位置**　`internal/architecture/dependencies_test.go:50-92`、`internal/architecture/dependencies_test.go:109-119`、`internal/architecture/dependencies_test.go:187-208`、`docs/architecture.md:27-36`。

**风险**　文档规定 config 是叶子包，但显式叶子检查没有覆盖它。新工具包可进入通用兜底规则，新增生产包不一定要登记策略。

**最小修复**　合并包级策略表，显式登记每个生产包，包括没有仓内依赖的包。未登记包默认失败。

**验收**　构造 config 反向依赖、跨 transport 引用、未登记包，CI 均失败并显示文件、源包、目标包及规则。覆盖各平台生产文件。

### P2-02 Runtime 组装层职责集中

**位置**　`internal/core/runtime/runtime.go:77-148`、`internal/core/runtime/runtime.go:197-334`、[基线 runtime.go 第 334-601 行](https://github.com/zhimoe/mote/blob/2b9ed3f81cf794561cd490a275f7904e0672ffb8/internal/core/runtime/runtime.go#L334-L601)（现见 `internal/core/runtime/builtin_tools.go:25`）、[基线 runtime.go 第 795-1029 行](https://github.com/zhimoe/mote/blob/2b9ed3f81cf794561cd490a275f7904e0672ffb8/internal/core/runtime/runtime.go#L795-L1029)（现见 `internal/core/runtime/models.go:18`）、[基线 runtime.go 第 1029-1136 行](https://github.com/zhimoe/mote/blob/2b9ed3f81cf794561cd490a275f7904e0672ffb8/internal/core/runtime/runtime.go#L1029-L1136)（现见 `internal/core/runtime/runtime.go:392`）。

**风险**　直接仓内依赖数量为 runtime 20、cli 12、tui 9、browser 8、engine 7、Go SDK 6。组装需要较多依赖，但工具、Prompt、模型、凭据和生命周期集中在一个文件，扩大了测试和修改范围。

**最小修复**　先同包按职责拆文件，保持接口稳定。仅在测试或依赖隔离需要时抽取小接口。

**验收**　工具注册和模型管理可独立修改与测试，不新增反向依赖，SDK 与 transport 契约保持兼容。

### P2-03 队列版本读取失败被解释为 0

**位置**　`internal/core/runtime/queue.go:76-93`、`internal/core/runtime/queue.go:132-140`、`internal/transport/httpapi/host.go:262-275`、`sdk/python/mote_sdk/client.py:401-406`、`sdk/typescript/src/http.ts:525-526`。

**风险**　0 同时表示初始版本、未传检查条件、不支持版本和查询失败。SDK 还把缺失字段回退为 0。

**最小修复**　查询返回版本和错误，用可选类型表示 expected_revision。明确旧客户端兼容策略，统一 HTTP、RPC 和 SDK 契约。

**验收**　查询失败可见，显式 0 与省略参数可区分。缺失字段不会静默取消并发保护。

### P2-04 关键状态枚举与存储约束未对齐

**位置**　`internal/protocol/enums.go:41-56`、`internal/protocol/enums_test.go:26-35`、`internal/store/jobs.go:68-106`、`platform/gateway/types.go:108-119`、`platform/gateway/types.go:141-151`。

**风险**　RunStatus 合法值测试漏掉 queued，文件等状态仍使用字符串，非法拼写和状态回退缺少统一检查。

**最小修复**　集中命名类型、常量和转换规则。持久化前校验，完成旧数据兼容评估后增加 SQLite CHECK 约束。

**验收**　覆盖全部合法值和未知值，包括 queued。非法终态回退和无效状态写入均失败。

### P2-05 取消轮次时丢失持久化错误

**位置**　`internal/core/engine/run.go:430-446`、`internal/core/engine/run.go:152-155`。

**风险**　部分消息保存失败仍推进局部 headID，实际记录可能缺失。自动标题更新也忽略失败。

**最小修复**　只在持久化成功后推进 head。保留原始取消原因，结构化记录 session、turn、operation 及脱敏错误。

**验收**　注入写入错误时无虚假消息引用，可同时诊断取消和保存失败。标题更新失败可观测，日志不暴露模型内容。

### P2-06 不同入口的审计失败处理不一致

**位置**　`internal/core/runtime/user_command.go:60-74`、`internal/core/runtime/runtime.go:237-241`、[基线 runtime.go 第 887-891 行](https://github.com/zhimoe/mote/blob/2b9ed3f81cf794561cd490a275f7904e0672ffb8/internal/core/runtime/runtime.go#L887-L891)（现见 `internal/core/runtime/models.go:113`）、`internal/security/audit.go:44-56`、`internal/core/engine/gate.go:363`。

**风险**　工具入口记录审计写入失败，终端命令和模型切换忽略返回值。默认 Auditor 没有统一错误回调。

**最小修复**　集中处理脱敏诊断和失败计数，协调已有引擎日志及 RPC 回调。

**验收**　每次失败有且仅有一条诊断，包含可用的 session、turn、action 和 operation，密钥与敏感参数不出现在日志中。

### P2-07 项目指令的 32 KiB 上限未约束实际读取

**位置**　`internal/instructions/instructions.go:47-69`、[基线 runtime.go 第 654-658 行](https://github.com/zhimoe/mote/blob/2b9ed3f81cf794561cd490a275f7904e0672ffb8/internal/core/runtime/runtime.go#L654-L658)（现见 `internal/core/runtime/prompt.go:69`）。

**风险**　ReadFile 先完整分配再截断，标题等额外文本可能突破预算，按字节切分可能破坏 UTF-8。不存在与读取失败难以区分。

**最小修复**　使用工作区受限读取和 LimitReader，计入标题与分隔符，沿 UTF-8 边界截断。对读取异常报告诊断。

**验收**　超大文件读取量有界，总输出不超过预算，中文及其他多字节字符保持有效。缺失和读取失败可区分。

### P2-08 errcheck 的路径排除遗漏关键模块

**位置**　`.golangci.yml:11-20`、`platform/gateway/gateway.go:403`、`platform/gateway/gateway.go:436-444`、`internal/core/runtime/sessions.go:67`。

**风险**　check-blank 已开启，path-except 却排除了 Gateway、Runtime 和多数 transport，丢弃关键错误仍可通过检查。

**最小修复**　先约束新增问题，再逐步移除目录级豁免。仅保留按操作限定且解释原因的例外。

**验收**　故意忽略新增存储写入或权限修改错误时 CI 失败。历史例外有可追踪基线，资源清理例外有原因。

### P2-09 TypeScript 可选字段和未使用符号

**位置**　`sdk/typescript/tsconfig.json:12-18`、`sdk/typescript/src/rpc.ts:33`、`sdk/typescript/src/errors.ts:9`、`sdk/typescript/src/event-stream.ts:126`、`sdk/typescript/src/gateway.ts:527`。

**风险**　加强检查发现 1 个未使用的 TurnTrace 导入。单独开启 exactOptionalPropertyTypes 产生 29 个诊断，涉及可选字段缺失和显式 undefined 的混用。

**最小修复**　先启用 noUnusedLocals 和 noUnusedParameters，再按模块修复对象构造，最终启用 exactOptionalPropertyTypes。

**验收**　三项选项同时开启，源码与测试编译通过，请求序列化兼容，无大面积断言或忽略诊断。

### P2-10 SDK 缺少统一 Lint 和格式检查

**位置**　`.github/workflows/ci.yml:98-130`、`sdk/python/pyproject.toml:1-12`、`sdk/typescript/package.json:28-38`、`sdk/typescript/tsconfig.json:12-18`。

**风险**　Python 的 mypy 范围集中在 SDK 源码。SDK 测试和示例缺少统一格式、未使用导入、异常及 Promise 检查。

**最小修复**　建议固定版本引入 Ruff、ESLint 和 Prettier，复用 mypy 与 tsc。先上线低误报规则，本地和 CI 共用命令。

**验收**　三种语言有独立只检查命令，CI 不改文件。新增未使用导入和未处理 Promise 能阻断合并。

### P2-11 Gateway 测试只验证数量或响应码

**位置**　`platform/gateway/gateway_test.go:43-79`、`platform/gateway/gateway_test.go:538-550`、`platform/gateway/gateway_test.go:773-784`、`internal/transport/httpapi/sessions.go:27-44`。

**风险**　简化 worker 用 map 表示会话。数量仍为 1 无法区分保留原会话和误删原会话。重复 complete 只断言 200，未比较返回的资源。

**最小修复**　保留快速替身，在独立集成测试中使用真实 Handler、SQLite 和本地对象存储。断言身份、内容及副作用。

**验收**　原会话 ID、消息、所有者不变，拒绝的新会话不存在。重复完成的文件 ID、产物 ID、路径、摘要相同。测试可捕获 P0-01。

### P2-12 异步测试依赖固定等待与 JSON 子串

**位置**　`internal/transport/httpapi/queue_update_test.go:24-35`、`internal/transport/httpapi/queue_update_test.go:37-45`。

**风险**　休眠 30 ms 无法证明上一轮已释放会话。子串匹配可能误认其他字段和版本前缀。

**最小修复**　等待完成事件或带超时的状态谓词，解析 JSON 后精确比较字段。

**验收**　不靠固定休眠推断状态，目标测试重复 100 次并在 Race 下通过。失败显示期望值、实际值及轮次 ID。

### P2-13 CI 缺少统一快速入口与耗时基线

**位置**　`.github/workflows/ci.yml:48`、`.github/workflows/ci.yml:64-86`、`.github/workflows/ci.yml:107-119`、`.github/workflows/ci.yml:150`、`internal/store/search_perf_test.go:55-75`、`internal/store/search_perf_test.go:86-107`。

**风险**　多平台、Race、SDK 和交叉构建的耗时缺少持续比较。现有搜索测试有耗时记录，尚未测得实际瓶颈。

**最小修复**　从 go test -json 聚合包和测试耗时，分别记录冷缓存、热缓存及 Race。稳定采样后设置回归阈值。

**验收**　能定位最慢包及用例，有单命令快速反馈，基准单独统计，完整验证不减少关键覆盖。

## P3 · 代码洁净、文档与 Agent 判断

### P3-01 两个内部导出方法缺少显式引用

**位置**　`internal/core/engine/engine.go:133-138`、`internal/core/sessionbus/bus.go:217`、`internal/core/runtime/runtime.go:312`、[基线 runtime.go 第 1083 行](https://github.com/zhimoe/mote/blob/2b9ed3f81cf794561cd490a275f7904e0672ffb8/internal/core/runtime/runtime.go#L1083)（现见 `internal/core/runtime/runtime.go:392`）。

**风险**　标识符扫描仅在声明处发现 SetSystemPrompt 和 CancelFuncLocked。现有调用使用 SetSystemPromptParts，多余入口容易误用。

**最小修复**　先用语义分析复核接口、反射和方法集依赖，再删除确认无用的方法。

**验收**　无隐式依赖，公开 SDK 兼容，Go 编译、测试及 SDK 测试通过。

### P3-02 旧版 followup 缺少 SDK 迁移提示

**位置**　`docs/web-api.md:49`、`docs/web-api.md:76`、`sdk/python/mote_sdk/client.py:438-444`、`sdk/typescript/src/http.ts:553-555`。

**风险**　文档已标为旧接口，SDK 使用者仍可能误选与 enqueue 取消语义不同的方法。

**最小修复**　保留兼容实现，补充废弃标记、行为差异和推荐队列示例。明确版本计划后再移除。

**验收**　IDE 可发现迁移提示，新示例使用推荐接口，旧客户端契约测试继续通过。

### P3-03 注释重复实现或夸大保证

**位置**　`platform/gateway/store.go:17`、`platform/gateway/store.go:606`、`internal/core/engine/run.go:430-432`、`internal/transport/httpapi/queue_update_test.go:40-41`、`platform/gateway/gateway_test.go:781-783`。

**风险**　部分注释重复命名，部分声称保留取消消息、等待完成或验证同一记录，实际没有相应保证。

**最小修复**　先补行为和断言，再单独整理注释。保留 API 契约以及锁顺序、资源归属、安全、兼容和算法选择的原因。

**验收**　承诺有测试支撑，注释清理无行为变更，有效 GoDoc 和非直观约束得到保留。

### P3-04 文档引用检查无法验证业务契约

**位置**　`scripts/verify-refs.py:13-32`、`.github/workflows/ci.yml:26-31`、`docs/architecture.md:27`、`docs/gateway.md:48-51`、`docs/web-api.md:31-34`、`internal/config/config_test.go:93-99`。

**风险**　路径和行号存在仍可能伴随路由、配置默认值、SDK 或并发保证的漂移。

**最小修复**　保留现有检查，补充路由清单、关键默认值断言和真实 Handler 请求示例。

**验收**　删除文档化路由或修改关键默认值能触发契约失败。核心示例可执行，引用检查继续通过。

| 核对项 | 基线结论 |
|---|---|
| `README.md:9`、`go.mod:3` | Go 1.27 基线一致 |
| `README.md:45-48`、`internal/config/config.go:357-360` | 默认端口 4096 一致 |
| `config.example.json:2`、`internal/config/config.go:554`、`docs/gateway.md:51` | 样例与 worker 均为 8 MiB，网关为 50 MiB，见 P1-09 |
| `docs/architecture.md:27` | 新包登记缺少完整检查，见 P2-01 |
| `docs/web-api.md:32`、`docs/gateway.md:75` | 顺序操作有覆盖，并发版本冲突与完成幂等需补强，见 P1-03、P1-05 |

### P3-05 自动生成的指令重复机械规则

**位置**　`internal/core/runtime/init.go:54-75`、`internal/core/runtime/init.go:77-102`、`internal/transport/tui/review.go:65-77`、`internal/core/engine/gate.go:78`、`internal/instructions/instructions.go:127-131`。

**风险**　基线未发现仓库根级 AGENTS.md、Cursor Rules 或 Claude 项目规则。docs/agents.md 是产品说明。实际的 /init 模板复制目录和验证命令，/review 在两层提示里重复只读要求，容易与实现漂移。

**最小修复**　模板引用项目已有的统一检查入口，无入口时保留必要说明。提示聚焦影响、证据和风险，保留工具层硬只读限制。

**验收**　验证命令有单一来源，提示精简后即使模型尝试写入或执行，Review 仍拒绝操作。无统一检查入口的项目仍可获得可用指引。

### P3-06 Office Skill 混合业务判断与回归测试

**位置**　[基线 SKILL.md 第 6-13 行](https://github.com/zhimoe/mote/blob/2b9ed3f81cf794561cd490a275f7904e0672ffb8/examples/office/skills/file-analysis/SKILL.md#L6-L13)（现见 `examples/office/skills/file-analysis/SKILL.md:6-10`）。

**风险**　用户分析任务还要求模型处理分页、路径、大文件跨端验证和发布步骤，增加遗漏和无关操作。

**最小修复**　路径、参数和分页边界交给工具，跨端一致性交给集成测试。保留单位、汇总范围、重复计算、空值、来源证据和不可信内容判断。

**验收**　分页和截断统一处理，工具校验路径。大样本跨端用例比较总数、行数与空值。日常分析无需重复回归流程。

## 确定性约束与模型判断

| 责任归属 | 自动执行的规则 |
|---|---|
| 编译器、格式化与 Lint | 格式、类型、无用符号、未处理错误和 Promise |
| 架构与契约测试 | 包依赖方向、路由、配置、SDK、文档示例及跨端一致性 |
| 存储与生命周期服务 | 独占创建、归属、合法状态转换、原子版本检查、容量预留与补偿 |
| Runtime、Policy 与工具 | 只读、审批、权限恢复、路径、文件大小、分页和截断 |
| CI | 统一调用检查入口，保留验证结果、失败上下文和耗时趋势 |

Agent 指令保留需要上下文的判断。修改前理解调用方和用户意图，优先用最小改动恢复业务约束。评估兼容性、安全边界、并发、资源归属和恢复路径。检查断言能否捕获真实用户损失，解释非直观取舍，明确未验证的风险。

## 分批实施与验收

以下按主题映射实际提交。用 `git show <提交>` 可检查每批的代码、断言与文档。表中列出已验证的主要行为，剩余限制单独记录。

| 批次 | 主题 | 问题编号 | 提交 | 主要验证 |
|---|---|---| ---|--- |
| 1 | 会话创建、归属与 Fork | P0-01、P1-01、P1-07、P2-11 | `fdc149a` | 重名不删除原会话，竞争创建仅一方成功，登记失败补偿，子会话归属及配额，分支事务回滚 |
| 2 | 权限恢复与审计 | P1-02、P2-06 | `3fde177` | 重启后恢复会话权限，拒绝只读会话写入，审计失败可观测 |
| 3 | 队列原子性与状态类型 | P1-03、P2-03、P2-04、P2-12 | `bf0aa46` | 区分省略版本与显式 0，内存与 SQLite 并发编辑仅一方成功，终态回退被拒绝 |
| 4 | 文件配额、上传与删除补偿 | P1-04、P1-05、P1-06、P1-09 | `80b11f8` | 并发上传预留、重复完成、删除失败重试和 Docker 启动参数 |
| 5 | 幂等、消息持久化与指令读取 | P1-08、P2-05、P2-07 | `17d3f19`、`00f2c9e` | 保存失败不推进消息引用，重放不重复计费，指令有界读取 |
| 6 | 架构防线、类型收紧与 CI | P2-01、P2-08、P2-09、P2-10、P2-13 | `2496dee`、`9bb1971` | 35 个生产包显式登记，SDK 严格检查，新增代码错误检查，测试耗时聚合 |
| 7 | Runtime 拆分与代码洁净 | P2-02、P3-01、P3-02、P3-03 | `379f267` | 同包拆分工具、提示与模型管理，移除无调用方法，保留旧版 followup 并给出迁移示例 |
| 8 | 文档契约及 Agent 指令 | P3-04、P3-05、P3-06 | `4d98a4c` | 文档中的 API 方法、路由与认证，默认端口和文件限制，只读工具拦截，Office 分页、截断与双路径汇总 |

### 本地验证结果与限制

- 每批执行类型检查与测试。最终全量通过 Go 构建、Vet、Lint、普通及 Race 测试，TypeScript 类型、Lint、格式与 15 个测试，Python SDK 的 mypy、Ruff 与 14 个测试，另有 2 个脚本测试和 7 个 Office 测试。SDK 集成测试使用本地构建的 CLI。队列版本与并发编辑两个 HTTP 用例在 Race 下各重复 100 次通过。
- 在 darwin/arm64、Go 1.27.5 下使用独立空 GOCACHE，连续两次执行 `go test -count=1 -json ./...`。首次 20.58 秒，复用编译缓存后 3.50 秒。第二次最慢包为 internal/core/runtime（2.059 秒），最慢测试为 TestProviders（1.220 秒）。仅测一组，首次有其他验证并行，模块缓存保留，暂不设性能阈值。
- 文件操作的互斥范围是单网关进程。清理失败后需重试 DELETE。多实例协调、进程崩溃恢复、存量数据库增加 CHECK 约束和历史 errcheck 豁免清零仍需单独验证或实施。增量 errcheck 仅检查变更的生产代码。
- Fork 的 Gateway 与 worker 联测由 Go 覆盖。Python 和 TypeScript 的网关测试使用 HTTP 替身验证请求及响应，尚未串联两个 SDK 与真实网关做端到端测试。
- 本地未执行远端 Linux、Windows CI 和真实 Docker 部署的 8/50 MiB 上传边界。旧容器需同步更新启动参数。Office 的 20 MiB 测试通过 MCP 对比工作区和上传目录路径，未驱动实际 TUI 或浏览器。

### 每批验证

每批改动必须通过类型检查与测试。以下为建议的完整验证流程，依赖按 [CI 工作流](../../.github/workflows/ci.yml) 准备，从仓库根目录运行。使用临时构建的真实 CLI，避免 SDK 测试因缺少二进制被跳过。

```sh
set -eu
temp_dir=$(mktemp -d)
trap 'rm -rf "$temp_dir"' EXIT
./scripts/check-fast.sh 2b9ed3f
go build ./...
go vet ./...
go test ./...
golangci-lint run ./...
export MOTE_TEST_BIN="$temp_dir/mote"
go build -o "$MOTE_TEST_BIN" ./cmd/mote
(cd sdk/typescript && npm run typecheck && npm test)
python3 -m mypy --python-version 3.11 sdk/python/mote_sdk
PYTHONPATH=sdk/python python3 -B -m unittest discover -s sdk/python/tests -v
python3 -B -m unittest discover -s scripts
for doc in README.md docs/*.md docs/plans/*.md docs/research/*.md; do
  python3 -B scripts/verify-refs.py "$doc"
done
```

涉及并发、权限或资源生命周期时追加 `go test -race ./...` 和目标并发用例重复验证。涉及 Office 时追加 `python3 -B -m unittest discover -s examples/office -v`。记录变更文件、约束、修复前后证据、类型检查、测试、兼容性和剩余风险。失败或未执行的项目不得登记为通过。

### CI 接入顺序

1. 每次变更优先反馈格式、架构、类型、Lint 和文档契约结果。
2. 每个 PR 保留全量 Go、Vet、SDK 及平台验证，补真实 Gateway、worker、SQLite 的集成链路。
3. 并发、故障恢复和 Race 用例在 PR 与定时任务中运行。扩大事件重放、重启及慢订阅者覆盖。
4. 定时记录性能基准和冷、热缓存趋势，确认稳定后再设阈值。快速检查不替代每批完整验收。
