package gateway

import (
	"context"
	"errors"
	"net"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"goim/internal/auth"
	"goim/internal/conversation"
	"goim/internal/presence"
	ws "goim/internal/transport/ws"
)

func TestExpiredPresenceClosesSocketAndReconnectRestoresRoute(t *testing.T) {
	tokens := auth.NewTokenManager("test", time.Hour)
	token, _ := tokens.Issue(7)
	repo := presence.NewRepository(presence.NewMemoryStore())
	manager := NewManager()
	server := httptest.NewServer(NewHandler(manager, tokens, HandlerOptions{Presence: repo, GatewayID: "gateway", HeartbeatInterval: 10 * time.Millisecond}))
	defer server.Close()
	conn := dialGateway(t, server.URL, token)
	defer conn.Close()
	waitFor(t, time.Second, func() bool { _, ok, _ := repo.Get(context.Background(), "7"); return ok })
	// Simulate a TTL expiry after a Redis outage or a paused gateway.
	if err := repo.Set(context.Background(), "7", "gateway", -time.Second); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	_, _, err := conn.ReadMessage()
	if !websocket.IsCloseError(err, websocket.CloseGoingAway) {
		t.Fatalf("unroutable socket not closed: %v", err)
	}
	reconnected := dialGateway(t, server.URL, token)
	defer reconnected.Close()
	waitFor(t, time.Second, func() bool { got, ok, _ := repo.Get(context.Background(), "7"); return ok && got == "gateway" })
	if err := reconnected.WriteJSON(ws.Frame{Type: ws.TypePing}); err != nil {
		t.Fatal(err)
	}
	_ = reconnected.SetReadDeadline(time.Now().Add(time.Second))
	var pong ws.MessageFrame
	if err := reconnected.ReadJSON(&pong); err != nil || pong.Type != ws.TypePong {
		t.Fatalf("recovered socket: %+v %v", pong, err)
	}
}

func TestHandlerRejectsOversizeWireMessage(t *testing.T) {
	tokens := auth.NewTokenManager("test", time.Hour)
	token, _ := tokens.Issue(7)
	server := httptest.NewServer(NewHandler(NewManager(), tokens, HandlerOptions{MaxContentBytes: 16}))
	defer server.Close()
	conn := dialGateway(t, server.URL, token)
	defer conn.Close()
	_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"PING","padding":"`+strings.Repeat("x", 16384)+`"}`))
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	_, _, err := conn.ReadMessage()
	// Windows may reset a socket closed with unread oversized bytes, discarding
	// the close-control frame. A timeout means the frame was incorrectly kept.
	var networkError *net.OpError
	if !websocket.IsCloseError(err, websocket.CloseMessageTooBig) && !(errors.As(err, &networkError) && !networkError.Timeout()) {
		t.Fatalf("read error = %v, want immediate wire-limit rejection", err)
	}
}

func TestSyncWaitsForQueueCapacity(t *testing.T) {
	history := &syncConversationRepository{}
	for i := range 100 {
		history.messages = append(history.messages, conversation.Message{ID: uint64(i + 1), ConversationID: 9, Sequence: uint64(i + 1), Content: "history"})
	}
	h := NewHandler(NewManager(), nil, HandlerOptions{ConversationService: conversation.NewService(history)}).(*handler)
	conn := NewConnection("sync", nil, 2, realClock{})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- h.sync(ctx, 7, conn, ws.Frame{ConversationID: 9}) }()
	for i := uint64(1); i <= 100; i++ {
		select {
		case f := <-conn.outbound:
			if f.Sequence != i {
				t.Fatalf("sequence=%d want %d", f.Sequence, i)
			}
			time.Sleep(time.Millisecond)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

type delayedReaderWire struct {
	*testWire
	release chan struct{}
}

func (w *delayedReaderWire) ReadMessage() ([]byte, error) {
	w.readStarted <- struct{}{}
	<-w.closed
	<-w.release
	return nil, errors.New("closed")
}

func TestShutdownWaitsForConnectionWorkers(t *testing.T) {
	manager := NewManager()
	wire := &delayedReaderWire{testWire: newTestWire(), release: make(chan struct{})}
	conn := NewConnection("workers", wire, 1, realClock{})
	if err := manager.Register(7, conn); err != nil {
		t.Fatal(err)
	}
	go conn.Run(context.Background())
	<-wire.readStarted
	done := make(chan error, 1)
	go func() { done <- manager.ShutdownAndWait(context.Background()) }()
	<-wire.closed
	select {
	case err := <-done:
		close(wire.release)
		t.Fatalf("shutdown returned with active reader: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(wire.release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown did not finish")
	}
}

func TestHandlerSharesHeartbeatWorker(t *testing.T) {
	tokens := auth.NewTokenManager("test", time.Hour)
	token, _ := tokens.Issue(7)
	manager := NewManager()
	server := httptest.NewServer(NewHandler(manager, tokens, HandlerOptions{}))
	defer server.Close()
	baseline := runtime.NumGoroutine()
	const count = 48
	var conns []*websocket.Conn
	defer func() {
		for _, conn := range conns {
			conn.Close()
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = manager.ShutdownAndWait(ctx)
	}()
	for range count {
		conns = append(conns, dialGateway(t, server.URL, token))
	}
	time.Sleep(100 * time.Millisecond)
	if delta := runtime.NumGoroutine() - baseline; delta > 3*count+20 {
		t.Fatalf("%d goroutines for %d sockets; want shared heartbeat plus reader, writer and handler per socket", delta, count)
	}
}
