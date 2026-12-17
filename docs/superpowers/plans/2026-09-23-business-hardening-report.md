# Business hardening verification

## Delivered

All six audited findings are addressed: internal RPC mutual TLS and caller roles;
shared source/account authentication limits and bounded password concurrency;
bounded group bodies, size and mutation rates; finite push processing retries and
durable failure archival; request-aware message deduplication; and permanent
error classification with storage-compatible input validation.

New admissions only see messages after their actual admission sequence, through
both HTTP and WebSocket SYNC. The 101st member onward requires recipient consent,
including creation of a large group. Invitations can be listed, accepted and
declined, and grant no membership before acceptance. Conversation row locking
serializes admission with sending. Maximum group members plus pending invitations
is 1000; old members retain history visibility when migration 000005 is applied.

Review also caught and repaired SQL-collation aliases bypassing per-account
limits (existing accounts now use durable user IDs), and legitimate solo-group
events being incorrectly classified as poison records.

## Verification performed

- `go test ./...` passed, with `GOIM_TEST_MYSQL_DSN` pointed exclusively at a newly
  initialized MySQL 8.0.44 instance on loopback port 23316. Database tests executed
  rather than skipped. Tests cover concurrent admission, concurrent send/join
  visibility and recipient snapshots, invitation ownership/repetition/decline,
  large group creation, changed-body/conversation duplicates, and actual HTTP and
  WebSocket history filtering.
- `go vet ./...` passed.
- `go test -race ./...` passed, including the same isolated MySQL tests. Windows
  temporary compiler files used workspace `.gotmp` to avoid user-profile encoding
  issues; Go build cache used workspace `.gocache`.
- Compose configuration validation passed via the installed `docker-compose.exe`
  plugin, using a temporary empty Docker CLI configuration and placeholder
  certificate directory for configuration expansion only. No containers started.
- Migration 000005 rollback/reapply passed against the isolated test database,
  retaining membership rows and restoring legacy history boundary zero.
- `git diff --check` passed; changed/new Go files are gofmt-clean.
- Independent RPC review and final integrated business/security review passed
  with no blocking findings. Detailed component reports are adjacent to this file.

`go test -tags=integration ./integration -v` compiled and skipped the external
two-gateway acceptance test because `GOIM_API_URL` was not configured. No real
Kafka delivery/DLQ replay or full container deployment was performed. The local
MySQL process and its disposable data were shut down and cleaned up after checks.

## Operating the update

Apply migration `000005_group_admission.up.sql` once to an existing database before
deploying the new services. Configure API Redis and mandatory RPC certificate
paths. The integration Compose profile generates neither credentials nor a new
CA automatically: run the documented certificate generator first. It initializes
the default source and DLQ topics; production/custom topics require provisioning.

See `docs/protocol.md`, `docs/rpc-security.md` and `docs/push-recovery.md` for exact
API shapes, limits, environment variables and recovery semantics. Changes are
left in the working tree for review; no commit or deployment was performed.
