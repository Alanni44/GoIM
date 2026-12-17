package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	transportws "goim/internal/transport/ws"
)

func TestPeerWritesValidClientProtocolAndMatchesACK(t *testing.T) {
	errors := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			errors <- err
			return
		}
		defer conn.Close()
		for i := 0; i < 2; i++ {
			_, body, err := conn.ReadMessage()
			if err != nil {
				errors <- err
				return
			}
			request, err := transportws.ValidateClientFrame(body, 65535)
			if err != nil {
				errors <- err
				return
			}
			response := frame{Type: "PONG"}
			if request.Type == transportws.TypeSend {
				response = frame{Type: "ACK", ClientID: request.ClientMessageID, MessageID: 42, Sequence: 1}
			}
			if err := conn.WriteJSON(response); err != nil {
				errors <- err
				return
			}
		}
		errors <- nil
	}))
	defer server.Close()
	p, err := connect("ws"+strings.TrimPrefix(server.URL, "http"), "test-token", false)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	ack, _, err := p.send(7, "client-1", "hello")
	if err != nil {
		t.Fatal(err)
	}
	if ack.MessageID != 42 || ack.Sequence != 1 {
		t.Fatalf("wrong ACK: %+v", ack)
	}
	if err := <-errors; err != nil {
		t.Fatal(err)
	}
}

func TestQuantilesUseNearestRankAndMilliseconds(t *testing.T) {
	got := quantiles([]time.Duration{4 * time.Millisecond, time.Millisecond, 3 * time.Millisecond, 2 * time.Millisecond})
	if got["p50_ms"] != 2 || got["p95_ms"] != 4 || got["p99_ms"] != 4 {
		t.Fatalf("quantiles=%v", got)
	}
}
