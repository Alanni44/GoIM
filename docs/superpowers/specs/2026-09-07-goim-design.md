# GoIM 项目设计书

**日期：** 2026-09-07

## 1. 项目定位

GoIM 是一个面向学习和作品展示的分布式即时通信后端。首版交付能够通过 Docker Compose 本地运行的完整闭环：用户经 HTTP 注册和登录，通过多个 WebSocket Gateway 实时收发单聊与小群消息；消息可靠持久化，在线用户即时推送，离线用户按会话序列补拉。

项目不将“十万或百万连接”作为首版承诺。性能目标以可重复的 benchmark、pprof 数据和明确的资源限制为准。

## 2. 版本范围

### 首版必须实现

- 用户注册、登录和 JWT 鉴权。
- 单聊、小群的创建、成员管理和成员权限校验。
- WebSocket 长连接、心跳、超时清理、优雅停机。
- 文本消息发送、服务端 ACK、客户端幂等重试。
- 会话内严格递增的 Sequence，以及按 Sequence 的离线同步。
- MySQL 事务持久化，Redis 在线路由，Kafka 异步投递。
- 多 Gateway 场景下的在线用户跨节点推送。
- Prometheus 指标、slog 结构化日志、压测和故障演示。

### 首版明确不做

- 音视频、文件传输、端到端加密、完整 Web 或移动端。
- 面向第三方客户端的 TCP 自定义二进制协议。
- Kubernetes、服务注册中心、多机房容灾与百万连接 SLA。
- 超大群完整读扩散/写扩散实现；首版仅为其保留策略扩展点。

## 3. 架构

项目采用“模块化单体到服务化”的演进方式：所有模块在同一 Go module 中开发，但 `api`、`gateway`、`message` 和 `push` 均有独立入口，可在 Docker Compose 中按独立进程启动。

```text
HTTP Client ─────────────► API Server ─────► MySQL
                                 │             Redis
WebSocket Client ───────► Gateway
                                 │
                                 ▼
                              Kafka
                    ┌────────────┴────────────┐
                    ▼                         ▼
             Message Service             Push Service
                    │                         │
                    ├── MySQL                 ├── Redis 在线路由
                    └── 会话 Sequence          └── Gateway 推送
```

### 模块职责

- **API Server：** HTTP API，处理认证、会话、群组、成员和历史消息查询。
- **Gateway：** WebSocket 升级和鉴权；维护连接；按连接启动一个读循环和一个写循环；执行心跳、协议校验和背压保护；通过同步 gRPC 调用 Message Service。
- **Message Service：** 校验发送权限；在 MySQL 事务中完成幂等检查、Sequence 分配和消息持久化；同步返回 ACK 所需结果；将已提交消息发布到 Kafka。
- **Push Service：** 消费 Kafka 事件；用 Redis 查询用户所在 Gateway；通过同步 gRPC 向目标 Gateway 定向投递在线消息。
- **Presence：** 首版作为 Gateway 的内部模块，维护 Redis TTL 路由；后续可独立。

## 4. 数据模型

### MySQL 实体

- `users`：用户账号、密码哈希、昵称、创建时间。
- `conversations`：会话类型（DIRECT/GROUP）、当前最大 Sequence、创建时间。
- `conversation_members`：会话成员、角色、加入时间、最后已读 Sequence。
- `messages`：全局消息 ID、会话 ID、Sequence、发送者、内容、创建时间。
- `message_deduplications`：`sender_id` 与 `client_message_id` 的唯一映射，保存对应 `message_id`。
- `message_receipts`：送达和已读信息；首版可以只创建表和领域接口，不要求客户端 UI。

关键数据库约束：

- `UNIQUE (conversation_id, sequence)`，保证会话消息位置唯一。
- `UNIQUE (sender_id, client_message_id)`，保证同一客户端消息重试幂等。
- 在创建消息的事务中锁定会话记录，递增 `max_sequence` 后插入消息与幂等记录。

### Redis 数据

- `goim:presence:user:{user_id}`：Gateway ID，带 TTL；Gateway 通过心跳续期。
- `goim:gateway:{gateway_id}`：Gateway 内部推送地址与健康状态，带 TTL。
- 可选的短时 JWT 撤销、限流和热点成员缓存。

Redis 不保存消息事实数据，不作为离线消息来源。

### Kafka 事件

主题 `im.message.created` 的 key 固定为 `conversation_id`。同一会话进入同一 partition，以保留该会话的生产顺序。事件至少包含 `message_id`、`conversation_id`、`sequence`、`sender_id`、接收者信息和创建时间。Kafka 仅承载已持久化后的异步事件，不用于同步请求/响应或在线节点寻址。

### 进程间通信

```text
Gateway ── gRPC Unary ──► Message Service
Message Service ── Kafka event ──► Push Service
Push Service ── gRPC Unary ──► target Gateway
Push Service ── Redis lookup ──► user_id → gateway_id
```

- Gateway 调用 Message Service 后，只有收到“事务已持久化”的 gRPC 响应才向发送客户端返回 ACK。
- Message Service 以 `conversation_id` 为 Kafka key 发布 `im.message.created` 事件。
- Push Service 根据 Presence 路由选择唯一目标 Gateway，并调用其 `DeliverMessage` gRPC 接口；投递失败不会删除 MySQL 消息，接收端可通过同步接口补偿。
- 首个可运行切片可以用内部 HTTP 实现这两个同步调用；完整闭环验收前必须替换为 Protobuf 定义的 gRPC 接口。

