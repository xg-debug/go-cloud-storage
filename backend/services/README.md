# 微服务拆分进度与运行说明

基线：远程 `refactor/modular-monolith-phase1`，提交 `af65a1a`。基线已抽出上传/下载 application、Storage/Redis/GORM 端口与适配器，但仍是共享数据库和进程内事件的模块化单体。现有业务已拆成七个基础进程；AI MVP 另增 AI API 与 AI Worker 两个独立进程。

## 服务与数据归属

| 进程 | 职责 | 独占数据 / 依赖 |
| --- | --- | --- |
| gateway | Gin 路由、请求 ID、流式代理、清除伪造身份头 | 无业务数据库；仅代理公开路由 |
| auth-service | 登录、注册入口、刷新、退出、JWT 内省 | Redis DB 0；通过内部 RPC 访问用户服务 |
| user-service | 用户、密码、头像、密码重置 | `cloudbox_user`：user、password_reset_token；远程存储 |
| file-service | 文件元数据、目录、上传/分片、下载、收藏、配额、回收站 | `cloudbox_file`：file、favorite、storage_quota、recycle_bin、object_deletion、event_outbox；Redis DB 1；远程存储 |
| storage-service | 对象、分片、Range、复制删除、缩略图、预签名 URL | MinIO；不连接业务数据库或 Redis |
| share-service | 分享链接、提取码、有效期、统计 | `cloudbox_share`：share、event_outbox、event_inbox；文件 RPC、远程存储 |
| notification-service | 站内通知、SSE 推送 | `cloudbox_notification`：notification、event_inbox；Redis DB 2 |
| ai-service API / Worker | 索引状态、重建与语义搜索；消费文件事件、文本解析、Embedding、向量维护 | `cloudbox_ai`：ai_document、event_inbox；Qdrant |

四个 schema 使用不同数据库账号，禁止跨库读取。开发环境共用 MySQL 实例，可配置为独立实例。认证服务通过用户服务验证当前凭据版本，修改密码后旧 JWT 在各服务失效。终端用户权限由各服务验证；网关不接受客户端提供的用户身份头。用户根目录与配额由文件服务按用户服务返回的 root ID 幂等建立。

```mermaid
flowchart LR
    Client[Web / API 客户端] --> Gateway[Gin Gateway]
    Gateway --> Auth[Auth]
    Gateway --> User[User]
    Gateway --> File[File]
    Gateway --> Share[Share]
    Gateway --> Notification[Notification]
    Gateway --> AIAPI[AI API]
    Auth --> User
    File --> Storage[Storage]
    User --> Storage
    Share --> Storage
    Share --> File
    Storage --> MinIO[(MinIO)]
    File --> Outbox[事务 Outbox]
    Share --> Outbox
    Outbox --> MQ[RabbitMQ]
    MQ --> Share
    MQ --> Notification
    MQ --> AIWorker[AI Worker]
    AIWorker --> Storage
    AIWorker --> Qdrant[(Qdrant)]
    Notification --> Redis[Redis PubSub / SSE]
```

## 源码与依赖边界

七个逻辑服务分别位于 `backend/services/<name>-service/`，网关位于 `backend/gateway/`。AI 服务按负载拆成 `cmd/api` 和 `cmd/worker`，其他服务使用 `cmd/server`；每个服务拥有自己的 `internal` 实现：

- `bootstrap`：只装配本服务依赖，迁移本服务所属表，启动本服务后台任务。
- `application` / `domain`：所属业务与模型，不与其他服务共享 ORM 实体。
- `adapters`：所属数据库仓储、远程客户端及消息消费者；文件服务另有私有 `ports`。
- `transport`：所属公开与内部 HTTP 接口。认证服务没有业务库模型，存储服务没有用户/文件元数据模型。

`backend/pkg/contracts` 定义 HTTP 数据协议；`pkg/ports` 定义通用对象存储、事务和事件接口；`pkg/platform` 提供连接、事务上下文、Outbox/Inbox 与 RabbitMQ 基础设施。公共包不导入任何服务实现。`go test ./architecture` 检查跨服务导入和协议中的 ORM 标签，Go 的 `internal` 规则同时在编译期阻止越界访问。

