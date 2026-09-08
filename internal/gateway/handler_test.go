package gateway

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"goim/internal/auth"
	transportws "goim/internal/transport/ws"
)

func TestHandlerAuthenticatesUpgradeAndDeliversMessage(t *testing.T) {
	manager := NewManager()
	tokens := auth.NewTokenManager("test-secret", time.Hour)
	token, err := tokens.Issue(7)
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	server := httptest.NewServer(NewHandler(manager, tokens, HandlerOptions{CheckOrigin: func(*http.Request) bool { return true }}))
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
	server := httptest.NewServer(NewHandler(NewManager(), auth.NewTokenManager("test-secret", time.Hour), HandlerOptions{CheckOrigin: func(*http.Request) bool { return true }}))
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
	server := httptest.NewServer(NewHandler(manager, tokens, HandlerOptions{CheckOrigin: func(*http.Request) bool { return true }}))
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
