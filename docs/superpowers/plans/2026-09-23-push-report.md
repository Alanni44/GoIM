# Push failure isolation report — 2026-09-23

Implemented Task 5 in `internal/push/consumer.go`, `internal/push/service.go`, push tests, `cmd/push/main.go`, and `docs/push-recovery.md`. Existing RPC security credentials and mTLS dialer wiring are preserved.

- Consumers validate events and archive poison records, attempt failed recipients at most three times, and continue healthy recipients after errors.
- Successful recipients are not retried within a processing cycle. Route lookup and delivery share the configured recipient deadline.
- Kafka DLQ preserves original bytes, source topic/partition/offset and error. Production uses synchronous RequireAll acknowledgements and 10-second read/write timeouts.
- Failed archival retries independently without source commit or renewed delivery; absent sinks fail closed. Successful processing/archive transitions to an independent commit retry phase.
- Shutdown cancels waits and operation contexts. Recovery documentation specifies defaults, configuration, replay procedure and duplicate-delivery semantics.

Test-first evidence: the initial behavioral regression run failed because commit retry caused two deliveries instead of one, and recipient failure prevented the next recipient from being attempted. New DLQ contract tests initially failed compilation because the optional sink API did not exist. After implementation all tests passed. Existing deliberately incomplete consumer fixtures were updated with required sender, sequence and content fields.

Validation (workspace GOCACHE):

- `go test ./internal/push ./cmd/push` — passed.
- `go vet ./internal/push ./cmd/push` — passed.

No Docker, broker-backed checks, deployments or commits were performed. Kafka replication/minimum ISR policy and operational DLQ topic provisioning remain deployment prerequisites. At-least-once duplicates across crashes and operator replay remain intentional and require message ID deduplication.

- Race verification: `go test -race ./internal/push` passed after setting GOTMPDIR/TEMP/TMP to workspace .gotmp. The initial attempt hit a Windows C compiler temporary-path encoding issue under the non-ASCII user profile; the ASCII workspace temporary path resolved it.
