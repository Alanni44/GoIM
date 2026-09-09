package push

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	imv1 "goim/api/proto/im/v1"
)

func TestServiceDecodesPersistedOutboxPayloadIntoDeliveryRequest(t *testing.T) {
	var event MessageCreated
	if err := json.Unmarshal([]byte(`{"message_id":11,"conversation_id":9,"sequence":4,"sender_id":1,"content":"hello","recipient_ids":[3]}`), &event); err != nil {
		t.Fatalf("unmarshal persisted outbox payload: %v", err)
	}
	dialer := &fakeDialer{}
	service := NewService(&fakeRoutes{routes: map[string]string{"3": "gateway.example:9090"}}, dialer, time.Second)
	if err := service.Handle(context.Background(), event); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(dialer.calls) != 1 {
		t.Fatalf("DeliverMessage calls = %d, want 1", len(dialer.calls))
	}
	request := dialer.calls[0].request
	if request.GetMessageId() != 11 || request.GetConversationId() != 9 || request.GetSequence() != 4 || request.GetSenderId() != 1 || request.GetRecipientId() != 3 || request.GetContent() != "hello" {
		t.Fatalf("delivery request = %+v, want decoded persisted fields", request)
	}
}

func TestConsumerCommitsOnlyAfterSuccessfulDelivery(t *testing.T) {
	payload, err := json.Marshal(MessageCreated{MessageID: 11, ConversationID: 9, RecipientIDs: []uint64{3}})
	if err != nil {
		t.Fatalf("marshal event: %v", err)
	}
	reader := &fakeReader{record: ConsumerRecord{Value: payload}}
	service := NewService(&fakeRoutes{routes: map[string]string{"3": "gateway-b"}}, &fakeDialer{}, time.Second)
	consumer := NewConsumer(reader, service)
	ctx, cancel := context.WithCancel(context.Background())
	reader.cancel = cancel
	if err := consumer.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context cancellation", err)
	}
	if reader.commits != 1 {
		t.Fatalf("commits = %d, want 1 after successful Handle", reader.commits)
	}
}

func TestServiceSkipsOfflineRecipientAndDeliversOnlineRecipient(t *testing.T) {
	routes := &fakeRoutes{routes: map[string]string{"3": "gateway-b"}}
	dialer := &fakeDialer{}
	service := NewService(routes, dialer, time.Second)

	err := service.Handle(context.Background(), MessageCreated{
		MessageID: 11, ConversationID: 9, Sequence: 4, SenderID: 1, Content: "hello", RecipientIDs: []uint64{2, 3},
	})
	if err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if got := len(dialer.calls); got != 1 {
		t.Fatalf("DeliverMessage calls = %d, want 1", got)
	}
	if got := dialer.calls[0]; got.address != "gateway-b" || got.userID != 3 || got.request.GetMessageId() != 11 {
		t.Fatalf("delivery = %+v, want gateway-b/user 3/message 11", got)
	}
}

func TestServiceAllowsDuplicateMessageDelivery(t *testing.T) {
	routes := &fakeRoutes{routes: map[string]string{"3": "gateway-b"}}
	dialer := &fakeDialer{}
	service := NewService(routes, dialer, time.Second)
	event := MessageCreated{MessageID: 11, ConversationID: 9, RecipientIDs: []uint64{3}}

	if err := service.Handle(context.Background(), event); err != nil {
		t.Fatalf("first Handle() error = %v", err)
	}
	if err := service.Handle(context.Background(), event); err != nil {
		t.Fatalf("replayed Handle() error = %v", err)
	}
	if got := len(dialer.calls); got != 2 {
		t.Fatalf("DeliverMessage calls = %d, want 2 for at-least-once replay", got)
	}
}

type fakeRoutes struct{ routes map[string]string }

func (r *fakeRoutes) Get(_ context.Context, userID string) (string, bool, error) {
	route, ok := r.routes[userID]
	return route, ok, nil
}

type deliveryCall struct {
	address string
	userID  uint64
	request *imv1.DeliverMessageRequest
}
type fakeDialer struct{ calls []deliveryCall }

func (d *fakeDialer) Deliver(_ context.Context, address string, userID uint64, request *imv1.DeliverMessageRequest) error {
	d.calls = append(d.calls, deliveryCall{address: address, userID: userID, request: request})
	return nil
}

type fakeReader struct {
	record  ConsumerRecord
	cancel  context.CancelFunc
	fetched bool
	commits int
}

func (r *fakeReader) Fetch(ctx context.Context) (ConsumerRecord, error) {
	if r.fetched {
		return ConsumerRecord{}, ctx.Err()
	}
	r.fetched = true
	return r.record, nil
}

func (r *fakeReader) Commit(context.Context, ConsumerRecord) error {
	r.commits++
	r.cancel()
	return nil
}