仍共用 `backend/go.mod`，便于统一依赖版本；每个入口单独构建，镜像不链接其他服务的业务包。没有共享的业务 `internal/services`、模型、仓储或按角色切换的 `services/runtime`。

原单体入口、进程内事件实现、未启用的阿里云适配器与过渡 `compose.monolith.yaml` 已退役。旧版本代码和部署文件可从提交 `69527fe` 获取；真正的数据回退仍需执行[迁移与回退流程](../../deploy/MIGRATION.md)。本次整理不改变四个数据库的表结构与既有 API 路径，已有拆分库不需要重新搬迁数据。

## 事件与一致性

- 文件上传、分享创建、文件删除分别产生 `file.uploaded.v1`、`file.shared.v1`、`file.deleted.v1`。业务数据和 Outbox 在同一 MySQL 事务提交。
- Relay 使用 RabbitMQ 持久化消息和 publisher confirm，确认后标记已投递；故障恢复可能重复投递，Inbox 与消费业务写入同事务去重。
- 通知消费持久化后通过 Redis 发布到各实例 SSE；重试不会创建第二条通知。实时推送可能重复或因断线缺失，客户端应按通知 ID 去重并重新拉取列表。
- 文件软删除递增分享版本。分享访问实时检查文件版本，因此消息延迟也不会恢复旧链接；删除消费者只移除较旧版本的分享，避免误删恢复后新建的分享。
- AI 消费上传事件后建立版本化索引；任务使用租约令牌、有限重试和指数退避。删除事件把旧版本排入持久化向量清理，延迟事件不会删除恢复后产生的新版本。
- 临时消费失败重入队列；非法事件进入 `cloudbox.dead`。生产运行需监控积压、检查死信并人工修复后重放。
- 数据库与对象存储不构成分布式原子事务。响应丢失仍可能产生孤儿对象，回收站物理对象删除由 `object_deletion` 持久化队列重试（含缩略图），上传响应丢失等其他孤儿对象仍需对账；已投递 Outbox / Inbox 的归档与保留策略尚需生产运维配置。

## 本地启动

在仓库根目录执行：

```sh
cp deploy/.env.example deploy/.env
# 替换所有凭据；JWT、SERVICE_TOKEN、STORAGE_TOKEN 至少 32 字节且用途间不同。
# openssl rand -hex 32 可生成密钥；RabbitMQ 密码使用 URL-safe 字符。
docker compose --env-file deploy/.env -f deploy/compose.yaml config --quiet
COMPOSE_BAKE=false COMPOSE_PARALLEL_LIMIT=1 docker compose --env-file deploy/.env -f deploy/compose.yaml build
docker compose --env-file deploy/.env -f deploy/compose.yaml up --no-build -d
```

Dockerfile 内 Go 编译固定为 `GOMAXPROCS=1`、`-p=1`，Compose 构建关闭 Bake 并限制为一个任务，避免多个服务同时编译。

