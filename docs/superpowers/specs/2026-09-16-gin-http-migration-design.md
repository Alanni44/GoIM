# Gin HTTP Migration Design

## Goal

Migrate every inbound HTTP service from direct standard-library routing to Gin
while preserving all public HTTP and WebSocket behavior. The scope covers API,
Gateway, Push, Message, and Outbox. gRPC, Kafka, persistence, and worker
behavior are not part of this migration.

## Compatibility Contract

The migration must preserve existing paths, methods, status codes, JSON request
and response bodies, authentication rules, and WebSocket upgrade behavior.

- REST endpoints remain under `/v1`.
- Operational endpoints remain `/healthz` and `/metrics`.
- Unknown paths remain `404`.
- Bearer-token failures remain `401` with the existing error envelope.
- The Gateway keeps Gorilla WebSocket, including its connection lifecycle,
  rate limiting, heartbeat, presence, and delivery behavior.

## Architecture

Add Gin as the HTTP routing and middleware framework. Each service owns a
`*gin.Engine` that registers its public routes and operational routes.

The standard-library `http.Server` remains as Gin's transport host. It retains
the existing address, timeout, graceful-shutdown, and lifecycle behavior; this
is Gin's normal integration point rather than a second routing layer.

## Components

### API

`httpapi.NewRouter` returns a `*gin.Engine`. It owns the `/v1` route group and
registers authentication, conversation, group, and optional protected routes.
Handlers receive `*gin.Context` and use Gin for JSON responses and request
binding.

The authentication middleware validates `Authorization: Bearer <token>`. On
success it stores the user ID in both Gin context and the Go request context so
existing application services continue to receive the current principal. On
failure it writes the existing unauthenticated error response and aborts the
request.

### Operations

Observability exposes `/healthz` and `/metrics` as Gin handlers. Dependency
probes retain their request-bound context and bounded timeout behavior. Push,
Message, and Outbox receive Gin engines containing only these operational
routes.

### Gateway

The Gateway registers its WebSocket endpoint through Gin. Its handler passes
Gin's underlying request and response writer to Gorilla WebSocket, preserving
the current upgrade, token verification, socket lifecycle, and message flow.

## Error Handling

Gin JSON responses keep the existing error schema and HTTP status choices.
Malformed JSON, invalid path/query parameters, authorization failures, and
domain errors retain their externally visible behavior. Internal error details
are not exposed.

## Test Strategy

Tests are written before production changes and must first fail against the
pre-migration implementation. They verify:

- routers are Gin engines and retain each API route's behavior;
- authentication middleware rejects invalid credentials and propagates the
  authenticated user;
- operational endpoints keep probe, metric, and `404` behavior;
- the Gateway still performs authenticated WebSocket upgrades.

After focused tests pass, run the full Go suite, race suite, and `go vet` using
the established D-drive toolchain. Docker remains out of scope unless requested
separately.
