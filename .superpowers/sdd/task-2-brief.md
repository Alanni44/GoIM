## Task 2: Define contracts, migrations, and SQL transaction primitives

**Files:**
- Create: `api/proto/im/v1/message.proto`, `buf.gen.yaml`, `Makefile` generation target
- Create: `migrations/000001_initial.up.sql`, `migrations/000001_initial.down.sql`
- Create: `internal/repository/mysql/db.go`, `internal/repository/mysql/conversation.go`
- Test: `internal/repository/mysql/conversation_test.go`

**Interfaces:**
- Produces `MessageService.SendMessage(context.Context, *SendMessageRequest) (*SendMessageResponse, error)` and `GatewayDelivery.DeliverMessage(context.Context, *DeliverMessageRequest) (*emptypb.Empty, error)`.
- Produces `ConversationRepository.NextSequence(ctx, tx, conversationID) (uint64, error)`.

- [ ] **Step 1: Write the transactional sequence test against MySQL.**

```go
func TestNextSequenceIsMonotonic(t *testing.T) {
    tx, _ := db.BeginTx(ctx, nil)
    got, err := repo.NextSequence(ctx, tx, conversationID)
    require.NoError(t, err)
    require.Equal(t, uint64(1), got)
    require.NoError(t, tx.Commit())
}
```

- [ ] **Step 2: Run it and verify the missing migration/repository failure.**

Run: `go test ./internal/repository/mysql -run TestNextSequenceIsMonotonic -v`  
Expected: FAIL because schema and repository do not exist.

- [ ] **Step 3: Define Protobuf and schema invariants.**

```proto
service MessageService { rpc SendMessage(SendMessageRequest) returns (SendMessageResponse); }
service GatewayDelivery { rpc DeliverMessage(DeliverMessageRequest) returns (google.protobuf.Empty); }
message SendMessageRequest { uint64 sender_id = 1; string client_message_id = 2; uint64 conversation_id = 3; string content = 4; }
message SendMessageResponse { uint64 message_id = 1; uint64 sequence = 2; bool duplicate = 3; }
```

The migration must create `users`, `conversations`, `conversation_members`, `messages`, `message_deduplications`, `message_receipts`, and `outbox_events`; include `UNIQUE(conversation_id, sequence)` and `UNIQUE(sender_id, client_message_id)`. Implement `NextSequence` using `SELECT max_sequence ... FOR UPDATE`, then `UPDATE conversations SET max_sequence = ?` in the same transaction.

- [ ] **Step 4: Generate contracts and verify transaction behavior.**

Run: `make proto; go test ./internal/repository/mysql -run TestNextSequenceIsMonotonic -v`  
Expected: generated Go code exists and the test PASSes.

- [ ] **Step 5: Commit contracts and persistence foundation.**

```bash
git add api buf.gen.yaml Makefile migrations internal/repository/mysql
git commit -m "feat: add IM contracts and durable schema"
```

