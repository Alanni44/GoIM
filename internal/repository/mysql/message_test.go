package mysql

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"goim/internal/message"
)

func TestMessageRepositoryConcurrentDuplicateSendPersistsOnce(t *testing.T) {
	db := openTestDatabase(t)
	resetSchema(t, db)
	ctx := context.Background()
	for _, statement := range []struct {
		query string
		args  []any
	}{
		{"INSERT INTO users (id, username, password_hash, display_name) VALUES (?, ?, ?, ?)", []any{1, "sender", "hash", "Sender"}},
		{"INSERT INTO conversations (id, type) VALUES (?, ?)", []any{9, "DIRECT"}},
		{"INSERT INTO conversation_members (conversation_id, user_id, role) VALUES (?, ?, ?)", []any{9, 1, "MEMBER"}},
	} {
		if _, err := db.ExecContext(ctx, statement.query, statement.args...); err != nil {
			t.Fatalf("seed database: %v", err)
		}
	}

	repo := NewMessageRepository(db)
	results := make(chan message.Result, 2)
	errs := make(chan error, 2)
	var start sync.WaitGroup
	start.Add(1)
	for range 2 {
		go func() {
			start.Wait()
			result, err := repo.Send(ctx, 1, "client-1", 9, "hello")
			results <- result
			errs <- err
		}()
	}
	start.Done()
	first, second := <-results, <-results
	if err := <-errs; err != nil {
		t.Fatalf("first send: %v", err)
	}
	if err := <-errs; err != nil {
		t.Fatalf("second send: %v", err)
	}
	if first.MessageID != second.MessageID || first.Sequence != second.Sequence {
		t.Fatalf("results = %+v, %+v; want one durable message", first, second)
	}
	if first.Duplicate == second.Duplicate {
		t.Fatalf("duplicate flags = %t, %t; want exactly one duplicate response", first.Duplicate, second.Duplicate)
	}
	for _, table := range []string{"messages", "message_deduplications", "outbox_events"} {
		var count int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&count); err != nil || count != 1 {
			t.Fatalf("%s count = %d, err = %v; want 1", table, count, err)
		}
	}
}

func TestMessageRepositorySnapshotsRecipientsInOutboxPayload(t *testing.T) {
	db := openTestDatabase(t)
	resetSchema(t, db)
	ctx := context.Background()
	for _, statement := range []struct { query string; args []any }{
		{"INSERT INTO users (id, username, password_hash, display_name) VALUES (?, ?, ?, ?)", []any{1, "sender", "hash", "Sender"}},
		{"INSERT INTO users (id, username, password_hash, display_name) VALUES (?, ?, ?, ?)", []any{2, "recipient", "hash", "Recipient"}},
		{"INSERT INTO conversations (id, type) VALUES (?, ?)", []any{9, "DIRECT"}},
		{"INSERT INTO conversation_members (conversation_id, user_id, role) VALUES (?, ?, ?)", []any{9, 1, "MEMBER"}},
		{"INSERT INTO conversation_members (conversation_id, user_id, role) VALUES (?, ?, ?)", []any{9, 2, "MEMBER"}},
	} { if _, err := db.ExecContext(ctx, statement.query, statement.args...); err != nil { t.Fatalf("seed database: %v", err) } }
	if _, err := NewMessageRepository(db).Send(ctx, 1, "client-snapshot", 9, "hello"); err != nil { t.Fatalf("Send() error = %v", err) }
	var payload []byte
	if err := db.QueryRowContext(ctx, "SELECT payload FROM outbox_events").Scan(&payload); err != nil { t.Fatalf("read outbox payload: %v", err) }
	var event struct { RecipientIDs []uint64 `json:"recipient_ids"` }
	if err := json.Unmarshal(payload, &event); err != nil { t.Fatalf("decode outbox payload: %v", err) }
	if len(event.RecipientIDs) != 1 || event.RecipientIDs[0] != 2 { t.Fatalf("recipient_ids = %v, want [2]", event.RecipientIDs) }
}
