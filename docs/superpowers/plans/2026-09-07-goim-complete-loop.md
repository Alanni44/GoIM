# GoIM Complete Loop Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build a Docker Compose-runnable Go IM backend with authenticated WebSocket messaging, multi-Gateway delivery, durable ordered messages, and offline synchronization.

**Architecture:** A single Go module contains independently executable API, Gateway, Message, Push, and Outbox processes. Gateway uses synchronous gRPC to persist a client message through Message; Message persists transactionally and records an outbox event; Outbox publishes Kafka events; Push resolves Presence in Redis and uses gRPC to deliver to the target Gateway.

**Tech Stack:** Go 1.26, Gin, gorilla/websocket, gRPC and Protobuf, `database/sql`, MySQL, go-redis, kafka-go, Prometheus, slog, Docker Compose, Testcontainers for integration tests.

## Global Constraints

- Use a single local module name: `goim`; do not introduce an ORM.
- MySQL is the source of truth for users, memberships, messages, idempotency records, sequences, and outbox events.
- Redis holds only TTL-bound Presence, rate-limit, and short-lived coordination state.
- Kafka carries only durable asynchronous events; it is not used for RPC or Gateway routing.
- Guarantee sequence order only within one conversation; never claim global order or exactly-once delivery.
- `client_message_id` is mandatory for SEND and deduplicated by `UNIQUE(sender_id, client_message_id)`.
- Every goroutine must be cancellable from a service Context and waited during shutdown.
- Use JSON for client WebSocket frames and Protobuf/gRPC for service-to-service calls.
- Run `go test ./...`, `go test -race ./...`, `go vet ./...`, and `docker compose up --build` before calling a milestone complete.

---

## Target file structure

```text
api/proto/im/v1/message.proto          Message and delivery gRPC contracts
buf.gen.yaml                           Go Protobuf generation settings
cmd/api/main.go                        HTTP API process
cmd/gateway/main.go                    WebSocket and Gateway delivery process
cmd/message/main.go                    Durable Message gRPC process
cmd/push/main.go                       Kafka consumer and targeted delivery process
cmd/outbox/main.go                     MySQL outbox Kafka publisher
internal/auth/                         Password and JWT services
internal/conversation/                 Conversation and membership domain
internal/gateway/                      Connection manager, WebSocket handler, delivery server
internal/message/                      Send-message transaction and gRPC server
internal/outbox/                       Outbox repository and publisher
internal/presence/                     Redis routes and TTL renewal
internal/repository/mysql/             SQL repositories and transaction helpers
internal/transport/httpapi/            Router, handlers, error responses
internal/transport/ws/                 Client frame contracts
internal/observability/                Metrics, health, logging helpers
migrations/                            Ordered SQL migrations
deploy/docker-compose.yml              Local dependency and service topology
tests/integration/                     Cross-process and storage integration tests
scripts/                               Load and fault test entry points
```

## Task 1: Establish the runnable project baseline

**Files:**
- Create: `go.mod`, `Makefile`, `.gitignore`, `.env.example`, `deploy/docker-compose.yml`, `configs/config.example.yaml`
- Create: `internal/config/config.go`, `internal/observability/logging.go`, `cmd/api/main.go`, `cmd/gateway/main.go`, `cmd/message/main.go`, `cmd/push/main.go`, `cmd/outbox/main.go`
- Test: `internal/config/config_test.go`

**Interfaces:**
- Produces `config.Load(path string) (Config, error)` and `observability.NewLogger(level string) *slog.Logger`.
- Every command exposes `GET /healthz` on its configured HTTP health port.

- [ ] **Step 1: Add the failing configuration test.**

```go
func TestLoadRejectsMissingRequiredAddress(t *testing.T) {
    _, err := Load("testdata/missing-gateway-address.yaml")
    if err == nil || !strings.Contains(err.Error(), "gateway.grpc_addr") {
        t.Fatalf("Load() error = %v, want gateway.grpc_addr validation error", err)
    }
}
```

