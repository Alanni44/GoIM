## Task 6: Implement durable idempotent SendMessage gRPC

**Files:**
- Create: `internal/message/service.go`, `internal/message/grpc_server.go`, `internal/repository/mysql/message.go`
- Test: `internal/message/service_test.go`, `internal/message/grpc_server_test.go`

**Interfaces:**
- Implements generated `MessageServiceServer.SendMessage(ctx, req)`.
- Produces `message.Service.Send(ctx, senderID uint64, clientMessageID string, conversationID uint64, content string) (Result, error)` where `Result` has `MessageID`, `Sequence`, and `Duplicate`.

- [ ] **Step 1: Write failing atomicity and deduplication tests.**

```go
func TestSendTwiceWithSameClientIDReturnsOriginalMessage(t *testing.T) {
    first, _ := service.Send(ctx, senderID, "c-1", conversationID, "hello")
    second, err := service.Send(ctx, senderID, "c-1", conversationID, "hello")
    require.NoError(t, err)
    require.Equal(t, first.MessageID, second.MessageID)
    require.True(t, second.Duplicate)
}
```

- [ ] **Step 2: Run the message tests.**

Run: `go test ./internal/message -run 'TestSend(Twice|RejectsNonMember)' -v`  
Expected: FAIL because `message.Service` does not exist.

- [ ] **Step 3: Implement one MySQL transaction per logical send.**

Within one transaction: verify membership; look up the `(sender_id, client_message_id)` record; return the original result if present; otherwise lock conversation, increment Sequence, insert message and dedup record, and insert an `outbox_events` row. Generate the message ID before insertion. Map unique-key races by re-reading the dedup row, never by inserting a second message.

- [ ] **Step 4: Expose gRPC and test duplicate handling.**

Run: `go test ./internal/message -v; go test -race ./internal/message -v`  
Expected: PASS; two simultaneous sends using one client ID persist exactly one message.

- [ ] **Step 5: Commit durable sending.**

```bash
git add internal/message internal/repository/mysql/message.go
git commit -m "feat: persist ordered idempotent messages"
```

