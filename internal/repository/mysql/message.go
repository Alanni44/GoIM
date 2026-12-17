package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/go-sql-driver/mysql"
	"goim/internal/conversation"
	"goim/internal/message"
)

// MessageRepository persists one logical send in a single MySQL transaction.
type MessageRepository struct {
	db            *sql.DB
	conversations *ConversationRepository
}

func NewMessageRepository(db *sql.DB) *MessageRepository {
	return &MessageRepository{db: db, conversations: NewConversationRepository(db)}
}

func (r *MessageRepository) Send(ctx context.Context, senderID uint64, clientID string, conversationID uint64, content string) (message.Result, error) {
	if err := message.ValidateSend(senderID, clientID, conversationID, content); err != nil {
		return message.Result{}, err
	}
	return retryMessageTransaction(ctx, func() (message.Result, error) {
		return r.sendOnce(ctx, senderID, clientID, conversationID, content)
	})
}

// Retry a whole rolled-back transaction, never an individual statement. Unknown
// commit/network errors remain errors; the caller can retry with the same key.
func retryMessageTransaction(ctx context.Context, send func() (message.Result, error)) (message.Result, error) {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return message.Result{}, err
		}
		result, err := send()
		var databaseErr *mysql.MySQLError
		if err == nil || attempt == 3 || !errors.As(err, &databaseErr) || (databaseErr.Number != 1213 && databaseErr.Number != 1205) {
			return result, err
		}
		timer := time.NewTimer(time.Duration(1<<attempt) * 10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return message.Result{}, ctx.Err()
		case <-timer.C:
		}
	}
}

