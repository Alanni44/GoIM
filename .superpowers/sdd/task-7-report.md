# Task 7: Gateway SEND/ACK and Redis Presence report

## Implementation

- Added `internal/message/client.go`, which creates an insecure gRPC client for
  `im.v1.MessageService`.
- Added the Redis-backed Presence repository with the required `Set`, `Get`, and
  conditional `DeleteIfOwned` interface. Presence keys are
  `goim:presence:user:{userID}`. Conditional cleanup uses a Redis Lua compare
  and delete operation, so an older WebSocket cannot remove a newer route.
- Added a Presence heartbeat that refreshes the route every one-third of its
  configured TTL while the WebSocket context is live.
- Extended Gateway handler options with Message client, RPC deadline, Presence
  repository, Gateway ID, and Presence TTL. Authenticated connections register
  Presence only after authentication, begin heartbeat renewal, and conditionally
  clean it up on disconnect.
- Added SEND handling: Gateway calls `SendMessage` using the authenticated sender
  ID. A successful result produces an `ACK` containing client message ID,
  message ID, and sequence. Message RPC errors and deadlines produce a retryable
  `ERROR`; no ACK is written.
- Wired `cmd/gateway` to the Message gRPC client and Redis Presence repository.
  It requires `GOIM_JWT_SECRET`; Redis address defaults to `127.0.0.1:6379` and
  can be set with `GOIM_REDIS_ADDR`.

## Tests

TDD red phase was recorded first with:

`go test ./internal/gateway ./internal/presence -run 'Test(SendFrame|Presence)' -v`

The tests failed because the new Handler options/ACK frame fields and Presence
repository did not yet exist.

After implementation, the same focused command passed:

- Gateway: SEND-to-ACK and retryable Message-service failure tests passed.
- Presence: stale-owner cleanup and one-third-TTL renewal tests passed.

`go test ./...` passed (exit 0).

## Concerns

- Required race verification could not run in this Windows environment. With the
  default environment, Go reported that `-race` requires CGO. Retrying with
  `CGO_ENABLED=1` failed because `gcc` is not installed/on `PATH`. No Docker or
  real Redis service was used for tests; Presence repository unit tests use the
  in-memory Store implementation.

## Review fixes

- Split Gateway and Message gRPC configuration. `message.grpc_addr` is now a
  required configuration value, Gateway dials that address, and the sample
  configuration uses the distinct Message endpoint `:9091`.
- `cmd/message` now opens the configured Message gRPC listener, registers
  `MessageService`, and serves it with the durable MySQL message repository.
  It requires `GOIM_MYSQL_DSN`; Gateway continues to require
  `GOIM_JWT_SECRET`.
- Made local connection removal and the "last local connection" decision
  atomic in `gateway.Manager`. Presence cleanup runs only when the final local
  WebSocket for the user has been removed, while Redis ownership checking still
  guards against a newer Gateway route.

## Review regression tests

- `TestHandlerDeletesPresenceAfterLastLocalConnectionCloses` verifies that the
  first of two same-user connections does not delete Presence and that the last
  connection does.
- `TestLoadRejectsMissingMessageGRPCAddress` verifies the distinct Message
  endpoint is required.

## Final review fix

- Delivery-driven slow-consumer eviction now invokes a per-connection removal
  lifecycle hook while the Manager's user shard remains locked. The Presence
  lifecycle waits until initial registration has completed, then deletes only
  when that removal was the final local connection. Holding the user lock
  through final cleanup prevents a new local session from registering between
  the last removal and its conditional Redis deletion.
- `TestSlowConsumerEvictionCleansPresenceAfterFinalConnection` fills a final
  connection's outbound queue, triggers `Manager.Deliver` eviction, and
  verifies `DeleteIfOwned` is called. The existing two-connection regression
  continues to verify that non-final removals preserve Presence.

## Final cleanup scheduling fix

- Removed Presence cleanup from the Manager shard critical section. Each user
  now has a lifecycle gate. Final removal transfers that gate to an asynchronous
  cleanup callback; new local registrations acquire the same gate and therefore
  cannot publish a newer route before the old final connection's conditional
  delete completes. This preserves the route ordering without making `Deliver`
  wait for Redis.
- `TestSlowConsumerCleanupDoesNotBlockDeliver` uses a blocking final-cleanup
  callback and verifies `Manager.Deliver` returns before that callback is
  released. Existing final slow-consumer cleanup and multi-connection tests
  remain green.

## Gate reclamation fix

- Per-user lifecycle gates are now identity-bearing generations rather than
  permanently retained channels. When final cleanup completes, the matching
  generation is removed only if it still has no local connections. Waiters that
  held the retired generation release it and retry against the current gate,
  preserving reconnect ordering while allowing the old entry to be reclaimed.
- `TestManagerReclaimsGateAfterFinalCleanup` verifies that the final lifecycle
  callback completes and the user gate is removed. The non-blocking slow cleanup
  and multi-connection regressions continue to pass.

## Stale-unregister gate fix

- Unregistration now performs a lookup-only lifecycle-gate acquisition. A
  stale handler defer that runs after final cleanup cannot allocate a new empty
  gate for an already absent connection.
- `TestStaleUnregisterDoesNotRecreateReclaimedGate` finalizes cleanup, performs
  a second stale unregister, and verifies no gate entry is recreated.
