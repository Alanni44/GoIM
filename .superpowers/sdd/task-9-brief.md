## Task 9: Observability, limits, and graceful shutdown

Create observability metrics/health and Redis limiter packages; integrate all
commands and Gateway, Message, Push, Outbox services. `/metrics` and `/healthz`
must exist; health is 200 only if required probes pass. Implement
`limiter.Allow(ctx,userID) (bool,error)`.

Use failing metric/limit tests first. Instrument active connections; open/close;
accepted/rejected sends; transaction duration; outbox backlog; push success/fail;
slow disconnects; goroutines and heap. Use Redis atomic expiring counters for
per-user send limits. Shutdown sequence: reject new HTTP/WS, unregister Presence,
cancel loops, stop gRPC, wait goroutines, close pools. Verify focused and full
race tests. Commit `feat: add metrics limits and graceful shutdown`.
