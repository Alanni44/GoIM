package mysql

import (
	"context"
	"testing"
)

func TestDeduplicationRejectsChangedRequest(t *testing.T) {
	db := openTestDatabase(t)
	resetSchema(t, db)
	seedGroupUsers(t, db, 2)
	ctx := context.Background()
	groups := NewConversationMemberRepository(db)
	a, err := groups.CreateGroup(ctx, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := groups.CreateGroup(ctx, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := NewMessageRepository(db)
	first, err := r.Send(ctx, 1, "same-key", a.ID, "original")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		group   uint64
		content string
	}{{a.ID, "changed"}, {b.ID, "original"}} {
		if _, err := r.Send(ctx, 1, "same-key", tc.group, tc.content); err == nil {
			t.Errorf("conflicting request acknowledged: %+v", tc)
		}
	}
	again, err := r.Send(ctx, 1, "same-key", a.ID, "original")
	if err != nil || again.MessageID != first.MessageID || !again.Duplicate {
		t.Fatalf("valid retry=%+v err=%v", again, err)
	}
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM messages").Scan(&n); err != nil || n != 1 {
		t.Fatalf("messages=%d err=%v", n, err)
	}
}