- 网关 `http://localhost:8081`；现有 Vue 开发代理兼容 `/api/*` 及去前缀路径。
- MinIO 由 `deploy/minio.Dockerfile` 从固定官方源码提交构建，校验源码 SHA256 并保留 AGPL 许可证，避免依赖已经无法拉取的旧镜像。源码依据：[官方构建说明](https://github.com/minio/minio#source-only-distribution)。首次构建需要下载 Go 依赖。MinIO S3 `http://localhost:9000`；控制台 `http://localhost:9001`。其他服务、数据库、Redis、RabbitMQ 不映射宿主机端口。
- MinIO 签名地址通过 `GCS_MINIO_PUBLIC_ENDPOINT` 设置为浏览器能访问的 `host:port`，跨机器部署必须修改。`GCS_MINIO_CORS_ORIGINS` 配置允许直传的前端 Origin。
- Compose 默认网段 `172.30.0.0/24`，固定网关 `172.30.0.2`，动态地址池 `172.30.0.128/25`，防止其他服务抢占网关地址。修改网段时同步修改 `services.example.yaml` 中 trustedProxies。
- `deploy/init-services.sh` 只在新 MySQL 数据卷执行，用于建立独立账号与空数据库。`GCS_AUTO_MIGRATE=true` 用于开发环境创建所属表；生产应使用审阅过的 DDL 与独立迁移账号。
- Compose 默认使用百炼 OpenAI-compatible Embedding，API Key 只能通过本地 `.env` 注入。确定性 Embedding 仅用于隔离单元测试，不代表生产检索质量。
- Compose 中 `ai-api` 是 AI schema 的唯一开发迁移所有者；`ai-worker` 等待 API 健康后启动且不执行 AutoMigrate，避免两个进程并发建表。生产环境仍应使用独立迁移任务，不依赖应用启动迁移。
- `/healthz` 表示进程存活，不是所有下游依赖就绪承诺。启动依赖短暂不可用时需重试业务请求。
- 密码重置邮件需要填写 SMTP。现有通知通道为站内通知 + SSE；未新增邮件通知模板或 WebSocket 通道。
- 停止并保留数据：`docker compose --env-file deploy/.env -f deploy/compose.yaml down`。

迁移已有数据前阅读 [迁移与回退说明](../../deploy/MIGRATION.md)。不要对已有数据库执行包含 DROP TABLE 的根目录 `db.sql`。

不使用 Docker 时，每个进程分别配置 `go-cloud-storage.dev.yaml`（参考 `deploy/services.example.yaml`），按 Compose 同名环境变量设置数据库、服务 URL 和令牌，在 `backend` 目录运行 `go run ./services/<name>-service/cmd/server`；网关运行 `go run ./gateway/cmd/server`。需事先启动 MySQL、Redis、RabbitMQ、MinIO。每个服务只启动自己的入口；切换数据后不能直接回退写入旧库。

## 内部接口

业务 RPC 位于 `/internal/v1/`，使用 `GCS_SERVICE_TOKEN`；对象 API 位于 `/internal/storage/v1/`，使用独立 `GCS_STORAGE_TOKEN`。令牌代表可信服务身份，不替代终端用户授权。内部接口不得公开暴露，生产应使用私网、TLS 与独立服务身份。

对象 API：`PUT/GET object`、`PUT part`、`POST multipart/init|complete|abort`、`POST stat|hash|copy|delete|delete-many|delete-with-thumbnail|delete-thumbnail|thumbnail|url`、`POST presign/preview|download|stored|upload-part`。新前端通过 `upload-part` 获取短期 URL 后直接 PUT MinIO，再由 file-service 确认 ETag；旧 `PUT part` 仅保留兼容。上传下载是流，控制操作是 JSON；单次对象请求默认上限 10 GiB，可用 `GCS_STORAGE_MAX_BODY_BYTES` 调整。

## 验证与边界

```sh
cd backend
go test ./...
go vet ./...
go test -race ./...
cd ..
python3 scripts/integration/microservices_smoke.py
# 同样业务检查，改为构建并启动七个应用容器
python3 scripts/integration/microservices_smoke.py --containers
# 校验原始部署定义中的健康检查、依赖顺序与固定网关地址
python3 scripts/integration/compose_deployment_smoke.py
```

集成脚本构建七个本机 Go 进程，使用独立临时 Docker 项目启动真实 MySQL/Redis/RabbitMQ/MinIO，并在结束后清理自己的容器和卷。覆盖注册登录、上传、Range、分享、通知、消费者重启补消费、删除恢复后的分享失效、数据库账号隔离、密码修改撤销会话；不修改现有业务数据。失败诊断保存在忽略目录 `backend/tmp/microservices-smoke/`。支持 `GCS_TEST_MYSQL_IMAGE`、`GCS_TEST_REDIS_IMAGE`、`GCS_TEST_RABBITMQ_IMAGE`、`GCS_TEST_MINIO_IMAGE` 覆盖镜像。

2026-10-08 已完成七个应用镜像构建与真实容器联调，使用默认 MySQL 8.0、Redis 7、RabbitMQ 3.13 以及固定官方源码构建的 MinIO。覆盖分片跨进程重启续传、完整下载哈希、消息队列停机补发、存储失败配额不变、认证/数据库故障恢复、会话撤销与跨时区时间格式。此前 Docker Hub EOF 和旧 MinIO 镜像不可拉取的阻塞已解决。CI 包含本机进程和应用容器两种模式；历史结果与本次代码边界改造的验证分开记录。

浏览器验证和已知上线缺口见 [验收记录](../../deploy/VERIFICATION.md)。这不是生产发布验收：已完成临时数据迁移演练，仍需真实历史数据验证、目标服务器配置、压力测试、备份监控、依赖安全更新以及生产存储版本维护方案。文件夹分享、完整文件版本历史等原项目未有功能未在本次额外实现。


本地离线镜像回退测试：当 Docker Hub 不可达，可以设置 `GCS_TEST_MYSQL_IMAGE`、`GCS_TEST_MINIO_IMAGE` 指向已有镜像，并使用 `--containers --local-runtime-image <已构建的CloudBox运行时镜像>`。脚本按镜像架构交叉编译当前代码，构建并运行七个应用容器；这覆盖容器运行行为，不代替默认 Dockerfile 从远端获取构建依赖的验证。追加 `--migration-rehearsal` 可执行临时数据迁移与反向复制演练。

## 2026-10-21 可靠性更新

- 注册邮箱查询指定用户表并保留数据库故障；唯一键冲突归类为账号冲突。资料更新的空手机号写入 NULL，避免唯一索引冲突。登录凭据错误与依赖故障分离，故障返回 HTTP 503。
- 头像使用唯一对象名，切换头像与 `avatar_deletion` 清理任务同事务提交；后台按退避策略重试旧头像删除。事务提交结果不确定时不删除新对象，交由对账发现无引用对象。已有部署先在用户库执行 [DDL](../../deploy/migrations/20261021_avatar_deletion.sql)，开发环境 AutoMigrate 自动建表。回退应用时保留清理表即可。
- 分享、通知消费失败最多额外重试五次，延迟分别为 1 秒、5 秒、30 秒、2 分钟、5 分钟。重试消息进入该消费者专属持久化 TTL 队列，发布确认成功后才 ACK 原消息；非法事件或重试耗尽进入 `cloudbox.dead`。失败重发或 ACK 响应丢失可能重复，由 Inbox 去重。新增队列在启动时自动声明，不修改已有主队列参数。
- 死信需运维检查并修复原因后重放到对应消费者队列，保留事件 ID、移除 `x-cloudbox-retry` 以重置预算；不要直接广播到全部订阅者。已有经典队列的死信转发不具备跨 broker 故障的绝对不丢保证；生产仍需监控死信/重试积压、保留 Outbox，并规划 RabbitMQ 高可用及 quorum 队列迁移。
- 新增[只读对象对账工具](../tools/object-reconcile/README.md)，保护回收站引用、头像和待删除任务，输出孤儿候选、重复候选与缺失对象。此阶段没有自动删除孤儿对象。

## 2026-12-02 账号与头像输入修复

- 头像请求在 multipart 解析前限制为 6 MiB，单个文件仍限制为 5 MiB；只接受一个 `avatar` 文件。后端解码 JPEG、PNG、WebP，检查扩展名与真实格式一致、文件完整，并限制为最多 400 万像素且单边不超过 4096。客户端声明的 Content-Type 不再作为存储类型依据。
- 用户名必须为 1 至 50 个有效字符且不能包含控制字符；手机号为空时保存 NULL，非空时只允许可选的开头 `+` 和数字。邮箱和 bcrypt 密码长度在写库前校验。参数错误、账号冲突、凭据错误和依赖故障在服务间分别使用 400、409、401、503。
- 密码重置请求将令牌和 `reset_email_job` 在一个用户库事务中保存。后台发送任务在 SMTP 临时失败或进程重启后继续，最多尝试 6 次；SMTP 连接设置连接及总期限，587 端口要求 STARTTLS，465 使用 TLS。任务是至少一次发送，SMTP 已接受邮件但删除任务失败时可能收到重复邮件，重置令牌本身仍只能使用一次。
- 关闭 AutoMigrate 的环境需先执行 [reset_email_job DDL](../../deploy/migrations/20261027_reset_email_job.sql)。失败任务保留 `failed=true` 供运维检查，禁止在日志中记录邮件正文、令牌或 SMTP 原始错误。