- [ ] **Step 2: Run the test and verify it fails.**

Run: `go test ./internal/config -run TestLoadRejectsMissingRequiredAddress -v`  
Expected: FAIL because package and `Load` do not exist.

- [ ] **Step 3: Create the module, configuration loader, commands, and Compose services.**

```go
// internal/config/config.go
type Config struct {
    HTTPAddr string `yaml:"http_addr"`
    Gateway  struct { GRPCAddr string `yaml:"grpc_addr"` } `yaml:"gateway"`
}

func Load(path string) (Config, error) {
    var c Config
    // read YAML, then reject empty c.Gateway.GRPCAddr with the exact field name
    return c, nil
}
```

Compose must define `mysql`, `redis`, `kafka`, `api`, `gateway`, `message`, `push`, and `outbox`; only MySQL, Redis, and Kafka need public development ports. All commands must install signal-aware root Contexts and serve `/healthz`.

- [ ] **Step 4: Verify formatting, configuration, and container startup.**

Run: `go fmt ./...; go test ./internal/config -v; docker compose -f deploy/docker-compose.yml config`  
Expected: tests PASS and Compose prints normalized YAML.

- [ ] **Step 5: Commit the baseline.**

```bash
git add go.mod Makefile .gitignore .env.example configs deploy internal/config internal/observability cmd
git commit -m "chore: bootstrap GoIM services"
```

## Task 2: Define contracts, migrations, and SQL transaction primitives

**Files:**
- Create: `api/proto/im/v1/message.proto`, `buf.gen.yaml`, `Makefile` generation target
- Create: `migrations/000001_initial.up.sql`, `migrations/000001_initial.down.sql`
- Create: `internal/repository/mysql/db.go`, `internal/repository/mysql/conversation.go`
- Test: `internal/repository/mysql/conversation_test.go`

**Interfaces:**
- Produces `MessageService.SendMessage(context.Context, *SendMessageRequest) (*SendMessageResponse, error)` and `GatewayDelivery.DeliverMessage(context.Context, *DeliverMessageRequest) (*emptypb.Empty, error)`.
- Produces `ConversationRepository.NextSequence(ctx, tx, conversationID) (uint64, error)`.

- [ ] **Step 1: Write the transactional sequence test against MySQL.**

```go
func TestNextSequenceIsMonotonic(t *testing.T) {
    tx, _ := db.BeginTx(ctx, nil)
    got, err := repo.NextSequence(ctx, tx, conversationID)
    require.NoError(t, err)
    require.Equal(t, uint64(1), got)
    require.NoError(t, tx.Commit())
}
```

- [ ] **Step 2: Run it and verify the missing migration/repository failure.**

Run: `go test ./internal/repository/mysql -run TestNextSequenceIsMonotonic -v`  
Expected: FAIL because schema and repository do not exist.

- [ ] **Step 3: Define Protobuf and schema invariants.**

```proto
service MessageService { rpc SendMessage(SendMessageRequest) returns (SendMessageResponse); }
service GatewayDelivery { rpc DeliverMessage(DeliverMessageRequest) returns (google.protobuf.Empty); }
message SendMessageRequest { uint64 sender_id = 1; string client_message_id = 2; uint64 conversation_id = 3; string content = 4; }
message SendMessageResponse { uint64 message_id = 1; uint64 sequence = 2; bool duplicate = 3; }
```

The migration must create `users`, `conversations`, `conversation_members`, `messages`, `message_deduplications`, `message_receipts`, and `outbox_events`; include `UNIQUE(conversation_id, sequence)` and `UNIQUE(sender_id, client_message_id)`. Implement `NextSequence` using `SELECT max_sequence ... FOR UPDATE`, then `UPDATE conversations SET max_sequence = ?` in the same transaction.

- [ ] **Step 4: Generate contracts and verify transaction behavior.**

Run: `make proto; go test ./internal/repository/mysql -run TestNextSequenceIsMonotonic -v`  
Expected: generated Go code exists and the test PASSes.

