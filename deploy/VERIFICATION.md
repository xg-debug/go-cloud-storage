# 微服务拆分验证记录

验证日期：2026-10-08。工作分支 `codex/microservices-phase2`，改动尚未提交或推送。本次不包含 AI 功能，也不等同于生产发布验收。

## 已通过

- 后端 `go test ./...`、`go vet ./...`；认证/事件边界 race 测试。原有存储/网关 race 测试在此前拆分阶段已通过。
- 前端 `npm test`（3 个上传任务回归）、`npm run build`，以及实际开发服务器启动。
- 仓库原始 `deploy/compose.yaml` 启动检查：七个应用和四个基础设施容器均 healthy，覆盖固定网关地址、动态 IP 地址池及依赖顺序。
- 七个应用镜像构建，使用真实 MySQL 8.0、Redis 7、RabbitMQ 3.13 和固定源码构建的 MinIO 运行独立容器。
- 注册、登录、文件上传、文件列表、Range、签名直链下载、分享与站内通知。
- 分片上传第一个分片后重启 file-service，继续上传、合并，再下载核对 SHA256。
- notification-service 停机期间的事件在恢复后生成通知。
- RabbitMQ 停机期间业务上传成功、Outbox 保留事件，恢复后完成投递。
- storage-service 不可用时上传失败，已用配额不增加。
- auth-service 与 MySQL 停机时受保护请求返回 503；恢复后原会话仍可使用。
- 修改密码后，旧 JWT 在用户、文件、分享、通知接口被拒绝。
- 文件删除/恢复期间 share-service 停机，旧分享不能复活，新分享不受延迟删除事件影响。
- file 数据库账号无法读取 user 数据库；文件列表时间包含时区且接近实际上传时间。

容器自动化入口：

```sh
python3 scripts/integration/microservices_smoke.py --containers
python3 scripts/integration/compose_deployment_smoke.py
```

脚本使用独立临时 Compose 项目、随机凭据和宿主机端口，只清理本次项目。`--hold-file /tmp/cloudbox-ready.json` 可在自动化通过后保留环境用于前端验证，删除该文件触发清理，最长保留 30 分钟。CI 已配置 host/containers 两种模式，但尚未推送，因此未宣称远端 CI 通过。

## 实际浏览器验证

使用 ego-browser 操作 Vue 前端，通过开发代理连接容器网关。已验证：注册/登录、上传队列、文件列表、正确配额、创建提取码分享、输入提取码、实际下载（下载文件与原文件字节一致）、删除进入回收站、还原后文件重新出现、旧分享访问被拒绝。上传时间显示“刚刚”，回收站日期显示浏览器本地时间。

本轮先后使用两次测试环境，中断后经用户确认重建浏览器测试空间。所有数据均为临时测试账号与测试文件。

## 验证中修复的问题

