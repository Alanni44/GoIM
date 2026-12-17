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