- [ ] **Step 5: Commit contracts and persistence foundation.**

```bash
git add api buf.gen.yaml Makefile migrations internal/repository/mysql
git commit -m "feat: add IM contracts and durable schema"
```

## Task 3: Implement authentication and HTTP error conventions

**Files:**
- Create: `internal/auth/password.go`, `internal/auth/jwt.go`, `internal/auth/service.go`
- Create: `internal/transport/httpapi/router.go`, `internal/transport/httpapi/auth_handler.go`, `internal/transport/httpapi/errors.go`
- Create: `internal/repository/mysql/user.go`
- Test: `internal/auth/service_test.go`, `internal/transport/httpapi/auth_handler_test.go`

**Interfaces:**
- Produces `auth.Service.Register(ctx, email, password, displayName) (User, error)` and `auth.Service.Login(ctx, email, password) (string, error)`.
- Produces authenticated HTTP principal `auth.UserIDFromContext(ctx) (uint64, bool)`.

- [ ] **Step 1: Write HTTP tests for registration, login, and unauthenticated rejection.**

```go
func TestLoginReturnsBearerToken(t *testing.T) {
    rr := httptest.NewRecorder()
    router.ServeHTTP(rr, newJSONRequest("POST", "/v1/auth/login", `{"email":"a@b.test","password":"correct horse"}`))
    require.Equal(t, http.StatusOK, rr.Code)
    require.NotEmpty(t, responseToken(rr.Body.Bytes()))
}
```

- [ ] **Step 2: Run the auth tests and verify they fail.**

Run: `go test ./internal/auth ./internal/transport/httpapi -run 'Test(Login|Register)' -v`  
Expected: FAIL because handlers and services do not exist.

- [ ] **Step 3: Implement password hashing, JWT middleware, and stable error JSON.**

Use bcrypt for password hashes. Return errors as `{"code":"invalid_credentials","message":"invalid email or password"}`; never expose SQL or JWT parser errors. Add a `RequireUser` middleware to the router and store only the numeric user ID in request Context.

- [ ] **Step 4: Run unit tests and static checks.**

Run: `go test ./internal/auth ./internal/transport/httpapi -v; go vet ./...`  
Expected: PASS with no vet diagnostics.

- [ ] **Step 5: Commit authentication.**

```bash
git add internal/auth internal/transport/httpapi internal/repository/mysql/user.go
git commit -m "feat: add user authentication API"
```

## Task 4: Implement conversations, group membership, and history synchronization

**Files:**
- Create: `internal/conversation/service.go`, `internal/repository/mysql/conversation_member.go`
- Create: `internal/transport/httpapi/conversation_handler.go`, `internal/transport/httpapi/group_handler.go`
- Test: `internal/conversation/service_test.go`, `internal/transport/httpapi/conversation_handler_test.go`

**Interfaces:**
- Produces `CreateDirect(ctx, userID, peerID uint64) (Conversation, error)`, `AddMember(ctx, actorID, conversationID, userID uint64) error`, and `ListMessages(ctx, userID, conversationID, after uint64, limit int) ([]Message, error)`.
- `ListMessages` returns ascending Sequence order and rejects non-members.

- [ ] **Step 1: Write failing ownership and sync-order tests.**

```go
func TestListMessagesRejectsNonMember(t *testing.T) {
    _, err := service.ListMessages(ctx, outsiderID, conversationID, 0, 100)
    require.ErrorIs(t, err, conversation.ErrNotMember)
}
```

- [ ] **Step 2: Run the conversation tests.**

Run: `go test ./internal/conversation ./internal/transport/httpapi -run 'Test(ListMessages|CreateDirect|AddMember)' -v`  
Expected: FAIL because the service does not exist.

- [ ] **Step 3: Implement direct-conversation uniqueness, group member role checks, and sync endpoint.**

