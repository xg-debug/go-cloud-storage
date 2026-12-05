# 对象对账（只读运维工具）

从 MinIO 列举对象，再读取文件服务、用户服务各自的引用和清理任务，生成 JSON 报告。不修改数据库、不删除对象、不修复配额。服务本身不获得跨库权限。

先执行 `deploy/migrations/20261021_avatar_deletion.sql`，或在开发环境使用用户服务 AutoMigrate。为两个数据库分别提供只读账号（file、object_deletion；user、avatar_deletion），MinIO 账号只需桶对象列举权限。通过环境注入凭据，不放在命令行或报告中：

- `GCS_RECONCILE_FILE_DSN`、`GCS_RECONCILE_USER_DSN`：各自 MySQL DSN。
- `GCS_RECONCILE_MINIO_ENDPOINT`：`host:port`。
- `GCS_RECONCILE_MINIO_BUCKET`、`GCS_RECONCILE_MINIO_ACCESS_KEY`、`GCS_RECONCILE_MINIO_SECRET_KEY`。
- `GCS_RECONCILE_MINIO_TLS`：默认开启 TLS；本地 HTTP MinIO 设置为 `false`。

在 `backend` 目录运行：

```sh
go run ./tools/object-reconcile --output /tmp/reconcile-day1.json
# 至少间隔 24 小时再运行；可以由现有运维调度系统定期执行。
go run ./tools/object-reconcile --previous /tmp/reconcile-day1.json --output /tmp/reconcile-day2.json
```

默认对象年龄及两次扫描间隔为 24 小时，`--min-age` 可调整但不得小于 1 小时。`--timeout` 默认 30 分钟。

报告含义：

- `orphan_candidates`：files/、avatars/ 下超过保护期且没有引用/清理任务的对象。
- `repeated_candidates`：同一 endpoint/bucket 前次扫描也是候选，且 key、ETag、大小、修改时间均未变化。
- `missing_references`：数据库有实际引用而列举未发现的对象，包含已软删除仍需保留的文件。默认外部头像不列入检查。
- `pending_deletions`：已有持久化删除任务负责清理的对象，不重复当作孤儿。

任一数据源读取失败即报错，不写出部分报告。报告以 0600 权限临时文件原子替换，包含对象键但不含凭据或签名 URL。当前为全量库存，内存随对象数和引用数增长；超大桶需要后续外部排序/分页快照方案。

这不是跨 MySQL/MinIO 的一致性快照。在线扫描时并发上传/删除可能造成暂时的缺失或候选；重复候选也不构成自动删除授权。处理前应暂停写入、重新核对引用和上传会话，并保留备份。旧域名头像按桶路径解析，迁移后应保持 URL 中的桶名一致。工具检查当前对象版本，不涵盖桶版本历史、未完成分片或内容哈希；未完成分片由 MinIO 的生命周期规则回收。
