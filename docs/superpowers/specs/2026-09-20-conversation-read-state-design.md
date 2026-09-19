# Conversation Read State Design

**Date:** 2026-09-20

## Goal

Add conversation-level read state so an authenticated member can report the last message they actually viewed and message senders can determine whether other conversation members have read a message.

The read state is represented by each member's monotonically increasing `last_read_sequence`. A message with sequence `N` is read by a member when that member's `last_read_sequence >= N`.

## Scope

This change provides:

- An authenticated HTTP endpoint to advance the caller's read sequence.
- An authenticated HTTP endpoint to query every member's read sequence and the conversation's current maximum sequence.
- Direct-message read/unread determination and group read counts or member lists derived from the returned cursors.
- Domain, HTTP, and MySQL integration tests.
- Public protocol documentation.

This change does not add a WebSocket `READ` frame, write per-message rows to `message_receipts`, or expose an exact per-message read timestamp.

## API

### Advance read state

```text
PUT /v1/conversations/{id}/read
Authorization: Bearer <token>
Content-Type: application/json

{"sequence":12}
```

Successful response:

```json
{
  "conversation_id": 7,
  "last_read_sequence": 12
}
```

The supplied sequence is the last message the client actually displayed to the user. The server must not infer it from the conversation's latest sequence because a newer message may arrive while the request is in flight.

The endpoint is idempotent. Reporting the current or an older valid sequence returns the stored, non-decreasing `last_read_sequence` without moving it backward.

### Query read state

```text
GET /v1/conversations/{id}/read-state
Authorization: Bearer <token>
```

Successful response:

```json
{
  "conversation_id": 7,
  "max_sequence": 12,
  "members": [
    {"user_id": 1, "last_read_sequence": 12},
    {"user_id": 2, "last_read_sequence": 10}
  ]
}
```

The member list includes the caller. Clients derive a message's read state by comparing its sequence with each member cursor. In a direct conversation, the sender compares against the peer's cursor. In a group, the sender can count or list members whose cursor has reached the message sequence.

## Validation and Errors

- The conversation ID must be a nonzero unsigned integer.
- The reported sequence must be greater than zero.
- The caller must be a current conversation member.
- The reported sequence must not exceed the conversation's current `max_sequence`.
- A malformed path or request body, a zero sequence, or a future sequence returns `400 invalid_request`.
- A non-member receives `403 forbidden` for both endpoints.
- Repository failures return `500 internal_error` without exposing internal details.

## Domain Model and Repository

The conversation package adds read-state value types for a conversation snapshot and member cursors. Its repository contract adds operations to advance a member cursor and retrieve a read-state snapshot.

The service owns authorization and validation. It first verifies membership. Advancing a cursor then validates the requested sequence against the conversation's current maximum and persists the monotonic update. Querying read state returns the maximum sequence and all member cursors in deterministic user-ID order.

The MySQL implementation uses `conversation_members.last_read_sequence` as the source of truth. The update uses `GREATEST(last_read_sequence, ?)` so retries and stale reports cannot move the cursor backward. The requested sequence is checked against `conversations.max_sequence`; message creation can only increase that value, so a sequence valid at validation time remains valid.

The read-state query joins `conversations` with `conversation_members` and returns one consistent result set ordered by `user_id`. No new migration is required because the schema already contains `last_read_sequence` with a default of zero.

## Concurrency Semantics

- Read cursors are monotonic per `(conversation_id, user_id)`.
- Concurrent reports converge on the highest valid reported sequence.
- A message arriving concurrently does not become read unless the client explicitly reports its sequence later.
- A newly added group member begins at sequence zero under the existing schema default.
- Read-state queries are snapshots for UI display, not a synchronization barrier with message delivery.

## Testing

Domain tests cover:

- Rejecting a non-member before a read-state write or query.
- Advancing a valid read sequence.
- Keeping the stored cursor when a lower sequence is reported.
- Rejecting a sequence above the conversation maximum.
- Returning deterministic member read state.

HTTP tests cover:

- Authentication and path validation.
- JSON request validation.
- Successful `PUT /read` and `GET /read-state` response shapes.
- Mapping invalid input, non-membership, and repository failures to stable status codes.

MySQL integration tests cover:

- Monotonic cursor updates against the real schema.
- Rejection of a future sequence.
- Correct ordered member cursors and conversation maximum.

The existing test convention remains unchanged: MySQL integration tests skip when `GOIM_TEST_MYSQL_DSN` is not configured.

## Documentation

`docs/protocol.md` will document both routes, their fields, validation rules, and the requirement that clients report the last sequence actually displayed rather than blindly reporting the server's latest sequence.