Store a deterministic direct-conversation key for the two sorted user IDs so duplicate creation returns the existing conversation. `GET /v1/conversations/{id}/messages` accepts `after_sequence` and `limit`, clamps limit to 100, queries `sequence > ? ORDER BY sequence ASC LIMIT ?`, and verifies membership before querying messages.

- [ ] **Step 4: Verify behavior.**

Run: `go test ./internal/conversation ./internal/transport/httpapi -v`  
Expected: PASS; non-members receive `403` and returned sequences are ascending.

- [ ] **Step 5: Commit conversation APIs.**

```bash
git add internal/conversation internal/repository/mysql/conversation_member.go internal/transport/httpapi
git commit -m "feat: add conversations groups and message sync"
```

## Task 5: Build the Gateway connection manager and WebSocket protocol

**Files:**
- Create: `internal/gateway/manager.go`, `internal/gateway/connection.go`, `internal/gateway/heartbeat.go`, `internal/gateway/handler.go`
- Create: `internal/transport/ws/frame.go`, `internal/transport/ws/validate.go`
- Test: `internal/gateway/manager_test.go`, `internal/gateway/handler_test.go`, `internal/gateway/manager_benchmark_test.go`

**Interfaces:**
- Produces `Manager.Register(userID uint64, conn *Connection) error`, `Manager.Unregister(userID uint64, connID string)`, and `Manager.Deliver(userID uint64, frame ws.MessageFrame) error`.
- `Connection.Run(ctx)` owns exactly one reader goroutine and one writer goroutine.

- [ ] **Step 1: Write race-oriented manager tests.**

```go
func TestDeliverAfterUnregisterReturnsNotConnected(t *testing.T) {
    manager.Unregister(userID, connectionID)
    err := manager.Deliver(userID, ws.MessageFrame{MessageID: 1})
    require.ErrorIs(t, err, gateway.ErrNotConnected)
}

func TestHeartbeatClosesIdleConnection(t *testing.T) {
    clock := newFakeClock(time.Unix(0, 0))
    conn := newTestConnection(clock, 60*time.Second)
    clock.Advance(61 * time.Second)
    require.Eventually(t, conn.IsClosed, time.Second, time.Millisecond)
}
```

- [ ] **Step 2: Run the manager test under the race detector.**

Run: `go test -race ./internal/gateway -run TestDeliverAfterUnregisterReturnsNotConnected -v`  
Expected: FAIL because `Manager` does not exist.

- [ ] **Step 3: Implement 64-shard connection storage and bounded write queues.**

```go
type shard struct { mu sync.RWMutex; conns map[uint64]map[string]*Connection }
type Manager struct { shards [64]shard }
```

Each `Connection` has a fixed-capacity outbound channel. On a full queue, close only that connection with a slow-consumer close code, increment `gateway_slow_consumer_disconnects_total`, and never block a Push goroutine. `HeartbeatMonitor` receives `Connection.LastActive()` and closes connections idle longer than the configured timeout; tests use an injected `Clock`, not `time.Sleep`. Validate JSON `SEND`, `PING`, and `SYNC` frames; reject unknown types and content above the configured byte limit.

- [ ] **Step 4: Verify protocol, race safety, and benchmark.**

Run: `go test -race ./internal/gateway ./internal/transport/ws -v; go test -bench=BenchmarkManagerDeliver -benchmem ./internal/gateway`  
Expected: tests PASS; benchmark prints `ns/op`, `B/op`, and `allocs/op`.

- [ ] **Step 5: Commit the Gateway foundation.**

```bash
git add internal/gateway internal/transport/ws
git commit -m "feat: add sharded WebSocket gateway"
```

## Task 6: Implement durable idempotent SendMessage gRPC

**Files:**
- Create: `internal/message/service.go`, `internal/message/grpc_server.go`, `internal/repository/mysql/message.go`
- Test: `internal/message/service_test.go`, `internal/message/grpc_server_test.go`

