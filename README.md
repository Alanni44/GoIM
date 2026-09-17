# GoIM

GoIM is a Go-based instant-messaging prototype with HTTP account and conversation
APIs, authenticated WebSocket gateways, gRPC message persistence/delivery, Redis
presence, and an outbox-to-Kafka push path.

See [architecture.md](docs/architecture.md) for component boundaries and
[protocol.md](docs/protocol.md) for every public HTTP, WebSocket, and gRPC field.

## Local checks

```powershell
make test
make vet
make test-integration
make load ARGS='-h'
make fault-test
```

`test-integration` compiles the two-gateway acceptance test and skips it unless
`GOIM_API_URL`, `GOIM_GATEWAY_1_WS`, and `GOIM_GATEWAY_2_WS` are supplied. The
harness registers two test accounts, logs in, and creates its conversation.
It does not start Docker. `load` is a client-only tool; pass `-url`, `-token`,
and `-conversation` (and optionally recipient arguments) after an environment is
ready. `fault-test` exits safely until `GOIM_ALLOW_FAULT_TEST=1` is explicitly
set; it stops and restarts gateway-2 and pauses Kafka in the selected disposable
Compose project. Both `GOIM_FAULT_SEND_COMMAND` and `GOIM_FAULT_ASSERT_COMMAND`
are required: the producer must verify it created persisted messages during the
pause, and the assertion must verify their recovery and ordered sync. Both must
exit nonzero or throw on failure. Kafka is unpaused even if the producer fails.

When recipient arguments are supplied, `load` waits for an application PONG
before starting senders, then drains every acknowledged message ID's delivery
for up to `-timeout` after sending finishes. It closes and joins recipient
workers before printing final measurements. Missing acknowledgements, recipient
setup failures, or incomplete delivery drains produce a nonzero exit status.

## Integration prerequisites

Docker runtime validation is deliberately not performed by this repository task.
The `integration` Compose profile supplies two gateways with distinct advertised
addresses (`gateway-1:9090`, `gateway-2:9090`) and host WebSocket ports 8081/8082.
The profile runs migrations in order and wires the API's auth and conversation
services to MySQL, including login and history. Gateway SYNC streams up to 100
authorized messages after the requested sequence. Use a fresh disposable Compose
database for first startup: the migration job is not an idempotent migration runner.
Kafka advertises `kafka:19092` internally and `localhost:9092` to host clients;
gateway gRPC host ports are 9090/9091, avoiding Kafka's host port.

When those prerequisites are available, start the profile explicitly:

```powershell
docker compose -f deploy/docker-compose.yml --profile integration up --build
```

Then set `GOIM_API_URL`, `GOIM_GATEWAY_1_WS`, and `GOIM_GATEWAY_2_WS`, and run
`make test-integration`. This document makes no claim that the external Docker
demonstration has been run or succeeded.
