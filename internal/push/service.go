// Package push routes persisted message-created events to online recipients.
package push

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	imv1 "goim/api/proto/im/v1"
	"goim/internal/observability"
	"goim/internal/rpcsecurity"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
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
type GRPCDialer struct {
	Credentials credentials.TransportCredentials
}

func (d GRPCDialer) Deliver(ctx context.Context, address string, _ uint64, request *imv1.DeliverMessageRequest) error {
	cred := d.Credentials
	if cred == nil {
		var err error
		cred, err = rpcsecurity.LoadEnvironment().ClientCredentials()
		if err != nil {
			return err
		}
	}
	connection, err := grpc.NewClient(address, grpc.WithTransportCredentials(cred))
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
	_, err := s.handleRecipients(ctx, event, event.RecipientIDs)
	return err
}

func (s *Service) handleRecipients(ctx context.Context, event MessageCreated, recipients []uint64) ([]uint64, error) {
	var failed []uint64
	var failures []error
	seen := make(map[uint64]bool, len(recipients))
	for _, id := range recipients {
		if id == 0 || id == event.SenderID || seen[id] {
			continue
		}
		seen[id] = true
		if err := ctx.Err(); err != nil {
			return failed, err
		}
		deliveryCtx, cancel := context.WithTimeout(ctx, s.timeout)
		address, online, err := s.routes.Get(deliveryCtx, strconv.FormatUint(id, 10))
		if err == nil && online {
			err = s.dialer.Deliver(deliveryCtx, address, id, &imv1.DeliverMessageRequest{MessageId: event.MessageID, ConversationId: event.ConversationID, Sequence: event.Sequence, SenderId: event.SenderID, RecipientId: id, Content: event.Content})
		}
		cancel()
		if err != nil {
			failed = append(failed, id)
			failures = append(failures, fmt.Errorf("deliver message %d to recipient %d: %w", event.MessageID, id, err))
			if s.metrics != nil {
				s.metrics.PushFailed()
			}
		} else if online && s.metrics != nil {
			s.metrics.PushDelivered()
		}
	}
	return failed, errors.Join(failures...)
}
