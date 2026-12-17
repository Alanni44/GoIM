package message

import (
	"context"
	imv1 "goim/api/proto/im/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"strings"
	"testing"
)

func TestSendRejectsValuesThatCannotBeStored(t *testing.T) {
	for _, tc := range []struct{ key, body string }{{strings.Repeat("x", 192), "hi"}, {"key", strings.Repeat("x", 65536)}, {"key", "  "}} {
		store := newMemoryStore()
		_, err := NewService(store).Send(context.Background(), 1, tc.key, 1, tc.body)
		if err == nil || len(store.results) != 0 {
			t.Errorf("invalid request accepted key length=%d body length=%d", len(tc.key), len(tc.body))
		}
		_, err = NewGRPCServer(NewService(store)).SendMessage(context.Background(), &imv1.SendMessageRequest{SenderId: 1, ConversationId: 1, ClientMessageId: tc.key, Content: tc.body})
		if status.Code(err) != codes.InvalidArgument {
			t.Errorf("code=%v want InvalidArgument", status.Code(err))
		}
	}
}
