package gateway

import (
	"goim/internal/auth"
	transportws "goim/internal/transport/ws"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"testing"
	"time"
)

func TestSendDoesNotRetryPermanentRPCFailures(t *testing.T) {
	for _, code := range []codes.Code{codes.PermissionDenied, codes.InvalidArgument, codes.AlreadyExists} {
		t.Run(code.String(), func(t *testing.T) {
			tokens := auth.NewTokenManager("secret", time.Hour)
			token, _ := tokens.Issue(7)
			server := newGatewayServer(NewHandler(NewManager(), tokens, HandlerOptions{MessageClient: &fakeMessageClient{err: status.Error(code, "permanent")}}))
			defer server.Close()
			conn := dialGateway(t, server.URL, token)
			defer conn.Close()
			conn.SetReadDeadline(time.Now().Add(time.Second))
			if err := conn.WriteJSON(transportws.Frame{Type: transportws.TypeSend, ClientMessageID: "key", ConversationID: 9, Content: "hello"}); err != nil {
				t.Fatal(err)
			}
			var frame transportws.MessageFrame
			if err := conn.ReadJSON(&frame); err != nil {
				t.Fatal(err)
			}
			if frame.Type != transportws.TypeError || frame.Retryable {
				t.Fatalf("frame=%+v", frame)
			}
		})
	}
}