1. 原 MinIO 预构建镜像不能从官方仓库拉取。新增 `minio.Dockerfile`，从官方固定提交下载源码、验证 SHA256、构建镜像并保留 AGPL 许可证。来源与构建依据：[MinIO 官方说明](https://github.com/minio/minio#source-only-distribution)。
2. 用户数据库/认证服务暂时故障被当作会话过期，导致前端可能清除登录。保留内部 RPC 状态分类，依赖故障返回 503，凭据撤销仍返回 401，补充回归。
3. 接口把 UTC 时间格式化成无时区字符串，浏览器显示“8 小时前”。文件、收藏、回收站和用户完整时间字段改为 RFC3339，并适配回收站显示。
4. Vue 开发模式未注册 `extract-css` 插件，配置无条件调用导致启动失败。增加插件存在性检查。
5. 分享下载在异步请求完成后调用 `window.open`，容易被浏览器视为弹窗。改为直接访问签名附件 URL，实际下载已验证。
6. 原始 Compose 动态地址池包含网关固定 IP，Redis 先启动时占用该地址导致网关无法启动。将动态地址池限制为 `172.30.0.128/25`，保留网关 `172.30.0.2`。
7. 集成脚本失败时缺少 Compose 命令诊断。补充脱敏日志；支持完整容器模式、分片续传与基础设施故障场景。

## 上线前仍需完成

- 旧数据迁移和反向迁移演练，核对原库额外索引约束、配额、对象与分享；参见 `MIGRATION.md`。
- 目标服务器的域名/TLS、私网与独立服务凭据、监控告警、数据库与对象备份恢复。
- 按目标并发、文件规模进行压力测试；多实例、网络分区和节点丢失未在本轮覆盖。健康接口仍表示进程存活。
- 依赖安全更新：本机 `npm audit --omit=dev` 报告 12 项告警（1 critical、8 high、2 moderate、1 low），需要更新依赖并评估实际可达性；本次没有使用强制升级改变锁文件。MinIO 源码构建解决分发问题，不代表已有生产补丁维护方案。
- 事件归档、死信重放、上传等路径的孤儿对象对账仍需进一步生产化。回收站物理删除失败补偿已在 10 月 13 日补上，见下方记录。
- 代码审查、提交及远端 CI。服务仍共用 Go 模块与部分模型；本轮验证的是现有服务边界与运行行为，不宣称架构图所有非 AI 功能均已实现。

## 2026-12-03：AI MVP M1/M2 索引与语义搜索

- 新增独立 AI API/Worker、`cloudbox_ai`、Qdrant Adapter、TXT/Markdown 分块、开发用确定性 Embedding、OpenAI-compatible Embedding Adapter、索引状态/重建与语义搜索接口，以及上传和删除事件驱动的索引生命周期。
- Worker 使用数据库行锁、租约令牌、有限重试与退避；过期进程不能覆盖新租约。文件删除先持久化 `deleting` 任务，再幂等清理 Qdrant，避免消息确认后丢失清理动作。
- 已通过 `go test ./...`、`go vet ./...`、`docker compose ... config --quiet` 和 `git diff --check`。Qdrant Adapter 的写入、查询租户过滤、Collection 维度校验使用本地 HTTP fake 覆盖。
- 前端新增文件名/AI 内容搜索切换、语义命中片段、相关度、源文件预览和服务不可用的页内降级提示；加入索引状态回归后，`npm test` 共 10 个用例通过，`npm run build` 生产构建成功。
- 文件详情新增 TXT/Markdown 索引状态、处理中轮询及失败/就绪重建入口；文件恢复事务写入 `file.restored.v1` Outbox，AI Worker 复用上传校验链路建立新版本索引，文件夹恢复会为其中每个普通文件分别发事件。
- Compose 的 AI 默认配置已从 64 维确定性开发向量切换为百炼 `qwen3.7-text-embedding`、1024 维及每批 20 条；OpenAI-compatible Adapter 显式发送 `dimensions`、自动拆批并校验每批响应。隔离 CI 显式覆盖为 1024 维确定性向量，不接触真实第三方密钥。
- 本机 Docker daemon 未运行，因此本轮没有执行真实 MySQL/RabbitMQ/MinIO/Qdrant/Embedding 模型联调、镜像构建或浏览器验收。按确认后的精简范围，PDF/DOCX 与问答后置；后端语义搜索只通过 fake Provider/Qdrant 验证，不能把本节视为 AI 功能已上线。

## 2026-12-05：真实 Embedding 与检索质量验收

- 百炼 OpenAI-compatible 接口真实调用通过：批量输入顺序正确，每条返回 1024 维向量。
- 新增固定 `cloudbox-zh-v1` 评测集（30 个云盘领域文档、30 条中文查询）与独立评测命令；真实 `qwen3.7-text-embedding` 取得 Recall@5 1.000、MRR@5 0.9833，通过 0.90/0.75 准入门槛。
- 新增并通过可选真实 Qdrant 生命周期测试，覆盖 1024 维 Collection、Payload Index、写入、用户隔离检索、删除和测试集合清理；测试仅启动已有 Qdrant 镜像，没有构建应用镜像。
- Dockerfile 内 Go 编译固定为 `GOMAXPROCS=1`、`-p=1`。本地构建应关闭 Compose Bake 并串行构建，避免多个服务同时编译耗尽笔记本资源。

## 2026-12-05：浏览器预签名直传

- 上传数据面由“浏览器 → Gateway → File Service → Storage Service → MinIO”改为“浏览器 → 私有 MinIO”；业务服务仅处理上传会话、短期签名、ETag 确认、合并和最终元数据事务。
- 所有文件统一使用 multipart，小文件为单个最终分片；旧代理上传端点保留兼容但新前端不再调用。签名绑定当前用户会话、对象键、UploadID 和分片编号，15 分钟失效，应用 Cookie 与 CSRF Header 不发送到对象存储 Origin。
- 合并后仍从对象存储重新计算完整 SHA-256 并校验最终大小，避免客户端声明与真实内容不一致。MinIO CORS Origin 通过 `GCS_MINIO_CORS_ORIGINS` 显式配置。
- 真实 MinIO 测试已通过浏览器 CORS 预检、预签名 PUT、ETag 暴露、multipart 合并和对象大小校验；Go 相关目标包测试和前端 11 项回归均通过。测试仅启动已有 MinIO 容器，没有构建应用镜像，完成后容器已停止。

## 2026-12-05：AI 真实基础设施流水线

- 新增可选集成测试，以合成 `file.uploaded.v1` 事件启动事务 Outbox Relay 和 RabbitMQ Consumer，验证事件确认投递、AI Inbox 去重入口和 MySQL 文档状态进入 `pending`。
- Worker 随后读取测试文本，真实调用百炼 `qwen3.7-text-embedding`，写入临时 1024 维 Qdrant Collection，并通过带用户过滤的语义搜索取回对应文件；测试结束会删除临时数据库记录和 Collection。
- 测试使用已有 MySQL、RabbitMQ 和 Qdrant 镜像，仅启动基础设施，没有构建应用镜像；Go 测试以 `GOMAXPROCS=1`、`-p=1` 运行并通过。测试容器及数据卷已在完成后移除。
- 本项验证从 Outbox 事件开始，不包含浏览器上传、File Service 最终元数据事务和 UI 状态轮询；这些环节已由下节的完整浏览器验收补齐。

## 2026-12-05：直传到 AI 搜索的完整浏览器验收

- 使用隔离的临时账号上传 426 B TXT。浏览器网络记录显示控制请求依次访问 `/file/chunk/init`、`/sign`、`/confirm` 和 `/merge`，携带文件内容的唯一 `PUT` 直接访问 `http://localhost:9000`；MinIO CORS 预检返回 204，PUT、确认和合并均返回 200。
- 文件列表出现上传对象，详情面板显示“AI 索引已就绪”。以“银色云层之后会发生什么”切换到 AI 内容搜索后命中该文件，并返回包含测试语义的原文片段。
- 链路实际覆盖浏览器 → MinIO → File Service 元数据与 Outbox → RabbitMQ → AI Worker → 百炼 `qwen3.7-text-embedding` → 1024 维 Qdrant → AI API → 前端结果页。
- 当前源码所需的七个宿主机 Go 进程逐个以 `GOMAXPROCS=1`、`-p=1` 编译，未构建应用镜像；前端仅使用开发服务器。测试没有启动分享和通知服务，登录后的通知请求 502 属于该轻量环境的已知噪声，不影响本节验收范围。
- 浏览器空间、宿主机进程、隔离 Compose 容器、网络和测试数据卷均已在验收后清理。


## 2026-10-13：审查问题修复与本地验收

用户确认尚无线上环境，本轮只进行本地测试和隔离迁移演练，不涉及真实生产数据或上线。

### 修复

- 自动建表补齐活动文件名、收藏、分享、回收记录唯一约束；收藏重复提交幂等；并发分享创建复用获胜记录。已有库升级 SQL 见 `backend/migrations/service_constraints_2026.sql`，有重复数据时失败并要求人工处理，不自动删数据。
- 刷新令牌区分失效与依赖故障：用户服务/数据库/Redis 故障返回 503，保留 Cookie；前端刷新和路由检查同样保留会话，仅确定失效时跳登录。
- 收藏列表使用正确的 `favorite` 表。
- 元数据删除、配额释放和 `object_deletion` 任务在同一事务提交。清理工作进程支持多实例行锁、退避重试、重启恢复和缩略图删除失败重试；删除前复查对象引用。秒传提交时锁定并复查源记录，防止使用永久删除前的陈旧对象引用。
- 分享列表过滤已被文件版本撤销的旧分享，不再显示有效；空列表返回数组。

### 实际通过

- `go test ./...`、`go vet ./...`。
- 认证、服务逻辑、内部 HTTP、Outbox/Inbox 的 race 测试。
- 前端 `npm test` 共 6 个用例及 `npm run build`。新增会话故障重试、刷新合并、拦截器保留登录状态测试；本轮没有重新跑浏览器 UI 验证。
- 当前源码构建并运行七个 Linux 应用容器。验证注册/登录、上传、收藏重复提交/列表、命名与分享唯一约束、Range、分享、通知、分片重启续传、签名下载哈希，以及 RabbitMQ/存储/认证/用户服务/MySQL 故障恢复。
- 存储停机后永久删除：任务留库并记录失败；file-service 重启后恢复存储，任务清空，原签名 URL 返回对象不存在。单元测试同时验证任务落库失败会回滚元数据删除。
- 使用真实 `db.sql` 旧表结构和临时 API 数据，停止写入后导入四个 schema，逐行核对字段、父目录和配额；重启后验证登录、下载、分享、收藏、回收恢复、新上传。将包含新写入的数据反向复制到旧结构副本，逐行比较并验证源副本未改变。
- 迁移脚本修复了默认时间列被误排除、跨排序规则比较失败、旧时间精度被 MySQL 隐式四舍五入的问题。反向副本显式截取至旧字段精度，不宣称毫秒无损或旧版本应用回退运行已验证。
- 临时容器和卷已由脚本清理；CI 增加迁移演练和相关 race 测试。尚未提交或推送，因此没有远端 CI 结果。

### 本轮构建环境限制与复现

默认 `--containers` 构建因 Docker Hub 的 `auth.docker.io` DNS 超时而失败。本轮使用上次已验证的本地 MySQL/MinIO 镜像，以及已有 CloudBox 运行时，按镜像架构交叉编译**本次源码**并构建七个应用镜像完成测试。没有把旧应用二进制当作本次测试，也没有宣称默认 Dockerfile 远端依赖获取已恢复。

本机通过的命令（镜像名依赖本机缓存）：

```sh
GCS_TEST_MYSQL_IMAGE=cloudbox-smoke-9944-mysql:latest \
GCS_TEST_MINIO_IMAGE=cloudbox-minio-verified:7aac2a2 \
python3 scripts/integration/microservices_smoke.py \
  --containers \
  --local-runtime-image cloudbox-compose-verify-storage-service:latest \
  --migration-rehearsal
```

有正常镜像网络时使用 `python3 scripts/integration/microservices_smoke.py --containers --migration-rehearsal`。本地验收通过不代替目标服务器的 TLS、域名、容量、备份恢复、监控与真实数据验收；这些待环境具备后执行。


## 2026-10-14：服务源码边界改造

- 网关迁至 `backend/gateway`；六个业务服务独占各自的 `internal` 目录，包含所需业务、模型、仓储、适配器、传输及启动装配。删除中央业务目录与按角色切换的启动器，退役旧单体入口和过渡 Compose。
- 用户与文件 RPC 改为显式协议 DTO；共享协议不包含 ORM 标签，用户响应类型不能携带密码哈希。用户注册只写用户库，文件根目录与配额由文件服务幂等创建。
- `go test ./...`、全量 `go test -race ./...`、`go vet ./...` 通过。新增依赖边界、真实用户 RPC 密码过滤与故障分类、文件 RPC 版本/对象键转换检查；原测试按服务归属迁移。
- 当前代码交叉编译后构建为七个 Linux 应用容器，使用本机缓存基础镜像，通过注册登录、上传/Range/直链、收藏约束、分享失效/恢复、通知补消费、分片重启续传、RabbitMQ/存储/认证/数据库故障恢复、持久化对象清理、密码变更撤销会话及账号隔离检查。
- 同次执行 `--migration-rehearsal`，通过旧 DDL 导入、逐行字段比较、迁移后业务检查及反向复制演练；仅使用临时数据库与测试对象，结束后清理。
- 本机默认基础镜像构建因 `auth.docker.io` DNS 超时失败。上述容器结果使用 `--local-runtime-image cloudbox-compose-verify-storage-service:latest` 和已有 MySQL/MinIO 镜像，不冒充默认 Dockerfile 构建通过。默认镜像及原始 Compose 的验证由更新后的远程 CI 执行，结果另行记录。
- 前端源码未改变；本次未重新执行浏览器验收。没有线上环境，未进行生产发布或真实数据迁移。


## 2026-10-15：六项服务审计问题修复

- 文件提交事务先锁用户配额，再重新锁定校验目标目录，与删除/恢复/清理保持锁顺序；目录消失时回滚元数据并补偿清理对象。普通上传读取至多 10 MiB + 1 字节，校验实际大小及 SHA256 后才允许持久化或秒传复用。
- 认证令牌绑定 Redis 会话 ID，退出同时撤销访问和刷新权限；旧退出请求不会删除新登录会话。Redis 故障返回 503 并保留 Cookie。每账号只保留当前登录会话，升级前的无会话 ID 令牌需要重新登录。
- 初始化、合并、取消和过期清理共享带归属令牌的锁，请求执行期限短于锁期限；分片写入及删除通过 Lua 比较 UploadID，过期清理加锁后重新检查期限。并行上传分片仍受支持。
- 分享下载、预览、缩略图签名时长按剩余期限截断，不签发不足一秒的链接；取消分享不承诺立即撤销已经签发的 MinIO 直链。
- SSE 计数改为实际连接数；重复注册拒绝、重复取消不重复释放额度。
- 本地验证：全量 `go test -race ./...`、`go vet ./...`；额外设置 `GCS_TEST_REDIS_ADDR` 验证真实 Redis 的会话撤销、迟到退出、旧分片写入、条件删除和锁归属。CI 的 test 作业提供独立 Redis，避免这些测试仅在本机运行。
- 本次源码使用缓存运行时重新编译并构建七个应用容器，`microservices_smoke.py --containers --local-runtime-image cloudbox-compose-verify-storage-service:latest --migration-rehearsal` 通过。包含错误哈希不入库/不扣配额、退出后的旧令牌在各服务被拒绝、Redis 中断时退出不谎报成功，以及原有业务、依赖恢复与迁移往返检查。
- 新增目录删除竞态、旧合并不删新任务、初始化/取消遵守锁、清理重新检查过期时间、签名期限和 SSE 容量回归。未修改前端、未重跑浏览器验收；没有线上环境，无生产发布或真实数据迁移。
- 本轮本地容器使用缓存基础镜像，不等同于默认 Dockerfile 的远程依赖下载与完整构建验证；远程 CI 结果另行记录。

- 远程结果：修复提交 `9af608a` 的 [Backend CI #49](https://github.com/xg-debug/go-cloud-storage/actions/runs/38686958428) 全部通过，包含真实 Redis 单元/竞态检查、vet、宿主机联调、默认 Dockerfile 构建、容器迁移演练和原始 Compose 业务验证；[PR #6](https://github.com/xg-debug/go-cloud-storage/pull/6) 已合并为 `49c98cc`。

## 2026-10-21：账号修复、消息重试与对象对账

本次工作区验证（不包含压测，不作为容量或线上验收结论）：

- `go test ./...`、`go vet ./...` 通过；用户/认证服务、eventing、object-reconcile 的 `go test -race` 通过。
- 补充回归覆盖：邮箱查询表与查询失败、重复键归类、两个账号清空手机号、登录依赖故障、头像写入失败不覆盖旧对象、清理任务与头像切换原子提交、仍被引用对象保护、存储失败退避；消息重试耗尽、发布失败不 ACK、重试计数；对账读取失败中止、回收站/头像引用保护、对象年龄和重复候选稳定性。
- 本机七进程联调通过；七个应用容器本地构建及联调通过。使用已有 `mysql:8.4`、`redis:7-alpine`、`rabbitmq:3.13-management-alpine`、`cloudbox-minio-verified:7aac2a2`；应用容器使用已有 CloudBox 运行时镜像构建当前源码。这不替代默认 Dockerfile 从远端拉取依赖的构建验证。
- 新增真实环境检查：重复注册被拒绝、两账号手机号为 NULL、连续上传头像只保留当前对象、RabbitMQ 1 秒延迟队列重新投递及耗尽进入死信、对账命令成功读取真实 MySQL/MinIO（仅一个当前头像，候选/缺失/待删除均为 0）、MySQL 停机时登录返回 HTTP 503。
- 既有上传、Range、分片续传、分享撤销、消费者重启、RabbitMQ 故障补发、持久化对象删除、认证/数据库恢复和密码会话撤销仍通过。临时环境在测试结束后清理。

部署先应用 `deploy/migrations/20261021_avatar_deletion.sql`。对账工具见 `backend/tools/object-reconcile/README.md`，在线扫描没有跨系统一致性快照，报告不直接用于自动删除。消息重试采用现有经典队列加 TTL，尚不包含生产 quorum 队列迁移和 broker 集群故障验收。压测保持暂停。

## 2026-12-02：输入校验与密码重置邮件

- 后端全量 `go test ./...` 通过。新增回归覆盖：头像请求在读取前拒绝已知超限长度、分块请求最多读取配置上限、伪造/损坏/扩展名不匹配图片拒绝、图片像素边界、空用户名及非法手机号拒绝、重复账号与依赖故障状态分类。
- 密码重置任务覆盖事务内创建、创建任务失败回滚、账号不存在不泄露、数据库故障保留、SMTP 临时失败、重试预算耗尽、已使用或过期令牌不发送，以及邮件头注入拒绝。
- `go vet ./...` 和用户/认证服务 `go test -race ./...` 通过。七服务本机进程联调通过：本机模拟 SMTP 首次返回临时错误，确认任务落库；停止并重启用户服务后自动续发，随后使用邮件中的令牌完成密码重置和新密码登录。不存在的邮箱不创建任务，数据库停机时注册和重置均返回真实 HTTP 503。
- 七个应用容器使用当前源码和已有 CloudBox 运行时镜像重新构建，完整隔离联调通过；容器模式未连接宿主机模拟 SMTP，因此邮件失败/续发行为由本机进程联调和单元/竞争测试覆盖。两种模式均使用临时 MySQL、Redis、RabbitMQ、MinIO，结束后清理自己的容器和卷。
- 压测继续暂停。本轮不包含生产 SMTP、真实邮件投递、默认 Dockerfile 远程依赖下载、线上迁移或容量验收。
