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

The integration acceptance test is intentionally external: it consumes already
created users/tokens/conversation IDs and checks cross-gateway ACK/delivery plus
ordered HTTP history for an offline recipient. It is skipped unless its `GOIM_*`
environment is supplied. The current `SYNC` client frame validates at the gateway
but has no server implementation, so offline synchronization is presently tested
against `GET /v1/conversations/{id}/messages` rather than asserted as a WebSocket
feature.
