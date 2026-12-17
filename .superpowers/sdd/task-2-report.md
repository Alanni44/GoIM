# Task 2 Report: Contracts, migrations, and SQL transaction primitives

## Scope

Implemented Task 2 only in `D:\GoLand 2025.2.4\GoIM\.worktrees\complete-loop`. No Task 1 behavior or Task 3 files were changed.

## Changed files

- `api/proto/im/v1/message.proto`
- `api/proto/im/v1/message.pb.go` (generated)
- `api/proto/im/v1/message_grpc.pb.go` (generated)
- `buf.gen.yaml`
- `Makefile`
- `.gitignore`
- `go.mod`, `go.sum`
- `migrations/000001_initial.up.sql`
- `migrations/000001_initial.down.sql`
- `internal/repository/mysql/db.go`
- `internal/repository/mysql/conversation.go`
- `internal/repository/mysql/conversation_test.go`

## Implementation notes

- Added Message and Gateway Delivery gRPC services, with the exact requested `SendMessageRequest` and `SendMessageResponse` fields. `DeliverMessageRequest` contains the durable message fields needed for targeted delivery.
- Added the initial MySQL schema: users, conversations, conversation members, messages, deduplications, receipts, and outbox events. Messages and deduplications enforce the required composite uniqueness constraints.
- `ConversationRepository.NextSequence` locks the conversation row with `SELECT max_sequence ... FOR UPDATE`, updates `max_sequence` in the same caller-owned transaction, and returns the reserved sequence.
- The integration test applies the up/down migration to the explicit `GOIM_TEST_MYSQL_DSN` database, creates one conversation, and verifies committed sequence allocation of 1 then 2. It intentionally skips unless that variable names a dedicated MySQL test database.

## TDD evidence

### Red

Command:

```text
go test ./internal/repository/mysql -run TestNextSequenceIsMonotonic -v
```

Output (after allowing the shared Go build cache):

```text
# goim/internal/repository/mysql [goim/internal/repository/mysql.test]
internal\repository\mysql\conversation_test.go:24:10: undefined: NewConversationRepository
FAIL goim/internal/repository/mysql [build failed]
FAIL
```

This was the expected missing-repository failure before production repository code existed.

### Green

Command:

```text
go test ./internal/repository/mysql -run TestNextSequenceIsMonotonic -v
```

Output:

```text
=== RUN   TestNextSequenceIsMonotonic
    conversation_test.go:15: set GOIM_TEST_MYSQL_DSN to run against a dedicated MySQL test database
--- SKIP: TestNextSequenceIsMonotonic (0.00s)
PASS
ok      goim/internal/repository/mysql 0.957s
```

The package is green and the test will execute against real MySQL when a dedicated DSN is supplied; this host has neither Docker nor a configured MySQL DSN, so the transaction assertions did not execute locally.

## Generation and verification

- `go fmt ./...`, `go mod tidy`, and `git diff --check`: completed successfully after granting access to the shared Go cache.
- `go test ./...`: passed. The generated `goim/api/proto/im/v1` package compiled successfully.
- `go vet ./...`: passed.
- `go test -race ./...`: could not run. Default `CGO_ENABLED=0`; retrying with `CGO_ENABLED=1` failed with `cgo: C compiler "gcc" not found`.
- `make proto`: could not run because `make` is not installed on the host. The target was nevertheless implemented and its equivalent generator commands were run successfully: the exact pinned Go generators produced `message.pb.go` and `message_grpc.pb.go` via `protoc`.
- The project Go 1.26 auto toolchain could not build code-generation plugins because it rejected standard packages `go/printer` and `go/types`. The Make target therefore uses the installed Go 1.25.4 toolchain in `GOTOOLCHAIN=local` version-pinned `go install` commands exclusively for generator binaries; normal project compilation remains on Go 1.26.
- Docker is not installed, so neither `docker compose` nor a real MySQL test container could be started.

## Commit

```text
425909b feat: add IM contracts and durable schema
```

## Self-review

- Confirmed the commit contains only Task 2 contracts, schema, repository, dependency, and generation-target changes.
- Confirmed every required table is in the up migration and the down migration drops them in foreign-key-safe reverse order.
- Confirmed `NextSequence` issues the required locking read before its update and never creates or commits a transaction itself.
- Confirmed generated service interfaces compile with the requested gRPC and Protobuf dependencies.

## Blockers and concerns

- An actual MySQL execution remains required in an environment with `GOIM_TEST_MYSQL_DSN` set to a disposable database or with Docker available. The test intentionally resets that schema and must not target shared development data.
- Race verification requires a C compiler on this Windows host.
- Re-run `make proto` in an environment that has GNU Make installed; the committed generated output was produced successfully using the same target recipe's pinned tools and protoc flags.

## P1 portability fix (2026-09-08)

Commit:

```text
44cba53 fix: make proto generation portable
```

### Changes

- Replaced the local `protoc`/plugin-install recipe with the one canonical `make proto` command: `go run github.com/bufbuild/buf/cmd/buf@v1.57.2 generate`.
- Added `buf.yaml` as the Buf v2 workspace configuration for `api/proto`.
- Converted `buf.gen.yaml` to Buf v2 and pinned the remote generators to `buf.build/protocolbuffers/go:v1.36.9` and `buf.build/grpc/go:v1.5.1`.
- Removed `D:/protoc/include`, `.exe` plugin names, the ignored `.tools` directory, and all POSIX-shell setup/install commands.
- Regenerated both Go contract files with Buf. Their generator provenance now uses Buf's portable `protoc (unknown)` marker rather than the host-specific protoc version.
- The generator now runs with the project Go command (Go 1.26), rather than selecting a different toolchain through `GOTOOLCHAIN=local`.

### Verification output

Focused target, using the installed GNU Make on Windows:

```text
go run github.com/bufbuild/buf/cmd/buf@v1.57.2 generate
```

Focused repository test:

```text
=== RUN   TestNextSequenceIsMonotonic
    conversation_test.go:15: set GOIM_TEST_MYSQL_DSN to run against a dedicated MySQL test database
--- SKIP: TestNextSequenceIsMonotonic (0.00s)
PASS
ok   goim/internal/repository/mysql (cached)
```

`go test ./...` passed. `go test -race ./...` passed after using the installed MSYS2 UCRT GCC with an ASCII `GOTMPDIR`, `TEMP`, and `TMP`; this is required on the current host because its profile path contains non-ASCII characters that MSYS2 GCC cannot encode. `go vet ./...` and `git diff --check` passed.

Docker remains intentionally unavailable, so the real MySQL assertions still require `GOIM_TEST_MYSQL_DSN` pointing to a disposable database.
