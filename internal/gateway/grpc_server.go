package gateway

import (
	"context"

	imv1 "goim/api/proto/im/v1"
	"goim/internal/transport/ws"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

type GRPCServer struct { imv1.UnimplementedGatewayDeliveryServer; manager *Manager }
func NewGRPCServer(manager *Manager) *GRPCServer { return &GRPCServer{manager:manager} }
func (s *GRPCServer) DeliverMessage(_ context.Context, req *imv1.DeliverMessageRequest) (*emptypb.Empty, error) {
	if req.GetMessageId() == 0 || req.GetConversationId() == 0 || req.GetRecipientId() == 0 { return nil, status.Error(codes.InvalidArgument, "message_id, conversation_id and recipient_id are required") }
	if err := s.manager.Deliver(req.GetRecipientId(), ws.MessageFrame{Type:ws.TypeMessage, MessageID:req.GetMessageId(), ConversationID:req.GetConversationId(), Sequence:req.GetSequence(), SenderID:req.GetSenderId(), Content:req.GetContent()}); err != nil { return nil, status.Error(codes.Unavailable, "recipient not connected") }
	return &emptypb.Empty{}, nil
}
