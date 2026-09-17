// Package push routes persisted message-created events to online recipients.
package push

import (
	"context"
	"fmt"
	"strconv"
	"time"

	imv1 "goim/api/proto/im/v1"
	"goim/internal/observability"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type MessageCreated struct {
	MessageID      uint64   `json:"message_id"`
	ConversationID uint64   `json:"conversation_id"`
	Sequence       uint64   `json:"sequence"`
	SenderID       uint64   `json:"sender_id"`
	Content        string   `json:"content"`
	RecipientIDs   []uint64 `json:"recipient_ids"`
}
type Routes interface {
	Get(context.Context, string) (string, bool, error)
}
type Dialer interface {
	Deliver(context.Context, string, uint64, *imv1.DeliverMessageRequest) error
}
type GRPCDialer struct{}

func (GRPCDialer) Deliver(ctx context.Context, address string, _ uint64, request *imv1.DeliverMessageRequest) error {
	connection, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	defer connection.Close()
	_, err = imv1.NewGatewayDeliveryClient(connection).DeliverMessage(ctx, request)
	return err
}

type Service struct {
	routes  Routes
	dialer  Dialer
	timeout time.Duration
	metrics *observability.Metrics
}

func NewService(routes Routes, dialer Dialer, timeout time.Duration, metrics ...*observability.Metrics) *Service {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	var sink *observability.Metrics
	if len(metrics) > 0 {
		sink = metrics[0]
	}
	return &Service{routes: routes, dialer: dialer, timeout: timeout, metrics: sink}
}

// Handle intentionally does not suppress duplicate message IDs: publisher and
// Kafka retries are at-least-once, and clients deduplicate by message_id.
func (s *Service) Handle(ctx context.Context, event MessageCreated) error {
	for _, recipientID := range event.RecipientIDs {
		if recipientID == 0 || recipientID == event.SenderID {
			continue
		}
		address, online, err := s.routes.Get(ctx, strconv.FormatUint(recipientID, 10))
		if err != nil {
			return fmt.Errorf("find route for recipient %d: %w", recipientID, err)
		}
		if !online {
			continue
		}
		deliveryCtx, cancel := context.WithTimeout(ctx, s.timeout)
		err = s.dialer.Deliver(deliveryCtx, address, recipientID, &imv1.DeliverMessageRequest{MessageId: event.MessageID, ConversationId: event.ConversationID, Sequence: event.Sequence, SenderId: event.SenderID, RecipientId: recipientID, Content: event.Content})
		cancel()
		if err != nil {
			if s.metrics != nil {
				s.metrics.PushFailed()
			}
			return fmt.Errorf("deliver message %d to recipient %d: %w", event.MessageID, recipientID, err)
		}
		if s.metrics != nil {
			s.metrics.PushDelivered()
		}
	}
	return nil
}
