# Gin HTTP 迁移实施计划

> **供智能执行代理使用：** 必须使用 `superpowers:subagent-driven-development`（推荐）或 `superpowers:executing-plans` 逐任务执行；步骤以复选框跟踪。

**目标：** 将 API、Gateway、Push、Message、Outbox 的入站 HTTP 路由与中间件迁移至 Gin，且保持原有外部行为。

**架构：** 每个服务以 `*gin.Engine` 作为唯一 HTTP 路由器；`http.Server` 继续仅负责监听、超时和优雅停机。API 处理器和认证中间件改为 Gin 处理器，运维端点改由 Gin 注册；Gateway 保留 Gorilla WebSocket，仅将路由分发改为 Gin。

**技术栈：** Go 1.26、Gin、Gorilla WebSocket、标准库 `http.Server`、现有单元测试与 `httptest`。

## 全局约束

- 所有既有 HTTP 方法、路径、状态码、JSON 结构和错误文案必须不变。
- `/healthz`、`/metrics`、`/v1/*` 以及 Gateway 的 WebSocket 路径匹配行为必须保持兼容：除运维路径外，任何路径仍进入 WebSocket 升级处理。
- Bearer Token 校验失败必须返回 `401` 和 `{"code":"unauthenticated","message":"authentication required"}`。
- 仍使用 `http.Server` 维持现有读取、写入与空闲超时及优雅停机。
- 不修改 gRPC、Kafka、MySQL、Redis、Worker 与 Docker 行为。
- 每个生产代码变更必须先有一个可观察到失败的测试。
- 验证命令使用 D 盘工具链：`CC=D:\DevTools\msys64\ucrt64\bin\gcc.exe`、`CGO_ENABLED=1`、`GOCACHE=D:\GoLand 2025.2.4\GoIM\.gocache`，且 `TEMP` 与 `TMP` 为 `D:\GoLand 2025.2.4\GoIM\.tmp`。

---

## 文件结构

- 修改 `go.mod` 与 `go.sum`：加入 `github.com/gin-gonic/gin`。
- 修改 `internal/transport/httpapi/router.go`：创建 Gin 引擎、路由组及认证中间件。
- 修改 `internal/transport/httpapi/auth_handler.go`、`conversation_handler.go`、`group_handler.go`、`errors.go`：改用 `*gin.Context`，保留请求限制和响应结构。
- 修改 `internal/observability/health.go` 与 `metrics.go`：提供 Gin 运维路由。
- 修改五个 `cmd/*/main.go`：接入 Gin，同时保留 `http.Server` 生命周期。
- 修改 `internal/gateway/handler.go`：将网关入口暴露为 Gin 处理器。
- 修改 HTTP API、可观测性与网关的既有测试：新增 Gin 类型及兼容性断言。

### 任务 1：引入 Gin，迁移 API 路由与认证中间件

**文件：**

- 修改：`go.mod`、`go.sum`
- 修改：`internal/transport/httpapi/router.go`
- 修改：`internal/transport/httpapi/auth_handler_test.go`

**接口：**

- 消费：`auth.TokenVerifier.Verify(string) (uint64, error)`。
- 产出：`NewRouter(service *auth.Service, tokens auth.TokenVerifier, protected gin.HandlerFunc, conversations ...*conversation.Service) *gin.Engine`。
- 产出：`RequireUser(tokens auth.TokenVerifier) gin.HandlerFunc`，成功后 Go 请求上下文中仍可由 `auth.UserIDFromContext` 取得用户标识。

- [ ] **步骤 1：加入依赖**

运行：

```powershell
go get github.com/gin-gonic/gin@v1.11.0
go mod tidy
```

预期：`go.mod` 的直接依赖出现 `github.com/gin-gonic/gin v1.11.0`。

- [ ] **步骤 2：先写会失败的 Gin 路由测试**

在 `auth_handler_test.go` 导入 `github.com/gin-gonic/gin`，增加：

```go
func TestNewRouterReturnsGinEngine(t *testing.T) {
	router, _ := newRouter(t)
	if _, ok := any(router).(*gin.Engine); !ok {
		t.Fatalf("router type = %T, want *gin.Engine", router)
	}
}
```

将测试辅助函数返回类型暂时设为 `(http.Handler, *auth.Service)`，运行：

```powershell
go test ./internal/transport/httpapi -run TestNewRouterReturnsGinEngine -count=1
```

预期：失败，输出实际路由器类型为 `*http.ServeMux`。

- [ ] **步骤 3：以最小代码改为 Gin 路由**

在 `router.go` 中实现：

