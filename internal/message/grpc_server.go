package message

import (
	"context"
	"errors"

	imv1 "goim/api/proto/im/v1"
	"goim/internal/conversation"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type GRPCServer struct {
	imv1.UnimplementedMessageServiceServer
	service *Service
}

func NewGRPCServer(service *Service) *GRPCServer { return &GRPCServer{service: service} }
func (s *GRPCServer) SendMessage(ctx context.Context, req *imv1.SendMessageRequest) (*imv1.SendMessageResponse, error) {
	if req.GetSenderId() == 0 || req.GetConversationId() == 0 || req.GetClientMessageId() == "" || req.GetContent() == "" {
		return nil, status.Error(codes.InvalidArgument, "sender_id, conversation_id, client_message_id and content are required")
	}
	result, err := s.service.Send(ctx, req.GetSenderId(), req.GetClientMessageId(), req.GetConversationId(), req.GetContent())
	if errors.Is(err, ErrInvalidMessage) {
		return nil, status.Error(codes.InvalidArgument, "invalid message fields or lengths")
	}
	if errors.Is(err, ErrIdempotencyConflict) {
		return nil, status.Error(codes.AlreadyExists, "client message ID used for a different request")
	}
	if errors.Is(err, conversation.ErrNotMember) {
		return nil, status.Error(codes.PermissionDenied, "not a conversation member")
	}
	if err != nil {
		return nil, status.Error(codes.Internal, "send message")
	}
	return &imv1.SendMessageResponse{MessageId: result.MessageID, Sequence: result.Sequence, Duplicate: result.Duplicate}, nil
}
