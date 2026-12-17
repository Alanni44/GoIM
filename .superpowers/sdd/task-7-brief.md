## Task 7: Wire Gateway SEND/ACK to Message gRPC and Redis Presence

Create `internal/message/client.go`, `internal/presence/repository.go`, and
`internal/presence/heartbeat.go`; modify `internal/gateway/handler.go` and
`cmd/gateway/main.go`; add gateway SEND handler and presence repository tests.

Required interfaces:

- `presence.Repository.Set(ctx, userID, gatewayID string, ttl time.Duration) error`
- `presence.Repository.Get(ctx, userID) (gatewayID string, ok bool, err error)`
- `presence.Repository.DeleteIfOwned(ctx, userID, gatewayID string) error`
- Gateway SEND calls `MessageServiceClient.SendMessage`; a successful result writes
  a WebSocket `ACK` with client message ID, message ID, and sequence.

Required behavior:

- Write failing SEND-to-ACK and presence ownership tests first.
- Run `go test ./internal/gateway ./internal/presence -run 'Test(SendFrame|Presence)' -v`.
- Set `goim:presence:user:{userID}` only after WebSocket authentication.
- Renew presence at one-third of its TTL while the connection is alive.
- Delete presence only if its Redis value remains this gateway ID, so stale
  connections cannot delete newer routes.
- On a gRPC deadline or failure, write a retryable WebSocket error, never ACK.
- Verify with `go test -race ./internal/gateway ./internal/presence -v` and commit
  as `feat: route WebSocket sends through message service`.
