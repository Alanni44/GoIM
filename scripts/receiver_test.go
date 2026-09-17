package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestLoadAwaitsRecipientReadinessAndDrainsAsyncDeliveries(t *testing.T) {
	endpoint, early, closed := loadServer(t, true)
	var measurements stats
	err := runLoad(loadOptions{Endpoint: endpoint + "/sender", Token: "sender", ReceiverURL: endpoint + "/receiver", ReceiverToken: "receiver", ConversationID: 9, Count: 3, Concurrency: 2, Timeout: time.Second}, &measurements)
	if err != nil {
		t.Fatal(err)
	}
	ack, received, _, _ := measurements.snapshot()
	if early.Load() || ack != 3 || received != 3 {
		t.Fatalf("early=%t acknowledged=%d received=%d", early.Load(), ack, received)
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("receiver connection was not closed/joined")
	}
}

func TestLoadDrainDeadlineClosesAndJoinsRecipient(t *testing.T) {
	endpoint, _, closed := loadServer(t, false)
	var measurements stats
	err := runLoad(loadOptions{Endpoint: endpoint + "/sender", Token: "sender", ReceiverURL: endpoint + "/receiver", ReceiverToken: "receiver", ConversationID: 9, Count: 1, Concurrency: 1, Timeout: 100 * time.Millisecond}, &measurements)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("drain=%v, want timeout", err)
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("timed-out receiver was not closed")
	}
}

func TestLoadDoesNotSendWhenRecipientHandshakeFails(t *testing.T) {
	var sends atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sender" {
			sends.Add(1)
		}
		http.Error(w, "unauthorized", 401)
	}))
	defer server.Close()
	endpoint := strings.Replace(server.URL, "http", "ws", 1)
	err := runLoad(loadOptions{Endpoint: endpoint + "/sender", Token: "sender", ReceiverURL: endpoint + "/receiver", ReceiverToken: "bad", ConversationID: 9, Count: 1, Concurrency: 1, Timeout: time.Second}, &stats{})
	if err == nil || sends.Load() != 0 {
		t.Fatalf("err=%v sends=%d", err, sends.Load())
	}
}

func loadServer(t *testing.T, deliver bool) (string, *atomic.Bool, <-chan struct{}) {
	t.Helper()
	var early atomic.Bool
	var ids atomic.Uint64
	ready := make(chan struct{})
	closed := make(chan struct{})
	stop := make(chan struct{})
	deliveries := make(chan uint64, 10)
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var frame clientFrame
		if err := conn.ReadJSON(&frame); err != nil {
			return
		}
		if r.URL.Path == "/receiver" {
			if frame.Type != "PING" {
				return
			}
			time.Sleep(30 * time.Millisecond)
			close(ready)
			if conn.WriteJSON(serverFrame{Type: "PONG"}) != nil {
				return
			}
			go func() {
				defer close(closed)
				for {
					if _, _, err := conn.ReadMessage(); err != nil {
						return
					}
				}
			}()
			for {
				select {
				case <-stop:
					return
				case id := <-deliveries:
					if deliver {
						time.Sleep(30 * time.Millisecond)
						if conn.WriteJSON(serverFrame{Type: "MESSAGE", MessageID: id}) != nil {
							return
						}
					}
				}
			}
		}
		select {
		case <-ready:
		default:
			early.Store(true)
		}
		id := ids.Add(1)
		_ = conn.WriteJSON(serverFrame{Type: "ACK", MessageID: id})
		deliveries <- id
	}))
	t.Cleanup(func() { close(stop); server.Close() })
	return strings.Replace(server.URL, "http", "ws", 1), &early, closed
}