```go
func NewRouter(service *auth.Service, tokens auth.TokenVerifier, protected gin.HandlerFunc, conversations ...*conversation.Service) *gin.Engine {
	engine := gin.New()
	v1 := engine.Group("/v1")
	if service != nil {
		handler := &authHandler{service: service}
		v1.POST("/auth/register", handler.register)
		v1.POST("/auth/login", handler.login)
	}
	if protected != nil {
		v1.GET("/me", RequireUser(tokens), protected)
	}
	return engine
}

func RequireUser(tokens auth.TokenVerifier) gin.HandlerFunc {
	return func(c *gin.Context) {
		header := c.GetHeader("Authorization")
		if !strings.HasPrefix(header, "Bearer ") {
			writeError(c, http.StatusUnauthorized, "unauthenticated", "authentication required")
			c.Abort()
			return
		}
		userID, err := tokens.Verify(strings.TrimPrefix(header, "Bearer "))
		if err != nil {
			writeError(c, http.StatusUnauthorized, "unauthenticated", "authentication required")
			c.Abort()
			return
		}
		c.Set("user_id", userID)
		c.Request = c.Request.WithContext(auth.ContextWithUserID(c.Request.Context(), userID))
		c.Next()
	}
}
```

将测试辅助函数返回类型改为 `(*gin.Engine, *auth.Service)`，并将受保护处理器改为 `func(c *gin.Context)`。

- [ ] **步骤 4：验证 API 路由与认证中间件**

运行：

```powershell
go test ./internal/transport/httpapi -run 'Test(NewRouterReturnsGinEngine|RequireUser)' -count=1
```

预期：选中测试全部通过，且 Gin 未输出默认访问日志。

- [ ] **步骤 5：提交**

```powershell
git add go.mod go.sum internal/transport/httpapi/router.go internal/transport/httpapi/auth_handler_test.go
git commit -m "feat: route API requests through Gin"
```

### 任务 2：迁移 API 业务处理器并保持响应兼容

**文件：**

- 修改：`internal/transport/httpapi/auth_handler.go`
- 修改：`internal/transport/httpapi/conversation_handler.go`
- 修改：`internal/transport/httpapi/group_handler.go`
- 修改：`internal/transport/httpapi/errors.go`
- 修改：`internal/transport/httpapi/router.go`
- 修改：`internal/transport/httpapi/auth_handler_test.go`
- 修改：`internal/transport/httpapi/conversation_handler_test.go`

**接口：**

- 消费：任务 1 的 `RequireUser(tokens) gin.HandlerFunc`。
- 产出：所有 HTTP API 处理器签名为 `func(c *gin.Context)`。
- 产出：`writeJSON(c *gin.Context, status int, value any)` 与 `writeError(c *gin.Context, status int, code, message string)`。

- [ ] **步骤 1：先写会失败的 Gin 路径参数测试**

在 `conversation_handler_test.go` 加入：

```go
func TestConversationRoutesUseGinPathParameters(t *testing.T) {
	router, token := newConversationRouter(t, &httpConversationStore{})
	recorder := httptest.NewRecorder()
	req := newJSONRequest(http.MethodGet, "/v1/conversations/9/messages?after_sequence=2&limit=5", "")
	req.Header.Set("Authorization", "Bearer "+token)
	router.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
}
```

运行：

```powershell
go test ./internal/transport/httpapi -count=1
```

预期：在路由已改为 Gin、业务处理器尚未改签名的状态下，因处理器类型不匹配而失败。

- [ ] **步骤 2：以最小代码改写处理器和响应辅助函数**

使用以下辅助函数，确保错误体结构不变：

```go
func writeJSON(c *gin.Context, status int, value any) {
	c.JSON(status, value)
}

func writeError(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, errorResponse{Code: code, Message: message})
}
```

将认证请求解码改为下列行为，保持 16 KiB 限制、尾随 JSON 检查与原有 `413`/`400` 错误：

```go
func decodeAuthRequest(c *gin.Context, target any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxAuthBodyBytes)
	decoder := json.NewDecoder(c.Request.Body)
	err := decoder.Decode(target)
	if err == nil {
		var extra any
		err = decoder.Decode(&extra)
		if errors.Is(err, io.EOF) {
			return true
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(c, http.StatusRequestEntityTooLarge, "request_too_large", "request body exceeds 16 KiB")
	} else {
		writeError(c, http.StatusBadRequest, "invalid_request", "invalid request")
	}
	return false
}
```

将会话和群组处理器改为读取 `c.Request.Context()`、`c.Param("id")` 与 `c.Query(name)`；用户标识仍从 `auth.UserIDFromContext(c.Request.Context())` 获取。所有 `w.WriteHeader(http.StatusNoContent)` 改为 `c.Status(http.StatusNoContent)`。

在任务 1 的 `v1` 路由组中注册：

