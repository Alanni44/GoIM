package mysql

import (
	"context"
	"testing"
)

func TestListUserConversationsOnlyReturnsMemberships(t *testing.T) {
	db := openTestDatabase(t)
	resetSchema(t, db)
	for _, q := range []string{
		`INSERT INTO users (id, username, password_hash, display_name) VALUES (1,'one','hash','One'),(2,'two','hash','Two'),(3,'three','hash','Three')`,
		`INSERT INTO conversations (id,type,max_sequence) VALUES (10,'DIRECT',5),(20,'GROUP',2)`,
		`INSERT INTO conversation_members (conversation_id,user_id,role,last_read_sequence) VALUES (10,1,'MEMBER',3),(10,2,'MEMBER',0),(20,2,'ADMIN',0),(20,3,'MEMBER',0)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	got, err := NewConversationMemberRepository(db).ListUserConversations(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != 10 || got[0].PeerID != 2 || got[0].PeerName != "Two" || got[0].LastReadSequence != 3 || got[0].MaxSequence != 5 {
		t.Fatalf("unexpected conversations: %+v", got)
	}
}
