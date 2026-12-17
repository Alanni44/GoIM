# GoIM protocol reference

## HTTP

All protected endpoints require `Authorization: Bearer <JWT>`. Error responses
are JSON with `code` and `message`; unauthenticated requests return 401.

Registration and login bodies are limited to 16 KiB, including chunked bodies
and trailing bytes. Oversized requests return 413; malformed JSON or multiple
JSON values return 400. The API server bounds header reads to 5 seconds, request
reads to 10 seconds, response writes to 15 seconds, and idle connections to 60
seconds.

| Method and path | Request fields | Success response |
| --- | --- | --- |
| `POST /v1/auth/register` | `email`, `password`, `display_name` | 201 `{user:{id,email,display_name}}` |
| `POST /v1/auth/login` | `email`, `password` | 200 `{token}` |
| `GET /v1/me` | bearer token | application-defined protected handler response |
| `GET /v1/conversations` | bearer token | 200 `{conversations:[{id,type,max_sequence,last_read_sequence,peer_id,peer_name}]}`; peer fields are present for direct conversations |
| `POST /v1/conversations/direct` | `peer_id` | 201 `{conversation:{id,type}}` |
| `GET /v1/conversations/{id}/messages?after_sequence=&limit=` | `id` path; optional sequence and limit (max 100) | 200 `{messages:[{id,conversation_id,sequence,sender_id,content}]}` |
| `POST /v1/groups` | `member_ids` | 201 `{conversation:{id,type}}` |
| `POST /v1/groups/{id}/members` | `user_id` | 204 if joined/already a member; 202 `{joined:false,invitation:{id,conversation_id,inviter_id,invitee_id,status,created_at}}` if consent is required |
| `GET /v1/group-invitations?after_id=&limit=` | bearer token, optional cursor/limit (max 100) | 200 `{invitations:[...]}` containing only the caller's pending invitations |
| `PUT /v1/group-invitations/{id}` | `{"accept":true}` to accept, `{"accept":false}` to decline | 200 invitation with `ACCEPTED` or `DECLINED` status |
| `PUT /v1/conversations/{id}/read` | `id` path; JSON `{"sequence":10}`, where `sequence` is the last message Sequence actually shown to the user | 200 `{conversation_id,last_read_sequence}` |
| `GET /v1/conversations/{id}/read-state` | `id` path | 200 `{conversation_id,max_sequence,members:[{user_id,last_read_sequence}]}` |

Read state is a per-member, monotonically increasing conversation cursor. A
message is read by a member when last_read_sequence >= message.sequence.
Clients must report the last sequence actually displayed to the user; they must
not blindly copy the latest server sequence because a concurrent message may not
have been seen. A zero or future sequence returns 400, and non-members receive
403. Read state does not currently include a WebSocket READ frame, per-message
receipt rows, or exact read timestamps.

`cmd/api` wires the auth and conversation services to MySQL and exposes this
HTTP contract in the integration Compose profile.

### Group admission and history

Adding a member requires a current group administrator. The first 100 actual
members, including the owner, may be added directly. Admission of the 101st
member and every later member requires that person's acceptance. Pending
invitations never count as membership and cannot read, send, or receive group
messages. Large group creation immediately admits the owner and first 99 distinct
requested users; the rest receive pending invitations. The group and its pending
invitations together are capped at 1000, and creation accepts at most 999 input
IDs. Group mutation bodies are capped at 32 KiB, reject unknown fields and
trailing JSON, and return 413 on overflow.

Only the invitee may respond; other users receive 404. Repeating the same pending
invitation returns its existing ID. Repeating the same accept/decline is safe;
changing an already resolved decision returns 409. Reinviting after a decline
creates a new ID so an old acceptance request cannot accept the new invitation.
Acceptance rechecks capacity and inviter authority inside the admission transaction.

Actual joining records the conversation's current message sequence. Both HTTP
history and WebSocket SYNC return only messages strictly after that boundary,
even if `after_sequence=0` is requested. Pending time does not count as membership:
accepting later starts visibility at acceptance. The read cursor starts at this
boundary to exclude inaccessible messages from unread counts. Admission and
sending lock the same conversation row, keeping history visibility consistent
with the outbox recipient snapshot. Existing members retain their prior history
visibility when migration 000005 is applied; the rule applies to new admissions.

### Request protection

Production API processes require Redis (`GOIM_REDIS_ADDR`, default
`127.0.0.1:6379`) for shared limits. Redis/identity lookup failures return 503;
exhausted limits return 429 with `Retry-After`.

| Action | Source limit | Account/actor limit |
| --- | --- | --- |
| Login | 60 attempts/minute | 10 attempts/minute |
| Register | 10 attempts/hour | 3 attempts/hour |
| Create group, invite, respond | — | 30 combined requests/minute |

