package message

import (
	"context"
	"time"

	"goim/internal/observability"
)

// Result is the durable identity and position of an accepted message.
type Result struct {
	MessageID uint64
	Sequence  uint64
	Duplicate bool
}

// Store atomically authorizes, deduplicates, sequences, persists and enqueues a message.
type Store interface {
	Send(ctx context.Context, senderID uint64, clientMessageID string, conversationID uint64, content string) (Result, error)
}

type Service struct {
	store   Store
	metrics *observability.Metrics
}

func NewService(store Store, metrics ...*observability.Metrics) *Service {
	var sink *observability.Metrics
	if len(metrics) > 0 {
		sink = metrics[0]
	}
	return &Service{store: store, metrics: sink}
}

func (s *Service) Send(ctx context.Context, senderID uint64, clientMessageID string, conversationID uint64, content string) (Result, error) {
	if err := ValidateSend(senderID, clientMessageID, conversationID, content); err != nil {
		return Result{}, err
	}
	started := time.Now()
	result, err := s.store.Send(ctx, senderID, clientMessageID, conversationID, content)
	if s.metrics != nil {
		s.metrics.TransactionDuration(time.Since(started).Seconds())
	}
	return result, err
}