```go
v1.POST("/conversations/direct", RequireUser(tokens), conversationHandler.createDirect)
v1.GET("/conversations/:id/messages", RequireUser(tokens), conversationHandler.listMessages)
v1.POST("/groups", RequireUser(tokens), groupHandler.create)
v1.POST("/groups/:id/members", RequireUser(tokens), groupHandler.addMember)
```

- [ ] **步骤 3：验证 API 契约**

运行：

```powershell
go test ./internal/transport/httpapi -count=1
```

预期：注册、登录、超大或分块主体、会话分页、群组权限及所有既有错误体断言均通过。

- [ ] **步骤 4：提交**

```powershell
git add internal/transport/httpapi
git commit -m "feat: migrate API handlers to Gin"
```

### 任务 3：用 Gin 暴露运维端点并接入 API、Push、Message 与 Outbox

**文件：**

- 修改：`internal/observability/health.go`
- 修改：`internal/observability/metrics.go`
- 修改：`internal/observability/metrics_test.go`
- 修改：`cmd/api/main.go`、`cmd/push/main.go`、`cmd/message/main.go`、`cmd/outbox/main.go`

**接口：**

- 产出：`RegisterRoutes(engine *gin.Engine, metrics *Metrics, health *Health)`，将运维接口添加到已有 Gin 引擎。
- 产出：`NewRouter(application gin.HandlerFunc, metrics *Metrics, health *Health) *gin.Engine`，供仅有运维接口的服务创建引擎。
- 产出：`func (h *Health) Handle(c *gin.Context)` 与 `func (m *Metrics) Handle(c *gin.Context)`。
- 消费：命令将 `*gin.Engine` 直接赋给 `http.Server.Handler`。

- [ ] **步骤 1：先写会失败的运维路由测试**

在 `metrics_test.go` 加入：

```go
func TestNewRouterServesOperationalEndpointsWithGin(t *testing.T) {
	metrics := NewMetrics()
	engine := NewRouter(func(c *gin.Context) { c.Status(http.StatusNoContent) }, metrics, NewHealth())
	if _, ok := any(engine).(*gin.Engine); !ok {
		t.Fatalf("router type = %T, want *gin.Engine", engine)
	}
	for path, want := range map[string]int{"/healthz": http.StatusOK, "/metrics": http.StatusOK, "/missing": http.StatusNoContent} {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != want { t.Fatalf("%s status=%d want=%d", path, recorder.Code, want) }
	}
}
```

运行：

```powershell
go test ./internal/observability -run TestNewRouterServesOperationalEndpointsWithGin -count=1
```

预期：失败，因为 `NewRouter` 尚不存在。

- [ ] **步骤 2：实现 Gin 运维处理器**

保留 `Probe`、`Bounded` 和 `NewHealthWithProbes`；新增：

```go
func (h *Health) Handle(c *gin.Context) {
	for _, probe := range h.probes {
		if err := probe(c.Request.Context()); err != nil {
			c.String(http.StatusServiceUnavailable, "dependency unavailable")
			return
		}
	}
	c.Status(http.StatusOK)
}

func NewRouter(application gin.HandlerFunc, metrics *Metrics, health *Health) *gin.Engine {
	engine := gin.New()
	RegisterRoutes(engine, metrics, health)
	engine.NoRoute(application)
	return engine
}

func RegisterRoutes(engine *gin.Engine, metrics *Metrics, health *Health) {
	if metrics == nil { metrics = NewMetrics() }
	if health == nil { health = NewHealth() }
	engine.GET("/metrics", metrics.Handle)
	engine.GET("/healthz", health.Handle)
}
```

将 `Metrics.ServeHTTP` 的文本生成提取为 `render() []byte`，在 `Handle` 中调用：

```go
func (m *Metrics) Handle(c *gin.Context) {
	c.Data(http.StatusOK, "text/plain; version=0.0.4; charset=utf-8", m.render())
}
```

Push、Message、Outbox 改用 `observability.NewRouter`。它们的应用处理器为：

```go
func(c *gin.Context) { c.Status(http.StatusNotFound) }
```

API 在 `httpapi.NewRouter` 返回的引擎上调用 `observability.RegisterRoutes(router, metrics, health)`；不能把 Gin 引擎再包进另一个 HTTP 处理器。

- [ ] **步骤 3：验证运维与命令测试**

运行：

```powershell
go test ./internal/observability ./cmd/api ./cmd/push ./cmd/message ./cmd/outbox -count=1
```

预期：失败探针仍返回 `503`，指标正文不变，API 的四项 HTTP 超时仍为有效值。

- [ ] **步骤 4：提交**

```powershell
git add internal/observability cmd/api cmd/push cmd/message cmd/outbox
git commit -m "feat: serve operational endpoints with Gin"
```