Source identity uses the TCP peer address, ignoring untrusted forwarded headers.
A reverse proxy therefore shares a source budget unless a separately reviewed
trusted-proxy policy is introduced. Existing account limits use the database's
resolved user ID, so case/accent aliases share one budget. Unknown accounts use
trimmed, lowercased email keys. Each API process allows at most 16 simultaneous
password operations; overload also returns 429. Local `NewRouter` tests use a
bounded in-memory limiter; `cmd/api` always wires the shared Redis store.

## WebSocket

The gateway accepts an upgrade with the same bearer header. Client frames reject
unknown fields and have these JSON fields: `type`, `client_message_id`,
`conversation_id`, `content`, and `after_sequence`.

| Type | Required fields | Result |
| --- | --- | --- |
| `SEND` | `client_message_id`, nonzero `conversation_id`, nonblank `content` | Persists through MessageService; emits `ACK` or `ERROR` with retryability. |
| `PING` | none | emits `PONG`. |
| `SYNC` | nonzero `conversation_id`; `after_sequence` optional | Streams each authorized historical message with `sequence > after_sequence` as an ascending `MESSAGE` frame. A non-member receives a non-retryable `ERROR`. |

Server frames have `type`, `client_message_id`, `conversation_id`, `message_id`,
`sequence`, `sender_id`, `content`, and `retryable`. `ACK` identifies the accepted
client message plus persisted message ID/sequence. `MESSAGE` carries the persisted
message fields. `ERROR.retryable` signals whether the client may retry.

## gRPC

`MessageService.SendMessage(SendMessageRequest) -> SendMessageResponse` accepts
`sender_id`, `client_message_id`, `conversation_id`, and `content`; it returns
`message_id`, `sequence`, and `duplicate`.

`GatewayDelivery.DeliverMessage(DeliverMessageRequest) -> google.protobuf.Empty`
accepts `message_id`, `conversation_id`, `sequence`, `sender_id`, `content`, and
`recipient_id`. The gateway returns `InvalidArgument` for missing message,
conversation, or recipient IDs and `Unavailable` when that recipient is not
currently connected to the addressed gateway.

Internal RPCs require mTLS: only the Gateway certificate role may call Message,
and only the Push role may call Gateway delivery. See
[RPC security](rpc-security.md) for mandatory credentials and development setup.
`client_message_id` is nonblank valid UTF-8, at most 191 bytes; content is nonblank
valid UTF-8, at most 65535 bytes (the MySQL TEXT capacity). Invalid fields return
gRPC `InvalidArgument`. Reusing a sender's idempotency key for a different
conversation or content returns `AlreadyExists` without persisting a new message.
Gateway marks authorization, argument and idempotency conflicts non-retryable;
transient RPC failures remain retryable. WebSocket validation rejects oversized
or invalid fields before invoking RPC.

## Guarantees and limits

Messages receive a per-conversation sequence when persisted. The Message service
deduplicates repeated `(sender_id, client_message_id)` requests. History is sorted
by ascending sequence. The outbox/Kafka path is at-least-once, so clients must
deduplicate delivered `MESSAGE` frames by `message_id`; the load tool reports
observed duplicates. Online delivery is best-effort after persistence: presence
can expire, a gateway can disconnect, or delivery can be retried. There is no
exactly-once delivery guarantee, no global ordering across conversations, and no
implemented WebSocket `SYNC` guarantee beyond a single authorized, ascending
history response. Clients should page with `after_sequence` and deduplicate by
`message_id` when reconnecting.

The gateway bounds the complete incoming JSON message before decoding (by default
397306 bytes, allowing escaped content plus envelope fields) and separately caps
decoded content at 65535 bytes. Oversized wire messages close with code 1009. SYNC uses
bounded queue backpressure with a three-second default request deadline; live push
still disconnects a saturated outbound queue. Each SYNC response contains at most
100 messages. Concurrent live pushes can interleave with history, so clients must
merge by sequence and deduplicate message IDs.

Outbox claims only the oldest unpublished row for each conversation key, and
Kafka hashes that key to a partition. A retry after a publish/commit ambiguity may
repeat an earlier message; these settings do not provide exactly-once delivery.
Presence renewal extends only a route still owned by the current gateway and
never takes ownership back from a newer gateway. A missing, replaced, or failed
renewal closes that gateway's affected sockets with code 1001 and reconnect
guidance. Reconnection registers a fresh route; clients should then SYNC history.

Push retries failed recipients up to three times and archives malformed or
exhausted events durably before committing the original offset. Archive and
commit failures retry without repeating successful delivery in the current
processing cycle. See [push recovery](push-recovery.md) for DLQ configuration,
replay and failure behavior.
