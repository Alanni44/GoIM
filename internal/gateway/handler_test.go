package gateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"google.golang.org/grpc"

	imv1 "goim/api/proto/im/v1"
	"goim/internal/auth"
	"goim/internal/conversation"
	transportws "goim/internal/transport/ws"
)

func TestHandlerDeletesPresenceAfterLastLocalConnectionCloses(t *testing.T) {
	manager := NewManager()
	tokens := auth.NewTokenManager("test-secret", time.Hour)
	token, err := tokens.Issue(7)
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	presence := &presenceObserver{deleteCalls: make(chan struct{}, 2)}
	server := newGatewayServer(NewHandler(manager, tokens, HandlerOptions{
		CheckOrigin: func(*http.Request) bool { return true },
		Presence:    presence,
		GatewayID:   "gateway-1",
	}))
	defer server.Close()

	first := dialGateway(t, server.URL, token)
	second := dialGateway(t, server.URL, token)
	waitFor(t, time.Second, func() bool { return presence.SetCalls() == 2 })
	if err := first.Close(); err != nil {
		t.Fatalf("first.Close() error = %v", err)
	}
	select {
	case <-presence.deleteCalls:
		t.Fatal("first local connection deleted the shared presence route")
	case <-time.After(100 * time.Millisecond):
	}
	if err := second.Close(); err != nil {
		t.Fatalf("second.Close() error = %v", err)
	}
	select {
	case <-presence.deleteCalls:
	case <-time.After(time.Second):
		t.Fatal("last local connection did not delete presence")
	}
}

type presenceObserver struct {
	mu          sync.Mutex
	setCalls    int
	deleteCalls chan struct{}
}

func (p *presenceObserver) Set(context.Context, string, string, time.Duration) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.setCalls++
	return nil
}

func (*presenceObserver) Get(context.Context, string) (string, bool, error) { return "", false, nil }

func (*presenceObserver) RenewIfOwned(context.Context, string, string, time.Duration) error {
	return nil
}

func (p *presenceObserver) DeleteIfOwned(context.Context, string, string) error {
	p.deleteCalls <- struct{}{}
	return nil
}

func (p *presenceObserver) SetCalls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.setCalls
}