### 任务 4：通过 Gin 注册 Gateway WebSocket 并完成回归验证

**文件：**

- 修改：`internal/gateway/handler.go`
- 修改：`internal/gateway/handler_test.go`
- 修改：`cmd/gateway/main.go`
- 修改：`integration/complete_loop_test.go`（仅在路由构造需要调整时）

**接口：**

- 产出：`NewHandler(manager *Manager, verifier auth.TokenVerifier, options HandlerOptions) gin.HandlerFunc`。
- 消费：`gateway.NewHandler(...)` 可作为 Gin 的兜底处理器，使用 `c.Writer` 与 `c.Request` 完成 Gorilla WebSocket 升级。

- [ ] **步骤 1：先写会失败的 Gin WebSocket 路由测试**

在 `handler_test.go` 导入 Gin，并加入：

```go
func TestGatewayHandlerRegistersThroughGin(t *testing.T) {
	manager := NewManager()
	tokens := auth.NewTokenManager("test-secret", time.Hour)
	token, err := tokens.Issue(7)
	if err != nil { t.Fatal(err) }
	engine := gin.New()
	engine.GET("/ws", NewHandler(manager, tokens, HandlerOptions{CheckOrigin: func(*http.Request) bool { return true }}))
	server := httptest.NewServer(engine)
	defer server.Close()
	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"
	header := http.Header{"Authorization": []string{"Bearer " + token}}
	conn, response, err := websocket.DefaultDialer.Dial(url, header)
	if err != nil { t.Fatalf("websocket dial status=%v: %v", response, err) }
	defer conn.Close()
}
```

运行：

```powershell
go test ./internal/gateway -run TestGatewayHandlerRegistersThroughGin -count=1
```

预期：旧 `http.Handler` 返回值不能作为 Gin 处理器注册，测试不通过。

- [ ] **步骤 2：最小改写 Gateway 路由入口**

保留配置和 socket 生命周期，拆出构造函数后实现：

```go
func NewHandler(manager *Manager, verifier auth.TokenVerifier, options HandlerOptions) gin.HandlerFunc {
	h := newConfiguredHandler(manager, verifier, options)
	return func(c *gin.Context) {
		h.serve(c.Writer, c.Request)
	}
}
```

将当前 `ServeHTTP(writer, request)` 重命名为 `serve(writer, request)`，函数体不变。保持 `HandlerOptions.CheckOrigin func(*http.Request) bool` 不变。

在 `cmd/gateway/main.go` 中以一个 Gin 引擎注册：

```go
observability.RegisterRoutes(engine, metrics, health)
engine.NoRoute(wsHandler)
```

不得只注册 `/ws`。这样 `/healthz` 和 `/metrics` 仍优先匹配，而其他路径保持与迁移前相同，都会进入 WebSocket 升级处理器。

- [ ] **步骤 3：执行 Gateway 与全量验证**

运行：

```powershell
go test ./internal/gateway -count=1
go test ./... -count=1
go test -race ./... -count=1
go vet ./...
```

预期：Gateway 未授权请求仍为 `401`，非升级请求仍为 `426`；WebSocket、在线状态、消息顺序和生命周期测试均通过；全量测试、竞态测试和静态检查均以退出码 `0` 完成。

- [ ] **步骤 4：提交**

```powershell
git add internal/gateway cmd/gateway integration
git commit -m "feat: route gateway websocket through Gin"
```

### 任务 5：最终路由与依赖审阅

**文件：**

- 修改：仅在审阅发现可证明的问题时修改受影响文件。
- 测试：全部 `*_test.go` 与 `integration/complete_loop_test.go`。

**接口：**

- 消费：任务 1 至任务 4 的 Gin 路由器与处理器。
- 产出：无旧标准库路由构造的工作树及可重复验证证据。

- [ ] **步骤 1：检查旧路由构造与模块整洁性**

运行：

```powershell
rg -n --glob '*.go' 'http\.NewServeMux|\.HandleFunc\(|http\.NotFoundHandler\(|observability\.Handler\(' cmd internal
go mod tidy
git diff --check
git status --short
```

预期：无旧标准库路由构造或旧 `observability.Handler` 调用；保留的标准库 HTTP 用法仅为 `http.Server`、请求/响应类型或 Gorilla WebSocket 必需类型。

- [ ] **步骤 2：最终验证**

运行：

```powershell
go test ./... -count=1
go test -race ./... -count=1
go vet ./...
```

预期：三个命令均以退出码 `0` 完成。

- [ ] **步骤 3：提交最终整理（如有）**

若上一步引起模块或代码变动，运行：

```powershell
git add go.mod go.sum cmd internal integration
git commit -m "chore: finalize Gin HTTP migration"
```

若工作树无改动，不创建空提交。
