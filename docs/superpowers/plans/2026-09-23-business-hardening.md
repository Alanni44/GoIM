# Business Hardening Implementation Plan

> **For agentic workers:** Use subagent-driven-development for bounded independent tasks and test-driven-development for each regression. Changes remain in the current working tree for review.

**Goal:** Repair six audited defects and implement admission consent and post-join history visibility.

**Architecture:** Preserve existing services. Put admission decisions and history boundaries in transactional persistence, share error/validation contracts between transports, and authenticate service RPC connections.

**Tech Stack:** Go, Gin, gRPC, MySQL, Redis, Kafka.

## Global Constraints

- Consent begins at the 101st actual member; maximum group size is 1000.
- Pending invitations grant no access. History begins at actual admission.
- Existing members retain visibility. SQL migrations must support existing databases.
- No deployment, destructive reset of existing databases, unrelated changes, or commits of user scratch files. Tests use a newly initialized disposable database only.
- Run tests with GOCACHE inside the workspace. Report unavailable integration prerequisites.

## Task 1: Internal RPC identity

- [x] Add failing caller identity/role tests in a dedicated internal RPC security package.
- [x] Implement authenticated transport and wire Gateway→Message and Push→Gateway clients and servers.
- [x] Remove public RPC mappings, supply reproducible development credentials, and document required configuration.
- [x] Run covering tests and record outcome in docs/superpowers/plans/2026-09-23-rpc-report.md.

## Task 2: Admission and history (primary agent)

- [x] Add migration for member history boundaries and pending invitations.
- [x] Test admission policy, 100-member threshold, recipient ownership, idempotency, history authorization and transaction concurrency.
- [x] Implement repository transactions, service interfaces and invitation HTTP endpoints.
- [x] Apply shared group request bounds and update protocol and migration runners.

## Task 3: HTTP abuse protection

- [x] Add tests for source/account limits, bounded bcrypt concurrency and group actor limits.
- [x] Wire Redis-backed limits and bounded request decoding without trusting arbitrary forwarding headers.
- [x] Verify failure closes access rather than bypassing limits.

## Task 4: Message integrity

- [x] Test changed-body/changed-conversation duplicate keys, field length limits and permanent gRPC errors.
- [x] Compare original request on both deduplication paths, serialize send with admission, and map permanent errors.
- [x] Verify durable message/outbox behavior with available database tests.

## Task 5: Push failure isolation

- [x] Test poison records, bounded retries, dead-letter failures, continued recipients and commit retry behavior.
- [x] Add durable Kafka dead-letter sink and production wiring; avoid silently acknowledging unarchived failures.
- [x] Run covering tests and record outcome in docs/superpowers/plans/2026-09-23-push-report.md.

## Task 6: Review and validation

- [x] Review integrated changes for security, concurrency and migration compatibility.
- [x] Run go test ./..., go vet ./..., and available integration/race checks.
- [x] Document exact configuration, endpoints, limits, and unexecuted external validations.