**Interfaces:**
- Implements generated `MessageServiceServer.SendMessage(ctx, req)`.
- Produces `message.Service.Send(ctx, senderID uint64, clientMessageID string, conversationID uint64, content string) (Result, error)` where `Result` has `MessageID`, `Sequence`, and `Duplicate`.

- [ ] **Step 1: Write failing atomicity and deduplication tests.**

```go
func TestSendTwiceWithSameClientIDReturnsOriginalMessage(t *testing.T) {
    first, _ := service.Send(ctx, senderID, "c-1", conversationID, "hello")
    second, err := service.Send(ctx, senderID, "c-1", conversationID, "hello")
    require.NoError(t, err)
    require.Equal(t, first.MessageID, second.MessageID)
    require.True(t, second.Duplicate)
}
```

- [ ] **Step 2: Run the message tests.**

Run: `go test ./internal/message -run 'TestSend(Twice|RejectsNonMember)' -v`  
Expected: FAIL because `message.Service` does not exist.

- [ ] **Step 3: Implement one MySQL transaction per logical send.**

Within one transaction: verify membership; look up the `(sender_id, client_message_id)` record; return the original result if present; otherwise lock conversation, increment Sequence, insert message and dedup record, and insert an `outbox_events` row. Generate the message ID before insertion. Map unique-key races by re-reading the dedup row, never by inserting a second message.

- [ ] **Step 4: Expose gRPC and test duplicate handling.**

Run: `go test ./internal/message -v; go test -race ./internal/message -v`  
Expected: PASS; two simultaneous sends using one client ID persist exactly one message.

- [ ] **Step 5: Commit durable sending.**

```bash
git add internal/message internal/repository/mysql/message.go
git commit -m "feat: persist ordered idempotent messages"
```

## Task 7: Wire Gateway SEND/ACK to Message gRPC and Redis Presence

**Files:**
- Create: `internal/message/client.go`, `internal/presence/repository.go`, `internal/presence/heartbeat.go`
- Modify: `internal/gateway/handler.go`, `cmd/gateway/main.go`
- Test: `internal/gateway/send_handler_test.go`, `internal/presence/repository_test.go`

**Interfaces:**
- Produces `presence.Repository.Set(ctx, userID, gatewayID string, ttl time.Duration) error`, `Get(ctx, userID) (gatewayID string, ok bool, err error)`, and `DeleteIfOwned(ctx, userID, gatewayID string) error`.
- Gateway SEND invokes `MessageServiceClient.SendMessage`; successful response becomes a WS `ACK` frame.

- [ ] **Step 1: Write failing SEND-to-ACK and Presence ownership tests.**

```go
func TestSendFrameWritesACKFromMessageService(t *testing.T) {
    fakeMessage.expect("c-1", 101, 7)
    sendFrame(connection, `{"type":"SEND","client_message_id":"c-1","conversation_id":9,"content":"hi"}`)
    require.JSONEq(t, `{"type":"ACK","client_message_id":"c-1","message_id":101,"sequence":7}`, nextOutbound(connection))
}
```

- [ ] **Step 2: Run the tests.**

Run: `go test ./internal/gateway ./internal/presence -run 'Test(SendFrame|Presence)' -v`  
Expected: FAIL because Message client and Presence repository do not exist.

- [ ] **Step 3: Implement synchronous RPC, ACK framing, TTL renewal, and cleanup.**

The Gateway sets `goim:presence:user:{userID}` only after WebSocket authentication. Renew it at one-third of TTL while the connection remains alive. Delete only if the Redis value still equals this Gateway ID, so a stale connection cannot delete a newer route. On gRPC deadline or failure, send a retryable WS error rather than ACK.

- [ ] **Step 4: Verify behavior and race safety.**

Run: `go test -race ./internal/gateway ./internal/presence -v`  
Expected: PASS; failed Message RPC never emits ACK.

- [ ] **Step 5: Commit Gateway-to-Message integration.**

```bash
git add internal/message/client.go internal/presence internal/gateway cmd/gateway
git commit -m "feat: route WebSocket sends through message service"
```

## Task 8: Publish outbox events and push to remote Gateways

