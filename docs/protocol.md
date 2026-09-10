# GoIM protocol reference

## HTTP

All protected endpoints require `Authorization: Bearer <JWT>`. Error responses
are JSON with `code` and `message`; unauthenticated requests return 401.

| Method and path | Request fields | Success response |
| --- | --- | --- |
| `POST /v1/auth/register` | `email`, `password`, `display_name` | 201 `{user:{id,email,display_name}}` |
| `POST /v1/auth/login` | `email`, `password` | 200 `{token}` |
| `GET /v1/me` | bearer token | application-defined protected handler response |
| `POST /v1/conversations/direct` | `peer_id` | 201 `{conversation:{id,type}}` |
| `GET /v1/conversations/{id}/messages?after_sequence=&limit=` | `id` path; optional sequence and limit (max 100) | 200 `{messages:[{id,conversation_id,sequence,sender_id,content}]}` |
| `POST /v1/groups` | `member_ids` | 201 `{conversation:{id,type}}` |
| `POST /v1/groups/{id}/members` | `user_id` | 204 |

`cmd/api` currently exposes health only; the HTTP contract above is implemented
by `internal/transport/httpapi.NewRouter` when an application wires its auth and
conversation services.

## WebSocket

The gateway accepts an upgrade with the same bearer header. Client frames reject
unknown fields and have these JSON fields: `type`, `client_message_id`,
`conversation_id`, `content`, and `after_sequence`.

| Type | Required fields | Result |
| --- | --- | --- |
| `SEND` | `client_message_id`, nonzero `conversation_id`, nonblank `content` | Persists through MessageService; emits `ACK` or retryable `ERROR`. |
| `PING` | none | emits `PONG`. |
| `SYNC` | nonzero `conversation_id`; `after_sequence` optional | Validated but not implemented by the current handler. |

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
implemented WebSocket `SYNC` guarantee in the current code.
