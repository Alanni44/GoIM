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
Kafka advertises `kafka:19092` internally and `localhost:9092` to host clients.
Gateway gRPC ports are private and require mutual TLS. The integration profile
initializes both the message and dead-letter Kafka topics before starting workers.

When those prerequisites are available, start the profile explicitly:

```powershell
$env:GOIM_RPC_CERT_DIR = Join-Path $env:TEMP ('goim-rpc-' + [guid]::NewGuid().ToString('N'))
go run ./scripts/gen-rpc-certs -out $env:GOIM_RPC_CERT_DIR
docker compose -f deploy/docker-compose.yml --profile integration up --build
```

Then set `GOIM_API_URL`, `GOIM_GATEWAY_1_WS`, and `GOIM_GATEWAY_2_WS`, and run
`make test-integration`. This document makes no claim that the external Docker
demonstration has been run or succeeded.

Existing installations must apply `migrations/000005_group_admission.up.sql`
once before deploying the updated API/Gateway code. Do not replay the initial
migrations against an existing database. Migration 000005 preserves existing
members' history access and applies post-join visibility to new admissions.
The 101st group member onward requires invitation acceptance. The API now uses
Redis for authentication/group mutation limits; internal service credentials
are mandatory. See [protocol](docs/protocol.md),
[RPC security](docs/rpc-security.md), and [push recovery](docs/push-recovery.md)
for request formats, limits and setup.

## Web client

The web client provides registration and login, direct and group conversations,
message history and live delivery, and group invitations. Conversations are
listed by the API for the signed-in member. The local web service keeps the JWT
in an HttpOnly, same-site cookie and proxies API and WebSocket requests; the
browser never needs to place a token in a WebSocket URL.

Start the disposable integration stack and web client with Docker Compose.
The override uses host ports 13306 and 16379 for MySQL and Redis so it can run
alongside services on the usual ports. Generate the development certificates
in a new directory outside the repository (they expire after 30 days):

```powershell
$certDirName = 'goim-rpc-' + [guid]::NewGuid().ToString('N')
$env:GOIM_RPC_CERT_DIR = Join-Path $env:TEMP $certDirName
docker run --rm -v "${PWD}:/src:ro" -v "${env:TEMP}:/out" -w /src golang:1.26 go run ./scripts/gen-rpc-certs -out "/out/$certDirName"
docker compose -f deploy/docker-compose.yml -f deploy/docker-compose.web.yml --profile integration up -d --build
```

Open http://localhost:3000. Register two users and use their displayed user IDs
to start a direct conversation. Keep `GOIM_RPC_CERT_DIR` set to the same path
for later Compose commands. To stop the stack, run:

```powershell
docker compose -f deploy/docker-compose.yml -f deploy/docker-compose.web.yml --profile integration stop
```

The integration stack is for local development: its credentials and JWT secret
are fixed, its database has no named persistent volume, and its initial migration
job assumes a fresh database. It is not a production deployment. In particular,
configure TLS at the web service before making it available beyond localhost.
