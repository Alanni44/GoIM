# Gin HTTP 迁移设计

## 目标

将所有入站 HTTP 服务从直接使用标准库路由迁移到 Gin，同时保持所有对外 HTTP
与 WebSocket 行为不变。本次范围包括 API、Gateway、Push、Message 和 Outbox。
gRPC、Kafka、持久化与 Worker 行为不在本次迁移范围内。

## 兼容性约定

迁移必须保持现有路径、方法、状态码、JSON 请求与响应体、鉴权规则以及
WebSocket 升级行为不变。

- REST 接口继续位于 `/v1` 下。
- 运维接口继续为 `/healthz` 和 `/metrics`。
- 未匹配路径继续返回 `404`。
- Bearer Token 校验失败继续返回 `401` 和现有错误结构。
- Gateway 继续使用 Gorilla WebSocket，并保留连接生命周期、限流、心跳、在线
  状态及消息投递行为。

## 架构

新增 Gin 作为 HTTP 路由与中间件框架。每个服务各自持有一个 `*gin.Engine`，
在其中注册公开路由和运维路由。

标准库 `http.Server` 保留为 Gin 的传输层宿主，继续使用原有监听地址、超时、
优雅停机和生命周期管理。这是 Gin 的常规集成方式，而不是额外保留一层路由。

## 组件设计

### API

`httpapi.NewRouter` 改为返回 `*gin.Engine`，负责 `/v1` 路由组，并注册认证、
会话、群组和可选受保护路由。处理器接收 `*gin.Context`，用 Gin 完成 JSON
响应和请求绑定。

认证中间件校验 `Authorization: Bearer <token>`。成功时，它会将用户 ID 同时
写入 Gin 上下文和 Go 请求上下文，保证现有应用服务仍能取得当前用户。失败时，
中间件写出原有的未认证错误响应并中止请求。

### 运维接口

可观测性模块通过 Gin 处理 `/healthz` 和 `/metrics`。依赖探针继续使用与请求
绑定的上下文和原有的超时限制。Push、Message 和 Outbox 使用只注册上述运维
路由的 Gin 引擎。

### Gateway

Gateway 通过 Gin 注册 WebSocket 路由。处理器将 Gin 暴露的底层请求和响应写入器
传递给 Gorilla WebSocket，从而保留现有升级、Token 校验、Socket 生命周期与消息
流转逻辑。

## 错误处理

Gin JSON 响应保持原有错误结构与 HTTP 状态码选择。非法 JSON、非法路径或查询
参数、鉴权失败和领域错误都保持现有对外行为；内部错误详情不得暴露给客户端。

## 测试策略

生产代码变更前先编写测试，并确认它们会在迁移前的实现上失败。测试覆盖：

- 路由器是 Gin 引擎，并保留每个 API 路由的行为；
- 认证中间件拒绝无效凭证，并传递已认证用户；
- 运维接口保留探针、指标和 `404` 行为；
- Gateway 仍支持经鉴权的 WebSocket 升级。

聚焦测试通过后，使用已配置的 D 盘工具链运行完整 Go 测试、竞态测试和 `go vet`。
Docker 仍不在本次范围内，除非后续明确提出。
