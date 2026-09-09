package message

import (
	"context"
	"testing"

	imv1 "goim/api/proto/im/v1"
	"goim/internal/conversation"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestSendMessageRejectsNonMember(t *testing.T) {
	server := NewGRPCServer(NewService(errorStore{err: conversation.ErrNotMember}))
	_, err := server.SendMessage(context.Background(), &imv1.SendMessageRequest{SenderId: 1, ConversationId: 2, ClientMessageId: "c-1", Content: "hello"})
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("code = %v, want %v", status.Code(err), codes.PermissionDenied)
	}
}

func TestSendMessageRejectsIncompleteRequest(t *testing.T) {
	server := NewGRPCServer(NewService(errorStore{}))
	_, err := server.SendMessage(context.Background(), &imv1.SendMessageRequest{})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %v, want %v", status.Code(err), codes.InvalidArgument)
	}
}

func TestSendMessageReturnsDuplicateResult(t *testing.T) {
	server := NewGRPCServer(NewService(resultStore{result: Result{MessageID: 101, Sequence: 7, Duplicate: true}}))
	response, err := server.SendMessage(context.Background(), &imv1.SendMessageRequest{SenderId: 1, ConversationId: 2, ClientMessageId: "c-1", Content: "hello"})
	if err != nil {
		t.Fatalf("SendMessage() error = %v", err)
	}
	if response.GetMessageId() != 101 || response.GetSequence() != 7 || !response.GetDuplicate() {
		t.Fatalf("response = %+v, want preserved duplicate result", response)
	}
}

type errorStore struct{ err error }

func (s errorStore) Send(context.Context, uint64, string, uint64, string) (Result, error) {
	return Result{}, s.err
}

type resultStore struct{ result Result }

func (s resultStore) Send(context.Context, uint64, string, uint64, string) (Result, error) {
	return s.result, nil
}
