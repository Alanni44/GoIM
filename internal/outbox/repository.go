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
	Backlog(context.Context) (int, error)
}

// Backlog returns the complete unpublished event count without claiming or
// locking any row, so it is safe for readiness/metrics sampling.
func (r *Repository) Backlog(ctx context.Context) (int, error) {
	var count int
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM outbox_events WHERE published_at IS NULL").Scan(&count); err != nil {
		return 0, fmt.Errorf("count unpublished outbox events: %w", err)
	}
	return count, nil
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

// Claim locks only the oldest unpublished event for each conversation key.
// A locked predecessor remains visible to the NOT EXISTS predicate, preventing
// another publisher from skipping it and publishing a later sequence first.
func (r *Repository) Claim(ctx context.Context, limit int) (Batch, error) {
	if limit < 1 {
		return nil, fmt.Errorf("outbox claim limit must be positive")
	}
	// Queue claims must not gap-lock insertion of new transactional events.
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, fmt.Errorf("begin outbox claim: %w", err)
	}
	rows, err := tx.QueryContext(ctx, `SELECT e.id, e.topic, e.event_key, e.payload FROM outbox_events e
WHERE e.published_at IS NULL AND NOT EXISTS (
 SELECT 1 FROM outbox_events predecessor
 WHERE predecessor.topic = e.topic AND predecessor.event_key = e.event_key
 AND predecessor.published_at IS NULL AND predecessor.id < e.id
)
ORDER BY e.id LIMIT ? FOR UPDATE SKIP LOCKED`, limit)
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
