package message

import (
	"context"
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

type Service struct{ store Store }

func NewService(store Store) *Service { return &Service{store: store} }

func (s *Service) Send(ctx context.Context, senderID uint64, clientMessageID string, conversationID uint64, content string) (Result, error) {
	return s.store.Send(ctx, senderID, clientMessageID, conversationID, content)
}
