# Final whole-branch review hardening

Commit: `6d2e38b` (`fix: harden gateway lifecycle and ordered message delivery`).
Worktree: `D:\GoLand 2025.2.4\GoIM\.worktrees\complete-loop`.

## Follow-up final review

Commit `d139702` (`fix: recover expired routes and bound public request lifecycles`) addresses three additional findings:

- Presence renewal now returns `ErrRouteLost` when Redis PEXPIRE reports no owned route (and equivalently in MemoryStore). Missing, replaced, or failed renewal closes the affected gateway sockets with close code 1001 and reconnect guidance. It does not recreate or steal a route during renewal. An expiry regression establishes expiry -> socket closure -> reconnect -> fresh route and working PONG; another test preserves replacement ownership.
- The load runner establishes its recipient and waits for application PONG before scheduling SENDs. It records acknowledged message IDs, waits for those IDs' asynchronous delivery for up to the configured timeout after sending, then closes and joins both recipient reader and heartbeat workers before returning to print statistics. A recipient heartbeat keeps long-running load connections active. Handshake and sender write/ACK waits are bounded. Missing ACKs, recipient setup errors, and incomplete drains return an error/nonzero CLI status. Local WebSocket-server tests cover delayed delivery, readiness ordering, timeout cleanup, and recipient setup failure preventing sends.
- Registration/login JSON request bodies are capped at 16 KiB with `http.MaxBytesReader`; a second decode validates end-of-body, so trailing data and chunked transfer cannot bypass the cap. Oversized bodies return 413. API server timeout defaults are ReadHeader=5s, Read=10s, Write=15s, Idle=60s. Tests cover oversized fixed-length/chunked bodies, trailing whitespace beyond the cap, existing valid auth flows, and bounded server timeout settings.

Fresh follow-up verification, after the final code changes and formatting:

```text
go test ./... -count=1          PASS
go test -race ./... -count=1    PASS (no race reports)
go vet ./...                   PASS
git diff --check               PASS
```

These commands used the same Go 1.26.0 / D: GCC and workspace temp/cache environment documented below. No Docker execution or new external integration run was performed. Actual Redis Lua/restart behavior and live cross-service load remain external checks; the new recovery and load lifecycle tests use in-process memory stores and WebSocket servers. The deliberate recovery policy disconnects sockets even on a transient renewal error, allowing clients to reconnect rather than remaining silently unroutable.

## Findings addressed

1. Compose host-port collision: gateway-2 gRPC now maps to 9091; Kafka retains 9092.
2. Kafka internal discovery: explicit INTERNAL/EXTERNAL/CONTROLLER listeners; container clients use and receive `kafka:19092`, host clients receive `localhost:9092`.
3. WebSocket allocation bound: Gorilla read limit is installed immediately after upgrade, before reading. It covers whole fragmented messages and bounds all JSON fields, separately from the decoded-content limit.
4. MySQL deadlocks: retry the entire rolled-back SEND transaction on errors 1213/1205, at most four attempts with bounded context-aware exponential delay. Other errors remain errors. Existing deduplication handles a competing committed send.
5. Presence ownership: Redis atomic GET/PEXPIRE renewal and equivalent memory-store behavior never overwrite a newer gateway's route or recreate an expired route.
6. Kafka key partitioning: producer configures Hash before the writer is used.
7. Outbox per-conversation order: claim only each key's oldest unpublished row, including when another publisher has locked its predecessor. Added migration 000004 indexing the lookup; Compose and MySQL test schema setup include it.
8. SYNC backpressure: historical frames wait for bounded queue capacity under the request deadline; live Push retains its nonblocking slow-consumer behavior.
9. Gateway shutdown: lifecycle drain waits for reader/writer completion, close completion, handler/presence lifetime, and cleanup. Closing cancels in-flight frame work. Asynchronous closes preserve the drain deadline.
10. Shared heartbeat: one scanner per active handler replaces per-connection idle/presence ticker workers, checks connections, and renews once per local user. Final session stops and joins its scanner.
11. Load uniqueness: a cryptographically random run ID namespaces every SEND deduplication key.
12. Fault-script reliability: a producer verification command is mandatory before any fault starts; Kafka unpause runs in finally if production throws or fails. Recovery assertion runs only after successful production. Tests substitute a PowerShell Docker function, never a Docker executable.
13. README contradictions: prerequisites now reflect implemented API auth/history, gateway SYNC, endpoint-only acceptance setup, migration behavior, actual ports/listeners, and required fault-test command contracts.

## Fresh verification

All final commands completed successfully:

```text
go test ./... -count=1                  PASS
go test -race ./... -count=1            PASS (no race reports)
go vet ./...                           PASS
git diff --check                       PASS
go test -tags=integration ./integration -count=1 -v
                                       PASS; acceptance test explicitly SKIPPED
go test ./internal/repository/mysql -run 'TestOutboxClaimsOnlyOldestUnpublishedEventPerConversation|TestMessageRepositoryConcurrentDuplicateSendPersistsOnce' -count=1 -v
                                       PASS; both MySQL tests explicitly SKIPPED
```

Toolchain: `go version go1.26.0 windows/amd64`; race compiler `D:\DevTools\msys64\ucrt64\bin\gcc.exe`, `CGO_ENABLED=1`; D: MSYS2 ucrt64/usr directories prepended to PATH. `GOCACHE=D:\GoLand 2025.2.4\GoIM\.gocache`; TEMP/TMP point to `D:\GoLand 2025.2.4\GoIM\.tmp`. The original D:\DevTools\msys64\tmp location was denied by the sandbox, so the workspace temp directory was used. Formatting and committing were approved with scoped escalation after gofmt's temporary sibling writes were denied in the sandbox.

Before implementation, regressions reproduced unrestricted wire reads, full-queue SYNC disconnection, premature shutdown, one idle monitor worker per socket (192 extra goroutines for 48 sockets), stale gateway heartbeat takeover, absent Kafka key balancer, missing fault-production validation, and Kafka remaining paused after producer failure. Retry/run-ID tests initially lacked their new APIs, then passed after implementation. The final wire-limit test accepts a 1009 close or immediate non-timeout network rejection because Windows may reset a connection with unread oversized payload bytes; the original implementation timed out.

## Remaining external constraints

- No Docker command, daemon, container startup, container fault, or runtime Compose validation was run, preserving the user's instruction.
- `GOIM_TEST_MYSQL_DSN` was absent. Actual InnoDB contention/retry and concurrent publisher SQL locking behavior need the supplied tests against a dedicated test database; unit tests establish retry policy, not live MySQL behavior.
- `GOIM_API_URL`, `GOIM_GATEWAY_1_WS`, and `GOIM_GATEWAY_2_WS` were absent, so the real two-gateway acceptance test was compiled and skipped.
- Kafka metadata reachability/partition delivery, Redis Lua execution, migration execution, end-to-end delivery, live load, and live fault recovery remain unexecuted external checks. Compose was checked by a YAML-based local regression test.
- The outbox still polls every 200 ms and now claims one head row per conversation per batch. Throughput under hot-conversation load and large-population scanner timing are not established by these tests and require external measurement.
- The fault harness delegates proof of persisted message production and recovery to caller-provided commands; these commands must throw or return nonzero on failed assertions. The harness now refuses a missing producer and reliably restores Kafka after producer failure.
