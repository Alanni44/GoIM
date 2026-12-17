## Task 10: Complete integration, load, fault demonstrations, and documentation

Create integration tests, `scripts/load.go`, `scripts/fault-test.ps1`, architecture
and protocol docs, README; update Compose and Makefile. Provide `make
test-integration`, `make load`, and `make fault-test`.

Write end-to-end two-Gateway acceptance test before harness: sender receives ACK,
recipient receives MESSAGE, offline recipient later syncs ordered sequences. Build
deterministic MySQL/Redis/Kafka environment using Compose profile or Testcontainers,
with two distinct Gateway IDs/addresses. Load tool reports attempted sends, ACK
latency percentiles, received count, duplicate count, memory. Fault script stops a
Gateway, waits Presence TTL, restarts, pauses/resumes Kafka while messages are
created, and asserts sync complete. Docs must cover all HTTP/WS/gRPC fields and
guarantees/non-guarantees. Do not claim external Docker integration succeeded unless
it actually runs. Commit `docs: add GoIM complete loop demonstrations`.