**Files:**
- Create: `internal/outbox/repository.go`, `internal/outbox/publisher.go`, `internal/push/consumer.go`, `internal/push/service.go`
- Modify: `internal/gateway/grpc_server.go`, `cmd/outbox/main.go`, `cmd/push/main.go`
- Test: `internal/outbox/publisher_test.go`, `internal/push/service_test.go`

**Interfaces:**
- Produces `outbox.Publisher.Run(ctx) error` and `push.Service.Handle(ctx, MessageCreated) error`.
- Gateway implements `GatewayDelivery.DeliverMessage(ctx, req)` by calling `Manager.Deliver`.

- [ ] **Step 1: Write failing tests for at-least-once event handling.**

```go
func TestPushSkipsOfflineRecipientAndDeliversOnlineRecipient(t *testing.T) {
    routes.Set(receiverOnline, "gateway-b")
    err := push.Handle(ctx, eventFor(senderID, receiverOffline, receiverOnline))
    require.NoError(t, err)
    require.Equal(t, 1, gatewayClient.DeliverCalls("gateway-b"))
}
```

- [ ] **Step 2: Run the outbox and Push tests.**

Run: `go test ./internal/outbox ./internal/push -v`  
Expected: FAIL because publisher and consumer do not exist.

- [ ] **Step 3: Implement reliable event publication and targeted delivery.**

Outbox selection must lock a bounded batch of unpublished rows, publish with Kafka key `conversation_id`, then mark only successfully published rows. A process crash can republish an event; Push and client delivery must therefore tolerate duplicates by `message_id`. Push resolves every recipient via Redis; for each present user it creates a deadline-bound gRPC client to the selected Gateway and calls `DeliverMessage`. No route means no push attempt: offline sync remains the delivery path.

- [ ] **Step 4: Verify units and integration with Kafka.**

Run: `go test ./internal/outbox ./internal/push -v; go test ./tests/integration -run TestKafkaPushAcrossGateways -v`  
Expected: PASS; a remote Gateway emits a MESSAGE frame for an online recipient.

- [ ] **Step 5: Commit asynchronous push.**

```bash
git add internal/outbox internal/push internal/gateway/grpc_server.go cmd/outbox cmd/push
git commit -m "feat: publish message events and push across gateways"
```

## Task 9: Add observability, limits, and graceful shutdown

**Files:**
- Create: `internal/observability/metrics.go`, `internal/observability/health.go`, `internal/ratelimit/limiter.go`
- Modify: all `cmd/*/main.go`, Gateway, Message, Push, Outbox services
- Test: `internal/observability/metrics_test.go`, `internal/ratelimit/limiter_test.go`

**Interfaces:**
- Produces `/metrics` and `/healthz`; `healthz` returns 200 only when required dependency probes succeed.
- Produces `limiter.Allow(ctx, userID uint64) (bool, error)`.

- [ ] **Step 1: Write failing metrics and rate-limit tests.**

```go
func TestLimiterRejectsThirdMessageWithinWindow(t *testing.T) {
    require.True(t, limiter.Allow(ctx, userID))
    require.True(t, limiter.Allow(ctx, userID))
    require.False(t, limiter.Allow(ctx, userID))
}
```

- [ ] **Step 2: Run the focused tests.**

Run: `go test ./internal/observability ./internal/ratelimit -v`  
Expected: FAIL because the packages do not exist.

- [ ] **Step 3: Instrument all critical transitions.**

Expose gauges/counters/histograms for active WebSocket connections, connection open/close totals, SEND accepted/rejected totals, Message transaction duration, Kafka outbox backlog, Push delivery success/failure, slow-consumer disconnects, goroutine count, and heap allocations. Use Redis atomic counters with expiry for per-user SEND limits. Shutdown order is: reject new HTTP/WS connections, unregister Presence, cancel consumer/publisher loops, stop gRPC servers, wait for goroutines, close dependency pools.

- [ ] **Step 4: Verify metrics and shutdown.**

