## Task 4: Implement conversations, group membership, and history synchronization

**Files:**
- Create: `internal/conversation/service.go`, `internal/repository/mysql/conversation_member.go`
- Create: `internal/transport/httpapi/conversation_handler.go`, `internal/transport/httpapi/group_handler.go`
- Test: `internal/conversation/service_test.go`, `internal/transport/httpapi/conversation_handler_test.go`

**Interfaces:**
- Produces `CreateDirect(ctx, userID, peerID uint64) (Conversation, error)`, `AddMember(ctx, actorID, conversationID, userID uint64) error`, and `ListMessages(ctx, userID, conversationID, after uint64, limit int) ([]Message, error)`.
- `ListMessages` returns ascending Sequence order and rejects non-members.

- [ ] **Step 1: Write failing ownership and sync-order tests.**

```go
func TestListMessagesRejectsNonMember(t *testing.T) {
    _, err := service.ListMessages(ctx, outsiderID, conversationID, 0, 100)
    require.ErrorIs(t, err, conversation.ErrNotMember)
}
```

- [ ] **Step 2: Run the conversation tests.**

Run: `go test ./internal/conversation ./internal/transport/httpapi -run 'Test(ListMessages|CreateDirect|AddMember)' -v`  
Expected: FAIL because the service does not exist.

- [ ] **Step 3: Implement direct-conversation uniqueness, group member role checks, and sync endpoint.**

Store a deterministic direct-conversation key for the two sorted user IDs so duplicate creation returns the existing conversation. `GET /v1/conversations/{id}/messages` accepts `after_sequence` and `limit`, clamps limit to 100, queries `sequence > ? ORDER BY sequence ASC LIMIT ?`, and verifies membership before querying messages.

- [ ] **Step 4: Verify behavior.**

Run: `go test ./internal/conversation ./internal/transport/httpapi -v`  
Expected: PASS; non-members receive `403` and returned sequences are ascending.

- [ ] **Step 5: Commit conversation APIs.**

```bash
git add internal/conversation internal/repository/mysql/conversation_member.go internal/transport/httpapi
git commit -m "feat: add conversations groups and message sync"
```

