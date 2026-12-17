# Internal RPC security implementation report — 2026-09-23

## Delivered

- Added `internal/rpcsecurity` with mandatory CA/certificate/key environment configuration, TLS >= 1.2, mutually verified certificates, and exact URI SAN caller-role authorization. Unary and streaming RPCs both check role.
- Message server accepts only `spiffe://goim/gateway`; Gateway delivery accepts only `spiffe://goim/push`.
- Gateway→Message and Push→Gateway now use mTLS. Default clients cannot silently fall back to plaintext. Standard CA and hostname verification remains enabled.
- `message.DialMessageService(ctx, address, options ...grpc.DialOption)` accepts explicit options for isolated tests. `push.GRPCDialer` has an optional `Credentials credentials.TransportCredentials` field; production Push constructs credentials at startup and the zero-value dialer loads mandatory environment configuration.
- Removed both public Gateway gRPC port mappings from Compose. Each RPC service mounts only the shared CA and its own service identity read-only.
- Added `scripts/gen-rpc-certs`: pure-Go random development CA and four service identities, 30-day validity, role URI SANs, Compose DNS names and loopback SANs, existing-directory overwrite refusal. CA signing key is not persisted. Generated material is directed outside the repository; no private keys checked in.
- Added `docs/rpc-security.md` with configuration, PowerShell/POSIX development commands, role policy, and rotation behavior.

## Test evidence

Tests were authored and run before the security implementation; the initial new-package test run failed because the Config/LoadEnvironment API did not exist. Compose regression test was run before Compose edits and failed on missing credential variables/mounts and exposed RPC ports.

With GOCACHE set to the workspace `.gocache`, the following completed successfully:

```
go test ./internal/rpcsecurity ./internal/message ./internal/push ./cmd/message ./cmd/gateway ./cmd/push ./deploy ./scripts/gen-rpc-certs
go vet ./internal/rpcsecurity ./internal/message ./internal/push ./cmd/message ./cmd/gateway ./cmd/push ./deploy ./scripts/gen-rpc-certs
```

Security tests establish real local gRPC TLS connections and cover allowed gateway, allowed push, wrong caller roles, plaintext, missing client certificate, unrelated CA, wrong server hostname, and missing configuration. Generator tests verify both client/server EKUs against the generated CA, service DNS names, exact roles, overwrite refusal, and absence of saved CA key.

## Boundaries and follow-up integration

No Docker command or deployment executed. No MySQL/Kafka external integration was required for this bounded task. Full repository test/vet is left to the integrating agent after concurrent edits finish.

Compose requires GOIM_RPC_CERT_DIR before interpolation, including commands without the integration profile. Certificates must be regenerated together at development expiry. Production issuance/rotation is an operational secret-management concern; files load at startup and require restart after rotation. The CA must only issue each role URI to its corresponding service.

Shared edits in `cmd/push/main.go` and `internal/push/service.go` are limited to transport credentials/imports/startup wiring. Root may now add migration 000005 to Compose. No unrelated workspace files removed; no commits made.
