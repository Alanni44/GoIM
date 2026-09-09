// Package outbox stores durable messages waiting for asynchronous publication.
package outbox

import (
	"context"
	"database/sql"
	"fmt"
)

// Event is one durable Kafka record which has not yet been acknowledged as published.
type Event struct {
	ID         uint64
	Topic, Key string
	Payload    []byte
}

// Store exposes the bounded unpublished batch protocol used by Publisher.
type Store interface {
	Claim(context.Context, int) (Batch, error)
}

// Batch owns the transaction that protects its claimed events. Call Commit
// after marking published events, or Rollback to leave every event eligible
// for replay.
type Batch interface {
	Events() []Event
	MarkPublished(context.Context, uint64) error
	Commit() error
	Rollback() error
}

type Repository struct{ db *sql.DB }

func NewRepository(db *sql.DB) *Repository { return &Repository{db: db} }

// Claim reads a bounded, lock-compatible batch. SKIP LOCKED lets concurrent
// publishers progress independently; events remain eligible until marked.
func (r *Repository) Claim(ctx context.Context, limit int) (Batch, error) {
	if limit < 1 {
		return nil, fmt.Errorf("outbox claim limit must be positive")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin outbox claim: %w", err)
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, topic, event_key, payload FROM outbox_events WHERE published_at IS NULL ORDER BY id LIMIT ? FOR UPDATE SKIP LOCKED`, limit)
	if err != nil {
		tx.Rollback()
		return nil, fmt.Errorf("claim outbox events: %w", err)
	}
	defer rows.Close()
	var events []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.Topic, &e.Key, &e.Payload); err != nil {
			tx.Rollback()
			return nil, fmt.Errorf("scan outbox event: %w", err)
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		tx.Rollback()
		return nil, fmt.Errorf("iterate outbox events: %w", err)
	}
	if err := rows.Close(); err != nil {
		tx.Rollback()
		return nil, fmt.Errorf("close outbox events: %w", err)
	}
	return &claimedBatch{tx: tx, events: events}, nil
}

type claimedBatch struct {
	tx     *sql.Tx
	events []Event
}

func (b *claimedBatch) Events() []Event { return b.events }
func (b *claimedBatch) MarkPublished(ctx context.Context, id uint64) error {
	result, err := b.tx.ExecContext(ctx, "UPDATE outbox_events SET published_at = CURRENT_TIMESTAMP(6) WHERE id = ? AND published_at IS NULL", id)
	if err != nil {
		return fmt.Errorf("mark outbox event %d published: %w", id, err)
	}
	if rows, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("read outbox event %d update: %w", id, err)
	} else if rows != 1 {
		return fmt.Errorf("outbox event %d was not unpublished", id)
	}
	return nil
}
func (b *claimedBatch) Commit() error   { return b.tx.Commit() }
func (b *claimedBatch) Rollback() error { return b.tx.Rollback() }

var _ Store = (*Repository)(nil)
