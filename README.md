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
the required `GOIM_*` endpoint, token, and conversation variables are supplied.
It does not start Docker. `load` is a client-only tool; pass `-url`, `-token`,
and `-conversation` (and optionally recipient arguments) after an environment is
ready. `fault-test` exits safely until `GOIM_ALLOW_FAULT_TEST=1` is explicitly
set; it is destructive to the selected disposable Compose project.

## Integration prerequisites

Docker runtime validation is deliberately not performed by this repository task.
The `integration` Compose profile supplies two gateways with distinct advertised
addresses (`gateway-1:9090`, `gateway-2:9090`) and host WebSocket ports 8081/8082.
Before attempting it, provide a disposable Docker host, apply `migrations/*.up.sql`,
and ensure an API process actually wires auth and conversation services to MySQL.
The current `cmd/api` only serves health, so it cannot mint the tokens or history
endpoint required by the acceptance harness without that application wiring.

When those prerequisites are available, start the profile explicitly:

```powershell
docker compose -f deploy/docker-compose.yml --profile integration up --build
```

Then set `GOIM_GATEWAY_1_WS`, `GOIM_GATEWAY_2_WS`, `GOIM_SENDER_TOKEN`,
`GOIM_RECIPIENT_TOKEN`, `GOIM_HISTORY_URL`, and `GOIM_CONVERSATION_ID`, and run
`make test-integration`. This document makes no claim that the external Docker
demonstration has been run or succeeded.
