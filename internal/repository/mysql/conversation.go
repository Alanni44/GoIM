package mysql

import (
	"context"
	"database/sql"
	"fmt"
)

// ConversationRepository manages persistence that belongs to a conversation.
type ConversationRepository struct {
	db *sql.DB
}

func NewConversationRepository(db *sql.DB) *ConversationRepository {
	return &ConversationRepository{db: db}
}

// NextSequence reserves the next sequence number for a conversation in tx.
func (r *ConversationRepository) NextSequence(ctx context.Context, tx *sql.Tx, conversationID uint64) (uint64, error) {
	var maxSequence uint64
	if err := tx.QueryRowContext(
		ctx,
		"SELECT max_sequence FROM conversations WHERE id = ? FOR UPDATE",
		conversationID,
	).Scan(&maxSequence); err != nil {
		return 0, fmt.Errorf("lock conversation %d: %w", conversationID, err)
	}

	nextSequence := maxSequence + 1
	result, err := tx.ExecContext(
		ctx,
		"UPDATE conversations SET max_sequence = ? WHERE id = ?",
		nextSequence,
		conversationID,
	)
	if err != nil {
		return 0, fmt.Errorf("update conversation %d sequence: %w", conversationID, err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("read conversation %d update result: %w", conversationID, err)
	}
	if rows != 1 {
		return 0, fmt.Errorf("update conversation %d sequence: affected %d rows", conversationID, rows)
	}
	return nextSequence, nil
}
