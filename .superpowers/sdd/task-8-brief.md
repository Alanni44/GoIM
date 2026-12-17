## Task 8: Publish outbox events and push to remote Gateways

Create `internal/outbox/repository.go`, `internal/outbox/publisher.go`,
`internal/push/consumer.go`, and `internal/push/service.go`; modify
`internal/gateway/grpc_server.go`, `cmd/outbox/main.go`, and `cmd/push/main.go`.
Add publisher and push service tests.

Required interfaces: `outbox.Publisher.Run(ctx) error`; `push.Service.Handle(ctx,
MessageCreated) error`; and Gateway implements gRPC `GatewayDelivery.DeliverMessage`
through `Manager.Deliver`.

Write failing at-least-once event tests first, then run
`go test ./internal/outbox ./internal/push -v`.

Outbox must lock a bounded unpublished batch, publish each event using Kafka key
`conversation_id`, and mark only successfully published rows. Crash/replay means
Push and client delivery tolerate duplicate `message_id`s. Push resolves recipients
through Redis; each online recipient gets a deadline-bound gRPC client to its
selected Gateway and `DeliverMessage` call. Offline recipients receive no push;
sync remains the fallback. Verify units and `tests/integration` Kafka/Gateway test,
then commit as `feat: publish message events and push across gateways`.
