package mysql

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/go-sql-driver/mysql"
)

func TestNextSequenceIsMonotonic(t *testing.T) {
	db := openTestDatabase(t)
	resetSchema(t, db)

	ctx := context.Background()
	const conversationID uint64 = 1
	if _, err := db.ExecContext(ctx, "INSERT INTO conversations (id, type) VALUES (?, ?)", conversationID, "DIRECT"); err != nil {
		t.Fatalf("insert conversation: %v", err)
	}

	repo := NewConversationRepository(db)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin first transaction: %v", err)
	}
	got, err := repo.NextSequence(ctx, tx, conversationID)
	if err != nil {
		t.Fatalf("NextSequence() first call: %v", err)
	}
	if got != 1 {
		t.Fatalf("NextSequence() first call = %d, want 1", got)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit first transaction: %v", err)
	}

	tx, err = db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin second transaction: %v", err)
	}
	got, err = repo.NextSequence(ctx, tx, conversationID)
	if err != nil {
		t.Fatalf("NextSequence() second call: %v", err)
	}
	if got != 2 {
		t.Fatalf("NextSequence() second call = %d, want 2", got)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit second transaction: %v", err)
	}
}

func openTestDatabase(t *testing.T) *sql.DB {
	t.Helper()

	dsn := os.Getenv("GOIM_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set GOIM_TEST_MYSQL_DSN to run against a dedicated MySQL test database")
	}

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatalf("open MySQL test database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := db.PingContext(context.Background()); err != nil {
		t.Fatalf("ping MySQL test database: %v", err)
	}
	return db
}

func resetSchema(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.Exec("DROP TABLE IF EXISTS group_invitations"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"000003_message_id_allocations.down.sql",
		"000001_initial.down.sql",
		"000001_initial.up.sql",
		"000002_conversation_direct_key.up.sql",
		"000003_message_id_allocations.up.sql",
		"000004_outbox_key_order.up.sql",
		"000005_group_admission.up.sql",
	} {
		contents, err := os.ReadFile(filepath.Join("..", "..", "..", "migrations", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		for _, statement := range strings.Split(string(contents), ";") {
			statement = strings.TrimSpace(statement)
			if statement == "" || strings.HasPrefix(statement, "--") {
				continue
			}
			if _, err := db.ExecContext(context.Background(), statement); err != nil {
				t.Fatalf("apply %s: %v", name, err)
			}
		}
	}
}
