# Business hardening and group consent

Authorized scope: repair the six findings from the code review, restrict new group members to messages sent after joining, and require recipient consent when admission would exceed 100 members.

## Decisions

- Keep the existing HTTP/WebSocket/MySQL/Kafka architecture. Authenticate internal RPC callers and restrict their service roles; remove public delivery RPC mappings. Fail closed on missing credentials.
- Bound authentication attempts by source and normalized account, and bound simultaneous password work. Bound group request bytes, group size (1000 total members), and group mutations per actor.
- A group admission transaction locks its conversation row, checks administrator authority and current size, and either inserts membership or creates a pending invitation. At size 100 or above, consent is required. Creating a group admits its owner and at most the first 99 distinct requested members; the remainder receive invitations. Pending invitations confer no membership. Only their recipient may accept or decline them. Invitations may be listed by their recipient. Repeated invitation/acceptance requests are idempotent, with a maximum group size enforced again at acceptance.
- At actual admission, record the conversation's current max_sequence as history_after_sequence. All HTTP history and WebSocket SYNC reads use sequence > max(requested cursor, history_after_sequence). Sending and admission serialize on the same conversation row. Read cursors start at the admission boundary. Existing members retain their current visibility through a migration default of zero.
- Retain sender-scoped message idempotency keys. Reusing a key with a different conversation or body returns a permanent conflict. Validate content and key lengths before SQL; expose permanent vs transient failures correctly.
- Retry push processing a bounded number of times. Persist failed events in a Kafka dead-letter topic before committing the original; never silently discard failures. Try all recipients even when one fails. Kafka commit retries must not rerun successful delivery.

## Verification

Add regression tests before each change. Cover unauthenticated/wrong-role RPCs, rate limits and request bounds, duplicate payload conflicts, permanent error classification, poison records and failed dead-letter writes, 99/100-member boundaries, invite ownership, repeated responses, history after actual acceptance, and concurrent admissions/sends. Run the full Go suite and vet. Database-backed tests require a disposable MySQL test DSN; report skipped external checks explicitly.

## Migration and compatibility

Add forward/backward migrations rather than rewriting existing deployed schemas. Update migration runners, Compose, and protocol documentation. Existing small-group addition stays immediate (204); pending invitations return 202 with invitation metadata. No unrelated workspace files are removed, and no deployment is performed.
