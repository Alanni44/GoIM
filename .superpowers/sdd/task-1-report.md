# Task 1 Report: Runnable Project Baseline

## Files changed

- `go.mod`, `go.sum`: module `goim` and YAML dependency.
- `internal/config/config.go`: YAML loader with required `gateway.grpc_addr` and `http_addr` validation.
- `internal/config/config_test.go`, `internal/config/testdata/missing-gateway-address.yaml`: regression test for the mandated missing Gateway address failure.
- `internal/observability/logging.go`, `internal/observability/logging_test.go`: configurable structured logger and level test.
- `cmd/api/main.go`, `cmd/gateway/main.go`, `cmd/message/main.go`, `cmd/push/main.go`, `cmd/outbox/main.go`: signal-aware HTTP health servers exposing `GET /healthz`.
- `deploy/docker-compose.yml`, `Dockerfile`: MySQL, Redis, Kafka, and all five Go service containers.
- `Makefile`, `.env.example`, `configs/config.example.yaml`, `.gitignore`: local developer baseline.

## Tests and verification

- RED: `go test ./internal/config -run TestLoadRejectsMissingRequiredAddress -v` failed as expected before module creation: `cannot find main module`.
- GREEN: `go mod tidy; go test ./internal/config -v; go test ./internal/observability -v` passed.
- Final: `gofmt`, `go test ./...`, and `go vet ./...` passed. Test output covered all five command packages and both internal packages with no failures.
- Race suite: `go test -race ./...` could not run because the host has `CGO_ENABLED=0`; retrying with `CGO_ENABLED=1` failed because `gcc` is absent from PATH.
- Compose validation/startup: unavailable because `docker` is not installed or on PATH (`docker: The term 'docker' is not recognized`).

## Commit

- `3523ba36331001b25ae86e48e7f394ee3d44111c` — `chore: bootstrap GoIM services`

## Self-review

- Confirmed the module name is `goim`, no ORM was introduced, and the baseline does not implement later-task behavior.
- Confirmed every command installs a signal-aware root context and shuts its HTTP server down with a bounded context.
- Confirmed only MySQL, Redis, and Kafka declare public Compose ports; all required service names are present.
- Restored pre-existing `.gitignore` entries after initially replacing them.

## Concerns

- The environment prevents the required race-detector and Docker Compose verification. These should be run on a host with a C compiler and Docker installed before declaring the milestone fully verified.

## Review fix: Go 1.26 and joined graceful shutdown

### Files changed

- `go.mod`: changed the module toolchain directive from Go 1.24 to Go 1.26.
- `Dockerfile`: changed the build image from `golang:1.24` to `golang:1.26`.
- `internal/health/server.go`, `internal/health/server_test.go`: added a context-driven server lifecycle helper and focused test. It starts `ListenAndServe`, responds to cancellation with a five-second-bounded `Shutdown`, then waits for the serving result before returning.
- `cmd/api/main.go`, `cmd/gateway/main.go`, `cmd/message/main.go`, `cmd/push/main.go`, `cmd/outbox/main.go`: each command now calls the joined lifecycle helper; no command owns an unjoined shutdown goroutine.

### Exact commands and output

- RED: `go test ./internal/health -run TestServeWaitsForCancellationShutdown -v`
  - Output: `undefined: Serve`; `FAIL goim/internal/health [build failed]`.
- Focused GREEN: `gofmt -w internal/health; go test ./internal/health -run TestServeWaitsForCancellationShutdown -v`
  - Output: `PASS`; `ok goim/internal/health`.
- Final: `go version; go test ./...; go vet ./...; git diff --check; git status --short`
  - Output: `go version go1.26.0 windows/amd64`; every command package reported `[no test files]`; `internal/config`, `internal/health`, and `internal/observability` all reported `ok`; `go vet` and `git diff --check` produced no diagnostics.

### Commit

- `523b5fc15430fe67a642e3fae8f79f61c4b57cc3` — `fix: join service shutdown`

### Self-review

- The Go source and Docker build image are aligned to the plan-required 1.26 version.
- Each command retains its signal-aware root Context, stops accepting work through `http.Server.Shutdown`, bounds shutdown to five seconds, and waits for `ListenAndServe` to return before exiting.
- The helper's lifecycle behavior was validated test-first. No Task 2 files or contracts were changed.

## P1 review fix: join server goroutine after shutdown error

### Files changed

- `internal/health/server.go`: renamed the lifecycle entrypoint to `Run` and made its cancellation path always read the `ListenAndServe` result after `Shutdown`, returning any shutdown error only after that join completes.
- `internal/health/server_test.go`: added `TestRunJoinsServeAfterShutdownTimeout`, which holds an active request past a 10 ms shutdown deadline and verifies `run` returns the shutdown timeout only after its serving goroutine has finished.
- `cmd/api/main.go`, `cmd/gateway/main.go`, `cmd/message/main.go`, `cmd/push/main.go`, `cmd/outbox/main.go`: call `health.Run`.

### Exact commands and output

- RED: `go test ./internal/health -run TestRunJoinsServeAfterShutdownTimeout -v`
  - Output: `undefined: run`; `FAIL goim/internal/health [build failed]`.
- Focused GREEN: `gofmt -w internal/health; go test ./internal/health -run 'TestRun(WaitsForCancellationShutdown|JoinsServeAfterShutdownTimeout)' -v`
  - Output: `=== RUN TestRunJoinsServeAfterShutdownTimeout`; `--- PASS`; `ok goim/internal/health`.
- Full verification: `go test ./...; go vet ./...; git diff --check; git status --short`
  - Output: all five command packages compiled; `internal/config`, `internal/health`, and `internal/observability` passed; `go vet` and `git diff --check` emitted no diagnostics.

### Commit

- `c4bae897fb349c21ed65b20a254ceaccdc2211a1` — `fix: join serve goroutine after shutdown error`

### Self-review

- `Run` now waits for `ListenAndServe` in both successful and failed shutdown paths. A shutdown timeout cannot reach command-level `log.Fatal` while the serving goroutine remains unjoined.
- The regression test exercises a real HTTP server with an active handler, rather than a mock, and verifies the specific timeout path.
