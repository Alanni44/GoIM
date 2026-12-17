# Task 10 report: complete-loop demonstrations

## Delivered

- `integration/complete_loop_test.go`: opt-in, two-gateway acceptance harness.
  It asserts sender ACK, recipient MESSAGE delivery, then ordered history for an
  offline recipient. It skips without explicit `GOIM_*` environment values.
- `scripts/load.go`: configurable WebSocket load client reporting attempted sends,
  ACK p50/p95/p99, received count, duplicate count, and heap allocation.
- `scripts/fault-test.ps1`: guarded fault demonstration that stops/restarts
  `gateway-2`, waits for presence expiry, pauses/resumes Kafka, and runs a caller
  supplied ordered-sync assertion. It exits safely unless `GOIM_ALLOW_FAULT_TEST=1`.
- Compose integration profile with deterministic migration ordering and separate
  gateway identities/ports. Make targets: `test-integration`, `load`, and
  `fault-test`.
- README plus architecture and protocol references, including public field lists,
  guarantees, and non-guarantees.

## Verification

Completed without invoking Docker runtime:

```text
go test ./...                         PASS
go vet ./...                          PASS
make test-integration                 PASS (acceptance harness skipped without GOIM_* environment)
make load ARGS=-h                     PASS (usage printed)
make fault-test                       PASS (safe disabled message printed)
git diff --check                      PASS (no whitespace errors)
```

## Constraints found

Docker integration execution was explicitly deferred and was not attempted.
The current `cmd/api` is health-only, so it does not yet wire the existing auth
and conversation HTTP router to MySQL. Consequently it cannot create the tokens
or history endpoint state needed for an actual external complete-loop run. The
Compose profile supplies MySQL/Redis/Kafka, migrations, Message/Outbox/Push, and
two gateways, but an application API wiring step remains a prerequisite. The
current gateway validates `SYNC` frames but does not implement WebSocket sync; the
acceptance test uses documented ordered HTTP history for offline synchronization.
