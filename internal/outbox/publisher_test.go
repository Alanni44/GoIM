package outbox

import (
	"context"
	"errors"
	"testing"
)

func TestPublisherPublishesConversationKeyAndMarksOnlySuccessfulEvents(t *testing.T) {
	store := &fakeStore{events: []Event{
		{ID: 1, Topic: "im.message.created", Key: "9", Payload: []byte(`{"message_id":1}`)},
		{ID: 2, Topic: "im.message.created", Key: "9", Payload: []byte(`{"message_id":2}`)},
	}}
	producer := &fakeProducer{failID: 2}
	publisher := NewPublisher(store, producer, 10)

	err := publisher.PublishOnce(context.Background())
	if err == nil {
		t.Fatal("PublishOnce() error = nil, want publish failure")
	}
	if got := producer.records[0].Key; got != "9" {
		t.Fatalf("Kafka key = %q, want conversation_id 9", got)
	}
	if got := store.published; len(got) != 1 || got[0] != 1 {
		t.Fatalf("marked published = %v, want [1]", got)
	}
}

func TestPublisherLeavesEventUnpublishedForReplayAfterFailure(t *testing.T) {
	store := &fakeStore{events: []Event{{ID: 7, Topic: "im.message.created", Key: "5", Payload: []byte(`{"message_id":7}`)}}}
	producer := &fakeProducer{failID: 7}
	publisher := NewPublisher(store, producer, 1)

	_ = publisher.PublishOnce(context.Background())
	producer.failID = 0
	if err := publisher.PublishOnce(context.Background()); err != nil {
		t.Fatalf("replay PublishOnce() error = %v", err)
	}
	if got := len(producer.records); got != 2 {
		t.Fatalf("publish attempts = %d, want 2", got)
	}
	if got := store.published; len(got) != 1 || got[0] != 7 {
		t.Fatalf("marked published = %v, want [7]", got)
	}
}

type fakeStore struct {
	events    []Event
	published []uint64
}

func (s *fakeStore) Claim(context.Context, int) (Batch, error) { return &fakeBatch{store: s}, nil }
func (s *fakeStore) Backlog(context.Context) (int, error)      { return len(s.events), nil }

type fakeBatch struct{ store *fakeStore }

func (b *fakeBatch) Events() []Event { return b.store.events }
func (b *fakeBatch) MarkPublished(_ context.Context, id uint64) error {
	b.store.published = append(b.store.published, id)
	return nil
}
func (*fakeBatch) Commit() error   { return nil }
func (*fakeBatch) Rollback() error { return nil }

type fakeProducer struct {
	records []Record
	failID  uint64
}

func (p *fakeProducer) Publish(_ context.Context, record Record) error {
	p.records = append(p.records, record)
	if (p.failID == 2 && string(record.Value) == `{"message_id":2}`) || (p.failID == 7 && string(record.Value) == `{"message_id":7}`) {
		return errors.New("publish")
	}
	return nil
}
