package message

import (
	"context"
	"testing"
)

func TestSendTwiceWithSameClientIDReturnsOriginalMessage(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store)
	first, err := service.Send(context.Background(), 1, "c-1", 9, "hello")
	if err != nil {
		t.Fatalf("first Send() error = %v", err)
	}
	second, err := service.Send(context.Background(), 1, "c-1", 9, "hello")
	if err != nil {
		t.Fatalf("second Send() error = %v", err)
	}
	if first.MessageID != second.MessageID || first.Sequence != second.Sequence || !second.Duplicate {
		t.Fatalf("second = %+v, want original result marked duplicate", second)
	}
}

type memoryStore struct {
	results map[string]Result
	nextID  uint64
}

func newMemoryStore() *memoryStore { return &memoryStore{results: map[string]Result{}, nextID: 100} }
func (s *memoryStore) Send(_ context.Context, senderID uint64, clientMessageID string, conversationID uint64, content string) (Result, error) {
	key := clientMessageID
	if result, ok := s.results[key]; ok {
		result.Duplicate = true
		return result, nil
	}
	s.nextID++
	result := Result{MessageID: s.nextID, Sequence: 1}
	s.results[key] = result
	return result, nil
}