func waitFor(t *testing.T, timeout time.Duration, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("condition was not met before timeout")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestSendFrameWritesACKFromMessageService(t *testing.T) {
	manager := NewManager()
	tokens := auth.NewTokenManager("test-secret", time.Hour)
	token, err := tokens.Issue(7)
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	messages := &fakeMessageClient{response: &imv1.SendMessageResponse{MessageId: 101, Sequence: 7}}
	server := newGatewayServer(NewHandler(manager, tokens, HandlerOptions{
		CheckOrigin:   func(*http.Request) bool { return true },
		MessageClient: messages,
	}))
	defer server.Close()

	conn := dialGateway(t, server.URL, token)
	defer conn.Close()
	if err := conn.WriteJSON(transportws.Frame{Type: transportws.TypeSend, ClientMessageID: "c-1", ConversationID: 9, Content: "hi"}); err != nil {
		t.Fatalf("WriteJSON() error = %v", err)
	}
	var frame transportws.MessageFrame
	if err := conn.ReadJSON(&frame); err != nil {
		t.Fatalf("ReadJSON() error = %v", err)
	}
	if frame.Type != transportws.TypeACK || frame.ClientMessageID != "c-1" || frame.MessageID != 101 || frame.Sequence != 7 {
		t.Fatalf("frame = %#v, want ACK c-1 101 7", frame)
	}
	request := messages.request
	if request == nil || request.GetSenderId() != 7 || request.GetClientMessageId() != "c-1" || request.GetConversationId() != 9 || request.GetContent() != "hi" {
		t.Fatalf("SendMessage() request = %#v", request)
	}
}

func TestSendFrameWritesRetryableErrorWhenMessageServiceFails(t *testing.T) {
	tokens := auth.NewTokenManager("test-secret", time.Hour)
	token, err := tokens.Issue(7)
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	server := newGatewayServer(NewHandler(NewManager(), tokens, HandlerOptions{
		CheckOrigin:   func(*http.Request) bool { return true },
		MessageClient: &fakeMessageClient{err: context.DeadlineExceeded},
	}))
	defer server.Close()

	conn := dialGateway(t, server.URL, token)
	defer conn.Close()
	if err := conn.WriteJSON(transportws.Frame{Type: transportws.TypeSend, ClientMessageID: "c-1", ConversationID: 9, Content: "hi"}); err != nil {
		t.Fatalf("WriteJSON() error = %v", err)
	}
	var frame transportws.MessageFrame
	if err := conn.ReadJSON(&frame); err != nil {
		t.Fatalf("ReadJSON() error = %v", err)
	}
	if frame.Type != transportws.TypeError || !frame.Retryable || frame.ClientMessageID != "c-1" {
		t.Fatalf("frame = %#v, want retryable ERROR for c-1", frame)
	}
}

func TestSyncFrameStreamsAuthorizedHistoryInSequenceOrder(t *testing.T) {
	tokens := auth.NewTokenManager("test-secret", time.Hour)
	token, err := tokens.Issue(7)
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	history := &syncConversationRepository{messages: []conversation.Message{
		{ID: 12, ConversationID: 9, Sequence: 2, SenderID: 8, Content: "second"},
		{ID: 11, ConversationID: 9, Sequence: 1, SenderID: 7, Content: "first"},
	}}
	server := newGatewayServer(NewHandler(NewManager(), tokens, HandlerOptions{
		CheckOrigin:         func(*http.Request) bool { return true },
		ConversationService: conversation.NewService(history),
	}))
	defer server.Close()

	conn := dialGateway(t, server.URL, token)
	defer conn.Close()
	if err := conn.WriteJSON(transportws.Frame{Type: transportws.TypeSync, ConversationID: 9}); err != nil {
		t.Fatalf("WriteJSON() error = %v", err)
	}
	for _, want := range []struct {
		sequence uint64
		content  string
	}{{1, "first"}, {2, "second"}} {
		var frame transportws.MessageFrame
		if err := conn.ReadJSON(&frame); err != nil {
			t.Fatalf("ReadJSON() error = %v", err)
		}
		if frame.Type != transportws.TypeMessage || frame.Sequence != want.sequence || frame.Content != want.content || frame.ConversationID != 9 {
			t.Fatalf("frame = %#v, want ordered history message sequence=%d content=%q", frame, want.sequence, want.content)
		}
	}
}

type fakeMessageClient struct {
	response *imv1.SendMessageResponse
	err      error
	request  *imv1.SendMessageRequest
}

type syncConversationRepository struct {
	messages []conversation.Message
}

func (*syncConversationRepository) FindOrCreateDirect(context.Context, string, uint64, uint64) (conversation.Conversation, error) {
	return conversation.Conversation{}, errors.New("not implemented")
}

func (*syncConversationRepository) CreateGroup(context.Context, uint64, []uint64) (conversation.Conversation, error) {
	return conversation.Conversation{}, errors.New("not implemented")
}

func (*syncConversationRepository) Conversation(context.Context, uint64) (conversation.Conversation, error) {
	return conversation.Conversation{}, errors.New("not implemented")
}

func (*syncConversationRepository) MemberRole(context.Context, uint64, uint64) (conversation.Role, error) {
	return conversation.RoleMember, nil
}

func (*syncConversationRepository) AddMember(context.Context, uint64, uint64, conversation.Role) error {
	return errors.New("not implemented")
}

func (r *syncConversationRepository) ListMessages(context.Context, uint64, uint64, int) ([]conversation.Message, error) {
	return append([]conversation.Message(nil), r.messages...), nil
}

func (*syncConversationRepository) UpdateLastReadSequence(context.Context, uint64, uint64, uint64) (uint64, error) {
	return 0, errors.New("not implemented")
}

func (*syncConversationRepository) ReadState(context.Context, uint64) (conversation.ReadState, error) {
	return conversation.ReadState{}, errors.New("not implemented")
}

func (f *fakeMessageClient) SendMessage(_ context.Context, request *imv1.SendMessageRequest, _ ...grpc.CallOption) (*imv1.SendMessageResponse, error) {
	f.request = request
	return f.response, f.err
}

func TestHandlerAuthenticatesUpgradeAndDeliversMessage(t *testing.T) {
	manager := NewManager()
	tokens := auth.NewTokenManager("test-secret", time.Hour)
	token, err := tokens.Issue(7)
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	server := newGatewayServer(NewHandler(manager, tokens, HandlerOptions{CheckOrigin: func(*http.Request) bool { return true }}))
	defer server.Close()

	conn := dialGateway(t, server.URL, token)
	defer conn.Close()
	if err := deliverEventually(manager, 7, transportws.MessageFrame{Type: transportws.TypeMessage, MessageID: 12}); err != nil {
		t.Fatalf("Deliver() error = %v", err)
	}
	var frame transportws.MessageFrame
	if err := conn.ReadJSON(&frame); err != nil {
		t.Fatalf("ReadJSON() error = %v", err)
	}
	if frame.Type != transportws.TypeMessage || frame.MessageID != 12 {
		t.Fatalf("frame = %#v, want MESSAGE 12", frame)
	}
}

func TestHandlerRejectsUnauthenticatedUpgrade(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.NoRoute(NewHandler(NewManager(), auth.NewTokenManager("test-secret", time.Hour), HandlerOptions{CheckOrigin: func(*http.Request) bool { return true }}))
	server := httptest.NewServer(router)
	defer server.Close()

	_, response, err := websocket.DefaultDialer.Dial(websocketURL(server.URL), nil)
	if err == nil {
		t.Fatal("Dial() error = nil, want unauthorized upgrade rejection")
	}
	if response == nil || response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("response = %#v, want HTTP 401", response)
	}
}