func (r *MessageRepository) sendOnce(ctx context.Context, senderID uint64, clientID string, conversationID uint64, content string) (message.Result, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return message.Result{}, fmt.Errorf("begin message transaction: %w", err)
	}
	defer tx.Rollback()
	// Admission uses this same lock, so its history boundary and this send's
	// recipient snapshot agree even when invitation acceptance races a send.
	var lockedID uint64
	if err := tx.QueryRowContext(ctx, "SELECT id FROM conversations WHERE id=? FOR UPDATE", conversationID).Scan(&lockedID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return message.Result{}, conversation.ErrNotMember
		}
		return message.Result{}, err
	}

	var member uint64
	err = tx.QueryRowContext(ctx, "SELECT user_id FROM conversation_members WHERE conversation_id = ? AND user_id = ?", conversationID, senderID).Scan(&member)
	if errors.Is(err, sql.ErrNoRows) {
		return message.Result{}, conversation.ErrNotMember
	}
	if err != nil {
		return message.Result{}, fmt.Errorf("check message membership: %w", err)
	}

	var existing message.Result
	var existingConversation uint64
	var existingContent, existingClientID string
	err = tx.QueryRowContext(ctx, `SELECT m.id, m.sequence, m.conversation_id, m.content, d.client_message_id FROM message_deduplications d JOIN messages m ON m.id = d.message_id WHERE d.sender_id = ? AND d.client_message_id = ? FOR UPDATE`, senderID, clientID).Scan(&existing.MessageID, &existing.Sequence, &existingConversation, &existingContent, &existingClientID)
	if err == nil {
		if existingConversation != conversationID || existingContent != content || existingClientID != clientID {
			return message.Result{}, message.ErrIdempotencyConflict
		}
		existing.Duplicate = true
		return existing, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return message.Result{}, fmt.Errorf("find message deduplication: %w", err)
	}

	sequence, err := r.conversations.NextSequence(ctx, tx, conversationID)
	if err != nil {
		return message.Result{}, err
	}
	messageID, err := reserveMessageID(ctx, tx)
	if err != nil {
		return message.Result{}, err
	}
	result, err := tx.ExecContext(ctx, "INSERT INTO messages (id, conversation_id, sequence, sender_id, content) VALUES (?, ?, ?, ?, ?)", messageID, conversationID, sequence, senderID, content)
	if err != nil {
		return message.Result{}, fmt.Errorf("insert message: %w", err)
	}
	if rows, err := result.RowsAffected(); err != nil || rows != 1 {
		if err != nil {
			return message.Result{}, fmt.Errorf("read message insert result: %w", err)
		}
		return message.Result{}, fmt.Errorf("insert message: affected %d rows", rows)
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO message_deduplications (sender_id, client_message_id, message_id) VALUES (?, ?, ?)", senderID, clientID, messageID); err != nil {
		var mysqlErr *mysql.MySQLError
		if errors.As(err, &mysqlErr) && mysqlErr.Number == 1062 {
			_ = tx.Rollback()
			return r.existingResult(ctx, senderID, clientID, conversationID, content)
		}
		return message.Result{}, fmt.Errorf("insert message deduplication: %w", err)
	}
	recipientRows, err := tx.QueryContext(ctx, "SELECT user_id FROM conversation_members WHERE conversation_id = ? AND user_id <> ? ORDER BY user_id", conversationID, senderID)
	if err != nil {
		return message.Result{}, fmt.Errorf("list outbox recipients: %w", err)
	}
	var recipientIDs []uint64
	for recipientRows.Next() {
		var recipientID uint64
		if err := recipientRows.Scan(&recipientID); err != nil {
			recipientRows.Close()
			return message.Result{}, fmt.Errorf("scan outbox recipient: %w", err)
		}
		recipientIDs = append(recipientIDs, recipientID)
	}
	if err := recipientRows.Err(); err != nil {
		recipientRows.Close()
		return message.Result{}, fmt.Errorf("iterate outbox recipients: %w", err)
	}
	if err := recipientRows.Close(); err != nil {
		return message.Result{}, fmt.Errorf("close outbox recipients: %w", err)
	}
	payload, err := json.Marshal(map[string]any{"message_id": messageID, "conversation_id": conversationID, "sequence": sequence, "sender_id": senderID, "content": content, "recipient_ids": recipientIDs})
	if err != nil {
		return message.Result{}, fmt.Errorf("marshal message outbox event: %w", err)
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO outbox_events (topic, event_key, payload) VALUES (?, ?, ?)", "im.message.created", fmt.Sprint(conversationID), payload); err != nil {
		return message.Result{}, fmt.Errorf("insert message outbox event: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return message.Result{}, fmt.Errorf("commit message transaction: %w", err)
	}
	return message.Result{MessageID: messageID, Sequence: sequence}, nil
}

// reserveMessageID allocates a globally unique ID before the messages row is inserted.
// MySQL keeps AUTO_INCREMENT values unique across all Message Service instances.
func reserveMessageID(ctx context.Context, tx *sql.Tx) (uint64, error) {
	result, err := tx.ExecContext(ctx, "INSERT INTO message_id_allocations () VALUES ()")
	if err != nil {
		return 0, fmt.Errorf("reserve message id: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("read reserved message id: %w", err)
	}
	if id <= 0 {
		return 0, fmt.Errorf("reserved invalid message id: %d", id)
	}
	return uint64(id), nil
}

func (r *MessageRepository) existingResult(ctx context.Context, senderID uint64, clientID string, conversationID uint64, content string) (message.Result, error) {
	var result message.Result
	var existingConversation uint64
	var existingContent, existingClientID string
	err := r.db.QueryRowContext(ctx, `SELECT m.id, m.sequence, m.conversation_id, m.content, d.client_message_id FROM message_deduplications d JOIN messages m ON m.id = d.message_id WHERE d.sender_id = ? AND d.client_message_id = ?`, senderID, clientID).Scan(&result.MessageID, &result.Sequence, &existingConversation, &existingContent, &existingClientID)
	if err != nil {
		return message.Result{}, fmt.Errorf("read raced message deduplication: %w", err)
	}
	if existingConversation != conversationID || existingContent != content || existingClientID != clientID {
		return message.Result{}, message.ErrIdempotencyConflict
	}
	result.Duplicate = true
	return result, nil
}

var _ message.Store = (*MessageRepository)(nil)