Run: `go test ./internal/observability ./internal/ratelimit -v; go test -race ./...`  
Expected: PASS; no data race and metrics registry has no duplicate collector panic.

- [ ] **Step 5: Commit operational safeguards.**

```bash
git add internal/observability internal/ratelimit cmd internal/gateway internal/message internal/push internal/outbox
git commit -m "feat: add metrics limits and graceful shutdown"
```

## Task 10: Create complete integration, load, and fault demonstrations

**Files:**
- Create: `tests/integration/complete_loop_test.go`, `tests/integration/docker_test.go`
- Create: `scripts/load.go`, `scripts/fault-test.ps1`, `docs/architecture.md`, `docs/protocol.md`, `README.md`
- Modify: `deploy/docker-compose.yml`, `Makefile`

**Interfaces:**
- Produces `make test-integration`, `make load`, and `make fault-test`.
- Documents all HTTP/WS/gRPC message fields, known guarantees, and non-guarantees.

- [ ] **Step 1: Write the end-to-end acceptance test before the harness.**

```go
func TestCompleteLoopAcrossTwoGateways(t *testing.T) {
    a := connectGateway(t, gatewayA, login(t, "a@goim.test"))
    b := connectGateway(t, gatewayB, login(t, "b@goim.test"))
    a.Send(sendFrame("client-1", conversationID, "hello"))
    require.Equal(t, "ACK", a.Next().Type)
    require.Equal(t, "MESSAGE", b.Next().Type)
    b.Close()
    a.Send(sendFrame("client-2", conversationID, "offline"))
    requireSequences(t, syncMessages(t, bToken, conversationID, 0), []uint64{1, 2})
}
```

- [ ] **Step 2: Run it and verify the harness failure.**

Run: `go test ./tests/integration -run TestCompleteLoopAcrossTwoGateways -v`  
Expected: FAIL until Compose and test environment are available.

- [ ] **Step 3: Build the deterministic test environment and documentation.**

Use Testcontainers or a dedicated Compose test profile for MySQL, Redis, and Kafka; start two Gateway instances with distinct IDs and addresses. The load tool must report attempted sends, ACK latency percentiles, received message count, duplicate count, and process memory. The PowerShell fault script must stop one Gateway, wait for Presence TTL expiry, restart it, pause Kafka, create messages, resume Kafka, and assert synchronization remains complete.

- [ ] **Step 4: Run the release verification suite.**

Run: `go test ./...; go test -race ./...; go vet ./...; docker compose -f deploy/docker-compose.yml up --build -d; go test ./tests/integration -v; go run ./scripts/load.go -clients 100 -messages 10; powershell -ExecutionPolicy Bypass -File ./scripts/fault-test.ps1`  
Expected: all Go checks PASS; integration confirms cross-Gateway ACK/MESSAGE and offline sync; load and fault scripts print a successful summary.

- [ ] **Step 5: Commit the complete-loop demonstration.**

```bash
git add tests scripts docs README.md deploy Makefile
git commit -m "docs: add GoIM complete loop demonstrations"
```

## Plan self-review

### Spec coverage

- Authentication, direct chat, group membership, history sync: Tasks 3–4.
- WebSocket read/write lifecycle, heartbeat/timeout, sharded connections, slow-client handling: Tasks 5 and 7.
- Transactional Sequence, ID generation, ACK, idempotency: Task 6.
- Redis online routing, multi-Gateway delivery: Tasks 7–8.
- Kafka ordering and asynchronous delivery: Task 8.
- MySQL-as-truth and offline compensation: Tasks 4, 6, and 10.
- Metrics, logs, limits, graceful stop: Task 9.
- Docker Compose, benchmark, pprof-ready load work, and failure demonstrations: Tasks 1, 5, and 10.

### Deliberate deferred items

Custom TCP protocol, client Protobuf frames, large-group fan-out policies, timing wheel, and million-connection goals are excluded by the approved design and are not implementation gaps.
