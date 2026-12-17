package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"

	"goim/internal/conversation"
)

func TestConcurrentSendAndJoinShareHistoryAndRecipientBoundary(t *testing.T) {
	db := openTestDatabase(t)
	resetSchema(t, db)
	seedGroupUsers(t, db, 2)
	ctx := context.Background()
	s := conversation.NewService(NewConversationMemberRepository(db))
	r := NewMessageRepository(db)
	g, err := s.CreateGroup(ctx, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Send(ctx, 1, "before", g.ID, "before"); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	errs := make(chan error, 11)
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, err := r.Send(ctx, 1, fmt.Sprintf("race-%d", i), g.ID, "during")
			errs <- err
		}(i)
	}
	wg.Add(1)
	go func() { defer wg.Done(); <-start; errs <- s.AddMember(ctx, 1, g.ID, 2) }()
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Send(ctx, 1, "after", g.ID, "after"); err != nil {
		t.Fatal(err)
	}
	var boundary uint64
	if err := db.QueryRow("SELECT history_after_sequence FROM conversation_members WHERE conversation_id=? AND user_id=2", g.ID).Scan(&boundary); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query("SELECT payload FROM outbox_events WHERE event_key=?", fmt.Sprint(g.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var count int
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			t.Fatal(err)
		}
		var event struct {
			Sequence   uint64   `json:"sequence"`
			Recipients []uint64 `json:"recipient_ids"`
		}
		if err := json.Unmarshal(payload, &event); err != nil {
			t.Fatal(err)
		}
		included := false
		for _, id := range event.Recipients {
			if id == 2 {
				included = true
			}
		}
		if included != (event.Sequence > boundary) {
			t.Fatalf("seq=%d boundary=%d recipients=%v", event.Sequence, boundary, event.Recipients)
		}
		count++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if count != 12 {
		t.Fatalf("events=%d", count)
	}
	visible, err := s.ListMessages(ctx, 2, g.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(visible) != 12-int(boundary) {
		t.Fatalf("history=%d boundary=%d", len(visible), boundary)
	}
}

func seedGroupUsers(t *testing.T, db *sql.DB, count int) {
	t.Helper()
	for i := 1; i <= count; i++ {
		if _, err := db.Exec("INSERT INTO users (id, username, password_hash, display_name) VALUES (?, ?, 'hash', 'test')", i, fmt.Sprint("user", i)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGroupAdmissionRequiresConsentAndStartsHistoryAtAcceptance(t *testing.T) {
	db := openTestDatabase(t)
	resetSchema(t, db)
	seedGroupUsers(t, db, 102)
	ctx := context.Background()
	r := NewConversationMemberRepository(db)
	s := conversation.NewService(r)
	ids := make([]uint64, 99)
	for i := range ids {
		ids[i] = uint64(i + 2)
	}
	g, err := s.CreateGroup(ctx, 1, ids)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewMessageRepository(db).Send(ctx, 1, "before", g.ID, "before invitation"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddMember(ctx, 1, g.ID, 101); err != nil {
		t.Fatal(err)
	}
	if _, err := r.MemberRole(ctx, g.ID, 101); !errors.Is(err, conversation.ErrNotMember) {
		t.Fatalf("pending invite gained membership: %v", err)
	}
	var invitationID uint64
	if err := db.QueryRow("SELECT id FROM group_invitations WHERE conversation_id=? AND invitee_id=101", g.ID).Scan(&invitationID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RespondInvitation(ctx, 102, invitationID, true); !errors.Is(err, conversation.ErrInvitationNotFound) {
		t.Fatalf("other user accepted invitation: %v", err)
	}
	if _, err := NewMessageRepository(db).Send(ctx, 1, "pending", g.ID, "while pending"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RespondInvitation(ctx, 101, invitationID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RespondInvitation(ctx, 101, invitationID, true); err != nil {
		t.Fatalf("repeated accept: %v", err)
	}
	if _, err := NewMessageRepository(db).Send(ctx, 1, "after", g.ID, "after admission"); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListMessages(ctx, 101, g.ID, 0, 100)
	if err != nil || len(got) != 1 || got[0].Content != "after admission" {
		t.Fatalf("history=%+v err=%v", got, err)
	}
}

func TestConcurrentAdmissionsCannotBypassConsentThreshold(t *testing.T) {
	db := openTestDatabase(t)
	resetSchema(t, db)
	seedGroupUsers(t, db, 101)
	ctx := context.Background()
	s := conversation.NewService(NewConversationMemberRepository(db))
	ids := make([]uint64, 98)
	for i := range ids {
		ids[i] = uint64(i + 2)
	}
	g, err := s.CreateGroup(ctx, 1, ids)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, id := range []uint64{100, 101} {
		wg.Add(1)
		go func(id uint64) { defer wg.Done(); errs <- s.AddMember(ctx, 1, g.ID, id) }(id)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM conversation_members WHERE conversation_id=?", g.ID).Scan(&count); err != nil || count != 100 {
		t.Fatalf("members=%d err=%v", count, err)
	}
	if err := db.QueryRow("SELECT COUNT(*) FROM group_invitations WHERE conversation_id=? AND status='PENDING'", g.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("pending=%d err=%v", count, err)
	}
}

func TestCreateLargeGroupDoesNotBypassConsent(t *testing.T) {
	db := openTestDatabase(t)
	resetSchema(t, db)
	seedGroupUsers(t, db, 102)
	ids := make([]uint64, 101)
	for i := range ids {
		ids[i] = uint64(i + 2)
	}
	g, err := conversation.NewService(NewConversationMemberRepository(db)).CreateGroup(context.Background(), 1, ids)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM conversation_members WHERE conversation_id=?", g.ID).Scan(&n); err != nil || n != 100 {
		t.Fatalf("members=%d err=%v", n, err)
	}
}
