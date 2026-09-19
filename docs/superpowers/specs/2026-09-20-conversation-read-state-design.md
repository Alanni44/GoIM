# 会话已读状态设计

**日期：** 2026-09-20

## 目标

增加会话级已读状态，使通过身份验证的会话成员可以上报自己实际看到的最后一条消息，消息发送者也可以判断其他会话成员是否已读某条消息。

系统使用每位成员单调递增的 `last_read_sequence` 表示已读状态。当某位成员的 `last_read_sequence >= N` 时，表示该成员已读 Sequence 为 `N` 的消息。

## 范围

本次变更包含：

- 提供需要身份验证的 HTTP 接口，用于推进当前用户的已读 Sequence。
- 提供需要身份验证的 HTTP 接口，用于查询所有成员的已读 Sequence 和会话当前最大 Sequence。
- 客户端可根据返回的游标判断单聊消息是否已读，或计算群聊消息的已读人数和成员列表。
- 增加领域服务、HTTP 和 MySQL 集成测试。
- 更新公开协议文档。

本次变更不增加 WebSocket `READ` 帧，不向 `message_receipts` 写入逐消息回执，也不提供每条消息的精确已读时间。

## API

### 推进已读状态

```text
PUT /v1/conversations/{id}/read
Authorization: Bearer <token>
Content-Type: application/json

{"sequence":12}
```

成功响应：

```json
{
  "conversation_id": 7,
  "last_read_sequence": 12
}
```

客户端传入的 Sequence 必须是用户实际看到的最后一条消息。服务端不能直接使用会话最新 Sequence，因为请求传输期间可能有新消息到达，直接标记最新位置会把用户尚未看到的消息误判为已读。

该接口具有幂等性。重复上报当前 Sequence 或上报较小的合法 Sequence 时，接口返回数据库中已有的 `last_read_sequence`，不会使游标回退。

### 查询已读状态

```text
GET /v1/conversations/{id}/read-state
Authorization: Bearer <token>
```

成功响应：

```json
{
  "conversation_id": 7,
  "max_sequence": 12,
  "members": [
    {"user_id": 1, "last_read_sequence": 12},
    {"user_id": 2, "last_read_sequence": 10}
  ]
}
```

成员列表包含当前调用者。客户端通过比较消息 Sequence 与各成员的已读游标来计算消息已读状态。单聊中，发送者只需比较对方的游标；群聊中，发送者可以统计或列出游标已经到达该消息 Sequence 的成员。

## 参数校验与错误处理

- 会话 ID 必须是非零无符号整数。
- 上报的 Sequence 必须大于零。
- 当前用户必须是该会话的成员。
- 上报的 Sequence 不能超过会话当前的 `max_sequence`。
- 路径或请求体格式错误、Sequence 为零或 Sequence 超出当前最大值时，返回 `400 invalid_request`。
- 非会话成员调用任一接口时返回 `403 forbidden`。
- 仓储层异常返回 `500 internal_error`，不向客户端暴露内部错误详情。

## 领域模型与仓储层

`conversation` 包增加表示会话已读快照和成员游标的值类型。仓储接口增加两个操作：推进成员已读游标，以及读取会话已读状态快照。

服务层负责权限与参数校验。推进游标前先验证当前用户的成员身份，再验证目标 Sequence 未超过会话当前最大值，最后持久化单调更新。查询已读状态时返回会话最大 Sequence 和所有成员的已读游标，成员结果按用户 ID 稳定排序。

MySQL 实现以 `conversation_members.last_read_sequence` 为唯一事实来源。更新语句使用 `GREATEST(last_read_sequence, ?)`，保证重试和过期上报不能使游标回退。目标 Sequence 需要与 `conversations.max_sequence` 比较；消息写入只能增加最大 Sequence，因此校验时合法的 Sequence 不会在之后变得非法。

已读状态查询连接 `conversations` 与 `conversation_members`，在同一结果集中返回会话最大 Sequence 和成员游标，并按 `user_id` 排序。现有数据库结构已经包含默认值为零的 `last_read_sequence`，因此不需要新增数据库迁移。

## 并发语义

- 每个 `(conversation_id, user_id)` 对应的已读游标只能单调递增。
- 多个并发上报最终收敛到其中最高的合法 Sequence。
- 并发到达的新消息不会自动变成已读；客户端之后必须明确上报该消息的 Sequence。
- 新加入的群成员沿用现有数据库默认值，从 Sequence 零开始。
- 已读状态查询用于界面展示，不作为消息投递流程的同步屏障。

## 测试

领域服务测试覆盖：

- 非成员调用时，在写入或查询已读状态前拒绝请求。
- 合法 Sequence 可以推进已读游标。
- 上报较小 Sequence 时，已保存的游标不回退。
- 拒绝超过会话最大值的 Sequence。
- 返回顺序稳定的成员已读状态。

HTTP 测试覆盖：

- 身份验证和路径参数校验。
- JSON 请求体校验。
- `PUT /read` 和 `GET /read-state` 的成功响应结构。
- 将非法输入、非成员访问和仓储层异常映射为稳定的 HTTP 状态码。

MySQL 集成测试覆盖：

- 基于真实数据库结构验证游标单调更新。
- 拒绝超过当前最大值的 Sequence。
- 正确返回按成员排序的游标和会话最大 Sequence。

沿用项目现有约定：未配置 `GOIM_TEST_MYSQL_DSN` 时跳过 MySQL 集成测试。

## 文档

`docs/protocol.md` 将记录两个新接口、请求和响应字段、校验规则，并明确要求客户端上报最后一条实际展示给用户的消息 Sequence，不能直接把服务端最新 Sequence 当作已读位置。
