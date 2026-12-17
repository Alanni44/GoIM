# Task 5 — Gateway connection manager and WebSocket protocol

## Status

Completed and committed as `5217b45 feat: add sharded WebSocket gateway` in worktree `D:\GoLand 2025.2.4\GoIM\.worktrees\complete-loop`.

## Delivered scope

- Added a 64-shard in-memory `gateway.Manager`, keyed by user ID and connection ID, with `Register`, `Unregister`, and non-blocking `Deliver`.
- Added `gateway.Connection` with a bounded outbound queue, exactly one read loop and one write loop, joined shutdown, activity tracking, and isolated slow-consumer teardown using close code `4008`.
- Added a `gateway_slow_consumer_disconnects_total` atomic counter surface; Prometheus collector registration remains intentionally deferred to Task 9.
- Added deterministic `HeartbeatMonitor.Check`, using an injected `Clock` rather than sleeps in the heartbeat test.
- Added authenticated WebSocket upgrade handler using Task 3's `auth.TokenVerifier` and bearer-token numeric user principal.
- Added JSON frame contracts and validation for `SEND`, `PING`, and `SYNC`; unknown types, malformed frames, invalid required fields, unknown JSON fields, trailing values, and oversized `SEND` content are rejected.
- Added handler behavior for authenticated delivery and `PING`/`PONG`; durable SEND processing, ACKs, Message Service calls, Presence, and Push routing are intentionally not included.

## Concurrency safeguards

- Slow queues cause `Connection` to become closed immediately and launch its bounded wire-close separately, so `Manager.Deliver` never waits for a congested socket's close-control write.
- `Connection.Run` joins the reader, writer, and close owner before returning.
- `Manager.Deliver` conditionally removes only the exact connection pointer from its shard. A stale delivery snapshot cannot unregister a replacement connection that reuses an ID.
- Reviewed before commit; the initial review identified both of the preceding issues and the follow-up review approved the fixes.

## Verification

All commands ran from `D:\GoLand 2025.2.4\GoIM\.worktrees\complete-loop` after the final concurrency changes:

```text
go test ./...                                      PASS
go vet ./...                                       PASS
go test -race ./internal/gateway ./internal/transport/ws -v  PASS
go test -race ./...                                PASS
go test -bench=BenchmarkManagerDeliver -benchmem ./internal/gateway  PASS
```

Final benchmark result:

```text
BenchmarkManagerDeliver-16  15405511  77.82 ns/op  8 B/op  1 allocs/op
```

Race tests required the project-provided MSYS2 GCC environment plus a short ASCII `TMP`/`TEMP` directory inside the worktree. The default user-profile temporary path caused the assembler to fail on its Unicode path; the test suite itself passed with the configured environment.

## Deferred intentionally

- Durable Message Service / Task 6 and synchronous SEND-to-ACK integration / Task 7.
- Redis Presence, remote Gateway delivery, and Prometheus collector registration.

## P1 follow-up — connection lifecycle and stale cleanup

Completed and committed as `e0a69db fix: serialize gateway connection lifecycle`.

- `Connection.Run` is now one-shot: its first invocation owns the reader/writer lifecycle and Context. Concurrent and subsequent callers wait for that lifecycle to finish; they never create another reader or writer.
- Added a race-oriented test that releases 16 concurrent repeat callers while the original lifecycle is active and proves the wire observes exactly one reader and one writer.
- Added `Manager.UnregisterConnection(userID, conn)`, which removes only the exact registered pointer. The WebSocket handler now defers this pointer-bound cleanup rather than ID-only `Unregister`.
- The stale-replacement regression now exercises the exported lifecycle cleanup API and verifies an old connection cannot unregister its replacement when IDs are reused.
- Slow-consumer behavior remains unchanged and is included in focused verification.

Verification after the follow-up commit:

```text
go test ./internal/gateway -run 'Test(ConnectionRunConcurrentCallsShareOneLifecycle|StaleDeliveryDoesNotUnregisterReplacementConnection|HandlerAuthenticatesUpgradeAndDeliversMessage|DeliverDisconnectsOnlySlowConsumerWithoutBlocking)' -v  PASS
go test -race ./internal/gateway ./internal/transport/ws -v  PASS
go test ./...  PASS
go vet ./...  PASS
go test -race ./...  PASS
```

## P2 follow-up — stale-safe unregister API

Completed and committed as `28488eb fix: remove stale gateway unregister API`.

- Removed `Manager.Unregister(userID, connID)`. Its ID-only signature could remove a replacement connection after ID reuse and is no longer part of the public API.
- `Manager.UnregisterConnection(userID, conn)` is the sole public lifecycle cleanup operation. It pointer-compares the currently registered instance under the owning shard lock.
- Updated the post-unregister delivery test and renamed the replacement regression to `TestPublicLifecycleUnregisterDoesNotRemoveReplacementConnection`; it proves the only public lifecycle cleanup API cannot delete a replacement with the same ID.
- The handler already uses the safe instance-bound operation. Slow-consumer behavior is unchanged.

Verification after the P2 follow-up:

```text
go test ./internal/gateway -run 'Test(DeliverAfterUnregisterReturnsNotConnected|PublicLifecycleUnregisterDoesNotRemoveReplacementConnection|ConnectionRunConcurrentCallsShareOneLifecycle|DeliverDisconnectsOnlySlowConsumerWithoutBlocking)' -v  PASS
go test -race ./internal/gateway ./internal/transport/ws -v  PASS
go test ./...  PASS
go vet ./...  PASS
go test -race ./...  PASS
```
