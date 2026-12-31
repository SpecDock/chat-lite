# Redis 会话上下文（Kafka 已移除）

进行中的模型上下文放在 Redis，PostgreSQL 保存事务化的上下文快照。Kafka 已整体移除：每一步稳定数据直接写入 PostgreSQL，不再有消费者、投递重试和清理循环。

## 运行行为

### 一步何时写入

一步指三种时刻：模型这一轮没有 `tool_calls`、正文已经收完；或者这一轮的工具参数已经拼齐，并且每个工具结果和 `view_image` 图片都放进 `messages`；或者步数用尽后的最终回答已经生成。`agent.go` 在这三个点调用 `Persist`。

Redis 开启（`REDIS_ADDR` 非空）时，`Persist` 先做 `SaveCAS`：版本匹配才把整份消息数组写进 `chatlite:ctx:{会话ID}`，版本不匹配返回冲突。成功后在同一个请求里同步调用 `chat.SaveSnapshotWithSourceVersion`，把同一份消息数组写进 PostgreSQL 事务：

- 锁住该会话 `status='current'` 的快照行（`SELECT ... FOR UPDATE`）；
- 若当前行的 `source_version` 大于等于本次版本，说明已有更新快照，直接放弃写入；
- 否则取 `MAX(version)+1`，插入新行（`status='pending'`），删除该会话其他快照行，把新行置为 `current`，提交事务。

### 展开一轮对话前读什么

`loadPrior` 先读 Redis 的会话上下文。Redis 没有上下文时，从 PostgreSQL 读取 `current` 快照，再以 `expected = max(source_version, chatlite:ctxdb:{会话ID})` 调用 `Warm` 写回 Redis。`chatlite:ctxdb:*` 高水位键原本只由已删除的 Kafka 消费者写入，现在通常不存在，`source_version` 由 PostgreSQL 当前行提供。

### 取消留下什么

取消发生在稳定点之前时，半截正文和半截工具参数不会写入 Redis，也不会成为下一轮前缀。Redis 里保留最后一个成功 `SaveCAS` 的完整消息数组，PostgreSQL 的 `current` 快照也停在同一个稳定步。助手消息在 PostgreSQL 里改成 `interrupted`，已有正文保留，空内容写成「已取消」。`saveCancelledContext` 在 Kafka 移除后仍会把 Redis 最后一个稳定步用 `SaveSnapshot` 再写一次 PostgreSQL。

### Redis 关闭时

`REDIS_ADDR` 为空时整条 Redis 路径关闭：不加 Redis 会话锁，不读 Redis 上下文。`loadPrior` 直接读 PostgreSQL `current` 快照，每个稳定步用 `SaveSnapshot` 事务覆盖写回。同一会话的串行仍由 PostgreSQL advisory lock（`AcquireConversationLease`，独立连接持有到生成结束）保证，不依赖 Redis。

### 空闲清理

Kafka 移除后不再有定时扫描循环。`chatlite:ctx:{会话ID}` 的过期时间直接写在 Lua 里：`SaveCAS` 的创建/更新分支和 `Warm` 都以 `PX` 设置 24 小时 TTL（`contextTTL`），每次稳定步写入自动续期。键过期后下一轮 `loadPrior` 会从 PostgreSQL 的 `current` 快照重新装载并再次设置 TTL。会话锁 `chatlite:lock:*` 有独立的 30 秒续租，不受此 TTL 影响。`chatlite:ctxdb:*` 高水位键随 Kafka 消费者移除后不再写入，旧键已清理。

## 相关文件

- `go/internal/interfaces/httpapi/chat.go`：`loadPrior`、`saveCancelledContext`、`liveContextMessages`、`installCompactedContext`、会话锁与取消逻辑。
- `go/internal/infrastructure/contextstore/store.go`：Redis 锁、`SaveCAS`、`Warm`、`DeleteContext`。
- `go/internal/application/chat/snapshot.go`：`SaveSnapshot`、`SaveSnapshotWithSourceVersion` 与快照读取。
- `go/internal/application/chat/agent.go`：`Persist` 的三个稳定点。
- `go/internal/interfaces/httpapi/conversations.go`：消息编辑/删除时删除受影响快照行并清理 Redis 上下文。
- `go/schema.sql`：`conversation_context_snapshots` 表与 `source_version` 列。
