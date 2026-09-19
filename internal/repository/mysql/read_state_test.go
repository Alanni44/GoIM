package mysql

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"goim/internal/conversation"
)

func TestReadStatePersistsMonotonicMemberCursor(t *testing.T) {
	db := openTestDatabase(t)
	resetSchema(t, db)
	seedReadStateConversation(t, db)
	service := conversation.NewService(NewConversationMemberRepository(db))

	got, err := service.MarkRead(context.Background(), 1, 7, 10)
	if err != nil || got != 10 {
		t.Fatalf("MarkRead(10) = %d, %v; want 10, nil", got, err)
	}
	got, err = service.MarkRead(context.Background(), 1, 7, 4)
	if err != nil || got != 10 {
		t.Fatalf("MarkRead(4) = %d, %v; want 10, nil", got, err)
	}
	state, err := service.GetReadState(context.Background(), 1, 7)
	if err != nil {
		t.Fatalf("GetReadState() error = %v", err)
	}
	if state.MaxSequence != 12 || len(state.Members) != 2 ||
		state.Members[0].UserID != 1 || state.Members[0].LastReadSequence != 10 ||
		state.Members[1].UserID != 2 {
		t.Fatalf("state = %#v, want ordered members and user 1 at sequence 10", state)
	}
}

func TestReadStateRejectsFutureSequence(t *testing.T) {
	db := openTestDatabase(t)
	resetSchema(t, db)
	seedReadStateConversation(t, db)
	service := conversation.NewService(NewConversationMemberRepository(db))

	_, err := service.MarkRead(context.Background(), 1, 7, 13)
	if !errors.Is(err, conversation.ErrInvalidReadSequence) {
		t.Fatalf("MarkRead() error = %v, want ErrInvalidReadSequence", err)
	}
}

func seedReadStateConversation(t *testing.T, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}) {
	t.Helper()
	ctx := context.Background()
	statements := []struct {
		query string
		args  []any
	}{
		{"INSERT INTO users (id, username, password_hash, display_name) VALUES (?, ?, ?, ?)", []any{1, "reader-1", "hash", "Reader 1"}},
		{"INSERT INTO users (id, username, password_hash, display_name) VALUES (?, ?, ?, ?)", []any{2, "reader-2", "hash", "Reader 2"}},
		{"INSERT INTO conversations (id, type, max_sequence) VALUES (?, ?, ?)", []any{7, conversation.TypeDirect, 12}},
		{"INSERT INTO conversation_members (conversation_id, user_id, role) VALUES (?, ?, ?)", []any{7, 1, conversation.RoleMember}},
		{"INSERT INTO conversation_members (conversation_id, user_id, role) VALUES (?, ?, ?)", []any{7, 2, conversation.RoleMember}},
	}
	for _, statement := range statements {
		if _, err := db.ExecContext(ctx, statement.query, statement.args...); err != nil {
			t.Fatalf("seed read state fixture: %v", err)
		}
	}
}