## 5. API 与协议

### HTTP API

```text
POST /v1/auth/register
POST /v1/auth/login
POST /v1/conversations/direct
POST /v1/groups
POST /v1/groups/{id}/members
GET  /v1/conversations/{id}/messages?after_sequence=&limit=
GET  /v1/healthz
GET  /metrics
GET  /v1/ws
```

`/v1/ws` 在 JWT 验证后升级为 WebSocket。

### WebSocket 首版消息

客户端 WebSocket 首版采用 JSON，方便调试。服务间调用从完整闭环版本开始使用 Protobuf 定义的 gRPC；未来客户端传输层也可替换为 Protobuf payload 和自定义 frame，领域对象不改变。

```text
SEND:    {type, client_message_id, conversation_id, content}
ACK:     {client_message_id, message_id, sequence, accepted_at}
MESSAGE: {message_id, conversation_id, sequence, sender_id, content}
SYNC:    {conversation_id, after_sequence, limit}
PING/PONG
```

消息内容大小必须设置上限；未知消息类型、畸形字段与未授权会话一律拒绝。

## 6. 消息与可靠性语义

### 发送链路

1. Gateway 校验连接身份、帧类型和内容大小。
2. Message Service 校验发送者是会话成员。
3. Message Service 在一笔 MySQL 事务内查询幂等记录；若不存在，则锁定会话、分配 Sequence、写入 `messages` 和 `message_deduplications`。
4. 事务成功后返回 gRPC 响应给 Gateway，使 Gateway 可向发送者返回 ACK；同时发布 Kafka 消息创建事件。
5. Push Service 消费事件，根据 Redis 路由进行在线推送。
6. Gateway 向发送者返回 ACK；接收者收到 MESSAGE。

### 系统保证

- 不承诺全局消息顺序，只保证每个会话按 Sequence 有序。
- 客户端未收到 ACK 时，使用原 `client_message_id` 重试；服务端返回既有消息的 ACK，不生成重复记录。
- 系统提供 **at-least-once** 在线投递；客户端以 `message_id` 去重。
- Kafka 或 Push 暂时不可用时，MySQL 中的消息仍可由同步接口获取。Kafka 生产端失败恢复与可靠 outbox 是实施计划中的专门演进任务。
- Gateway 崩溃后 Presence TTL 自然过期；重连将覆盖旧路由。

### 背压与资源保护

每个连接仅有一个写协程，写队列必须有界。队列满时增加指标、记录包含用户和 Gateway 的结构化日志并关闭该慢连接。禁止为每条连接创建独立 `time.Ticker`；首版使用统一的定期扫描，后续可替换为时间轮。

## 7. 错误、安全与运行要求

- 密码使用成熟的不可逆密码哈希算法，绝不记录明文。
- 日志不得输出 JWT、密码或完整敏感消息体。
- 所有 MySQL 与 Redis 操作均接收请求或服务生命周期 Context。
- HTTP 和 WebSocket 写入设置大小、超时与速率边界。
- 所有后台 goroutine 都有创建者、退出条件和等待方；服务停机先停止接收新请求，再取消工作并等待退出。
- 错误响应使用稳定错误码和安全的用户可见消息；内部原因写入日志并保留错误链。

## 8. 测试与验收

### 测试层级

- **单元测试：** Sequence 分配、幂等、权限、协议编解码、连接分片、Presence 路由。
- **集成测试：** MySQL/Redis/Kafka 链路，单聊/群聊和离线同步。
- **并发测试：** 并发向同一会话发送、并发使用同一幂等键；全套执行 `go test -race ./...`。
- **性能测试：** 分片连接管理与消息路径 benchmark；使用 pprof 检查 CPU、堆、goroutine 和 mutex 竞争。
- **故障测试：** Gateway 退出、Kafka 暂停和恢复、ACK 丢失重发、客户端断线和 Sequence 补拉。

### 首版验收场景

1. 用户 A、B 分别连接不同 Gateway，A 发送消息后 B 实时收到，A 收到 ACK。
2. A 重发相同 `client_message_id`，数据库只存在一条消息，返回相同 ACK。
3. B 离线期间 A 连续发送消息；B 重连后从最后 Sequence 取得全部缺失消息。
4. Gateway 崩溃并重启后，用户重连可恢复通信，旧 Presence 自动失效。
5. Kafka 恢复后，积压事件继续消费；客户端同步链路始终可补齐消息。

## 9. 技术栈

- Go、标准库并发原语、`context`、`slog`。
- HTTP：首版可选 Gin；WebSocket 使用成熟 Go 库。
- MySQL：`database/sql` 与 MySQL 驱动，不使用 ORM。
- Redis：Go Redis 客户端。
- Kafka：`kafka-go`。
- Prometheus、Docker、Docker Compose、pprof、Go race detector。

具体依赖版本在项目初始化时锁定，并以 `go.mod` 为唯一来源。

## 10. 迭代顺序

1. 工程基线和本地依赖。
2. 单机 Gateway、连接管理和并发测试。
3. 身份、会话和 MySQL 数据模型。
4. 可靠消息、ACK、幂等和离线同步。
5. Presence 与多 Gateway 路由。
6. Kafka、Message/Push 独立进程与可靠发布演进。
7. 小群、可观测性、压力和故障测试。

每一阶段必须产生可运行、可测试的交付物，不以“先搭所有框架”为完成标准。