func TestHandlerRespondsToPing(t *testing.T) {
	manager := NewManager()
	tokens := auth.NewTokenManager("test-secret", time.Hour)
	token, err := tokens.Issue(7)
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	server := newGatewayServer(NewHandler(manager, tokens, HandlerOptions{CheckOrigin: func(*http.Request) bool { return true }}))
	defer server.Close()

	conn := dialGateway(t, server.URL, token)
	defer conn.Close()
	if err := conn.WriteJSON(transportws.Frame{Type: transportws.TypePing}); err != nil {
		t.Fatalf("WriteJSON() error = %v", err)
	}
	var frame transportws.MessageFrame
	if err := conn.ReadJSON(&frame); err != nil {
		t.Fatalf("ReadJSON() error = %v", err)
	}
	if frame.Type != transportws.TypePong {
		t.Fatalf("frame.Type = %q, want PONG", frame.Type)
	}
}

func dialGateway(t *testing.T, serverURL, token string) *websocket.Conn {
	t.Helper()
	conn, response, err := websocket.DefaultDialer.Dial(websocketURL(serverURL), http.Header{"Authorization": {"Bearer " + token}})
	if err != nil {
		if response != nil {
			t.Fatalf("Dial() error = %v, HTTP status = %d", err, response.StatusCode)
		}
		t.Fatalf("Dial() error = %v", err)
	}
	return conn
}

func newGatewayServer(handler gin.HandlerFunc) *httptest.Server {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.NoRoute(handler)
	return httptest.NewServer(router)
}

func websocketURL(serverURL string) string {
	parsed, _ := url.Parse(serverURL)
	parsed.Scheme = strings.Replace(parsed.Scheme, "http", "ws", 1)
	return parsed.String()
}

func deliverEventually(manager *Manager, userID uint64, frame transportws.MessageFrame) error {
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		err := manager.Deliver(userID, frame)
		if !errors.Is(err, ErrNotConnected) {
			return err
		}
		select {
		case <-deadline.C:
			return err
		case <-ticker.C:
		}
	}
}
func (r *syncConversationRepository) MemberHistoryBoundary(context.Context, uint64, uint64) (uint64, error) {
	return 0, nil
}

func (r *syncConversationRepository) ListUserConversations(context.Context, uint64) ([]conversation.Summary, error) {
	return nil, nil
}
