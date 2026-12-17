# Complete-loop functional-gap report

Commit: `9f5975e feat: wire API and websocket sync`

## Delivered

- `cmd/api` now opens MySQL, builds the existing authentication and conversation
  services, and serves the existing HTTP router. It requires `GOIM_MYSQL_DSN`
  and `GOIM_JWT_SECRET` and reports MySQL in health checks.
- Gateway now opens MySQL and gives its WebSocket handler a conversation service.
  An authenticated `SYNC` frame uses the existing membership-checked,
  ascending-history service and emits each result as a `MESSAGE` frame.
- The integration Compose profile injects the API/gateway database DSNs and shared
  JWT secret, and exposes API port 8080.
- The external integration harness now safely skips unless API and two WebSocket
  endpoint variables are provided. When configured, it registers/logs in both
  users, creates their direct conversation, verifies online delivery, HTTP
  history, and offline WebSocket SYNC.
- Architecture, protocol, and README documentation describe the implemented
  contract.

## TDD evidence

- Added `TestSyncFrameStreamsAuthorizedHistoryInSequenceOrder` before production
  SYNC handling. The initial focused run failed because
  `HandlerOptions.ConversationService` did not exist; after the minimal handler
  implementation it passed.

## Verification

- `go test ./internal/gateway ./cmd/api ./cmd/gateway -v` — pass.
- `go test -tags=integration ./integration -v` — pass; acceptance test safely
  skipped because `GOIM_API_URL` is unset.
- `go test ./...` — pass.
- `go test -race ./...` — pass with the known-good Windows CGO compiler, temp,
  and cache environment.
- `go vet ./...` — pass in the same environment.
- `git diff --check` — clean before commit.

Docker was not run, per task instruction.
