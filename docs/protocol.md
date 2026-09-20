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
| `POST /v1/conversations/direct` | `peer_id` | 201 `{conversation:{id,type}}` |
| `GET /v1/conversations/{id}/messages?after_sequence=&limit=` | `id` path; optional sequence and limit (max 100) | 200 `{messages:[{id,conversation_id,sequence,sender_id,content}]}` |
| `POST /v1/groups` | `member_ids` | 201 `{conversation:{id,type}}` |
| `POST /v1/groups/{id}/members` | `user_id` | 204 |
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

## WebSocket

The gateway accepts an upgrade with the same bearer header. Client frames reject
unknown fields and have these JSON fields: `type`, `client_message_id`,
`conversation_id`, `content`, and `after_sequence`.

| Type | Required fields | Result |
| --- | --- | --- |
| `SEND` | `client_message_id`, nonzero `conversation_id`, nonblank `content` | Persists through MessageService; emits `ACK` or retryable `ERROR`. |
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
397312 bytes, allowing escaped content plus envelope fields) and separately caps
decoded content at 64 KiB. Oversized wire messages close with code 1009. SYNC uses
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
