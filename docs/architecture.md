# GoIM architecture

Clients authenticate over HTTP, then connect to one of multiple gateway instances
through WebSocket. A gateway persists `SEND` frames through the Message gRPC
service and returns an ACK after persistence. Message persistence writes an
outbox event. The outbox publisher emits the event to Kafka; the push consumer
looks up recipient presence in Redis and calls the recipient gateway's gRPC
delivery service. Offline clients synchronize through the conversation history
HTTP endpoint.

```
client -> gateway WebSocket -> MessageService -> MySQL + outbox -> Kafka
                                      ^                              |
                                      |                              v
client <- gateway delivery gRPC <- Redis presence <- push consumer ---+
```

The Compose `integration` profile names the two gateway instances `gateway-1`
and `gateway-2`. Their advertised gRPC identities are respectively
`gateway-1:9090` and `gateway-2:9090`; this prevents presence routing from
collapsing both instances onto a single address.

The integration acceptance test is intentionally external: it registers and logs
in two users through the API, creates their direct conversation, then checks
cross-gateway ACK/delivery plus ordered HTTP and WebSocket history for an offline
recipient. It is skipped unless its endpoint `GOIM_*` environment is supplied.
The API and every gateway use the same MySQL data: the API exposes HTTP history,
while an authenticated `SYNC` frame streams the same membership-authorized,
ascending history as `MESSAGE` frames.
