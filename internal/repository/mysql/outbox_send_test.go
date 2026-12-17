package mysql

import (
	"context"
	"testing"
	"time"

	"goim/internal/outbox"
)

func TestOutboxClaimDoesNotBlockNewMessageEvents(t *testing.T) {
	db := openTestDatabase(t)
	resetSchema(t, db)
	seedGroupUsers(t, db, 2)
	ctx := context.Background()
	conversations := NewConversationMemberRepository(db)
	group, err := conversations.CreateGroup(ctx, 1, []uint64{2})
	if err != nil {
		t.Fatal(err)
	}
	messages := NewMessageRepository(db)
	if _, err := messages.Send(ctx, 1, "first", group.ID, "first message"); err != nil {
		t.Fatal(err)
	}
	batch, err := outbox.NewRepository(db).Claim(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	defer batch.Rollback()
	if len(batch.Events()) != 1 {
		t.Fatalf("claimed %d events", len(batch.Events()))
	}
	sendCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	result, err := messages.Send(sendCtx, 1, "second", group.ID, "while publisher holds its claim")
	if err != nil {
		t.Fatalf("new send blocked by an outstanding claim: %v", err)
	}
	if result.Sequence != 2 {
		t.Fatalf("sequence=%d", result.Sequence)
	}
	next, err := outbox.NewRepository(db).Claim(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Rollback()
	if len(next.Events()) != 0 {
		t.Fatal("concurrent publisher bypassed the unpublished predecessor")
	}
}
