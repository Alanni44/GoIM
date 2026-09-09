package gateway

import (
	"context"
	"testing"

	imv1 "goim/api/proto/im/v1"
)

func TestGatewayDeliveryEnqueuesMessageFrame(t *testing.T) {
	manager := NewManager()
	connection := NewConnection("connection-1", newTestWire(), 1, realClock{})
	if err := manager.Register(7, connection); err != nil { t.Fatalf("Register() error = %v", err) }

	_, err := NewGRPCServer(manager).DeliverMessage(context.Background(), &imv1.DeliverMessageRequest{MessageId: 10, ConversationId: 9, Sequence: 2, SenderId: 1, RecipientId: 7, Content: "hello"})
	if err != nil { t.Fatalf("DeliverMessage() error = %v", err) }
	if got := <-connection.outbound; got.MessageID != 10 || got.ConversationID != 9 || got.SenderID != 1 || got.Content != "hello" { t.Fatalf("frame = %+v", got) }
}
