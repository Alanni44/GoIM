// Command load sends WebSocket messages and prints acknowledgement latency and
// delivery counters. It is intentionally a client-only tool: start the stack
// separately, then provide gateway URLs and bearer tokens.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type clientFrame struct {
	Type            string `json:"type"`
	ClientMessageID string `json:"client_message_id,omitempty"`
	ConversationID  uint64 `json:"conversation_id,omitempty"`
	Content         string `json:"content,omitempty"`
}

type serverFrame struct {
	Type      string `json:"type"`
	MessageID uint64 `json:"message_id"`
}

type stats struct {
	mu           sync.Mutex
	acknowledged int
	received     int
	duplicates   int
	latencies    []time.Duration
	messageIDs   map[uint64]struct{}
	ackIDs       map[uint64]struct{}
}

func (s *stats) recordAck(latency time.Duration, duplicate bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.acknowledged++
	if duplicate {
		s.duplicates++
	}
	s.latencies = append(s.latencies, latency)
}

func (s *stats) recordReceived(messageID uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.received++
	if s.messageIDs == nil {
		s.messageIDs = make(map[uint64]struct{})
	}
	if _, exists := s.messageIDs[messageID]; exists {
		s.duplicates++
	}
	s.messageIDs[messageID] = struct{}{}
}

func (s *stats) snapshot() (acknowledged, received, duplicates int, latencies []time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.acknowledged, s.received, s.duplicates, append([]time.Duration(nil), s.latencies...)
}

func (s *stats) recordAckID(messageID uint64, latency time.Duration) {
	s.recordAck(latency, false)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ackIDs == nil {
		s.ackIDs = make(map[uint64]struct{})
	}
	s.ackIDs[messageID] = struct{}{}
}

func (s *stats) deliveriesComplete() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.ackIDs {
		if _, ok := s.messageIDs[id]; !ok {
			return false
		}
	}
	return true
}

func percentile(values []time.Duration, percent int) time.Duration {
	if len(values) == 0 {
		return 0
	}
	copyValues := append([]time.Duration(nil), values...)
	sort.Slice(copyValues, func(i, j int) bool { return copyValues[i] < copyValues[j] })
	rank := (len(copyValues)*percent + 99) / 100
	if rank < 1 {
		rank = 1
	}
	return copyValues[rank-1]
}

func main() {
	endpoint := flag.String("url", "", "sender WebSocket URL (ws://host/path)")
	token := flag.String("token", "", "sender bearer token")
	conversationID := flag.Uint64("conversation", 0, "conversation ID")
	count := flag.Int("count", 100, "number of SEND frames")
	concurrency := flag.Int("concurrency", 1, "simultaneous sender connections")
	timeout := flag.Duration("timeout", 5*time.Second, "handshake/ACK timeout and final recipient delivery drain timeout")
	receiverURL := flag.String("receiver-url", "", "optional recipient WebSocket URL for MESSAGE counts")
	receiverToken := flag.String("receiver-token", "", "optional recipient bearer token")
	flag.Parse()
	if *endpoint == "" || *token == "" || *conversationID == 0 || *count < 1 || *concurrency < 1 {
		flag.Usage()
		return
	}
	if _, err := url.ParseRequestURI(*endpoint); err != nil {
		fmt.Printf("invalid -url: %v\n", err)
		return
	}

	var measurements stats
	err := runLoad(loadOptions{Endpoint: *endpoint, Token: *token, ConversationID: *conversationID, Count: *count, Concurrency: *concurrency, Timeout: *timeout, ReceiverURL: *receiverURL, ReceiverToken: *receiverToken}, &measurements)

	acknowledged, received, duplicates, latencies := measurements.snapshot()
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	fmt.Printf("attempted=%d acknowledged=%d received=%d duplicates=%d p50_ack=%s p95_ack=%s p99_ack=%s heap_alloc_bytes=%d\n",
		*count, acknowledged, received, duplicates, percentile(latencies, 50), percentile(latencies, 95), percentile(latencies, 99), memory.HeapAlloc)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load incomplete: %v\n", err)
		os.Exit(1)
	}
}

type loadOptions struct {
	Endpoint, Token, ReceiverURL, ReceiverToken string
	ConversationID                              uint64
	Count, Concurrency                          int
	Timeout                                     time.Duration
}

func runLoad(options loadOptions, measurements *stats) error {
	if options.Count < 1 || options.Concurrency < 1 || options.Timeout <= 0 {
		return errors.New("count, concurrency and timeout must be positive")
	}
	if (options.ReceiverURL == "") != (options.ReceiverToken == "") {
		return errors.New("receiver URL and token must both be supplied")
	}
	var receiver *loadReceiver
	if options.ReceiverURL != "" {
		var err error
		receiver, err = startReceiver(options.ReceiverURL, options.ReceiverToken, options.Timeout, measurements)
		if err != nil {
			return fmt.Errorf("recipient readiness: %w", err)
		}
		defer receiver.closeAndWait()
	}
	runID := newRunID()
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range options.Concurrency {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := range jobs {
				send(options.Endpoint, options.Token, options.ConversationID, runID, index, options.Timeout, measurements)
			}
		}()
	}
	for index := range options.Count {
		jobs <- index
	}
	close(jobs)
	workers.Wait()
	if receiver != nil {
		if err := receiver.drain(options.Timeout, measurements); err != nil {
			return fmt.Errorf("recipient delivery drain: %w", err)
		}
	}
	acknowledged, _, _, _ := measurements.snapshot()
	if acknowledged != options.Count {
		return fmt.Errorf("acknowledged %d of %d sends", acknowledged, options.Count)
	}
	return nil
}

func newRunID() string {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		panic(fmt.Errorf("allocate load run ID: %w", err))
	}
	return hex.EncodeToString(id[:])
}

func send(endpoint, token string, conversationID uint64, runID string, index int, timeout time.Duration, measurements *stats) {
	dialer := websocket.Dialer{HandshakeTimeout: timeout}
	connection, _, err := dialer.Dial(endpoint, map[string][]string{"Authorization": {"Bearer " + token}})
	if err != nil {
		return
	}
	defer connection.Close()
	started := time.Now()
	_ = connection.SetWriteDeadline(started.Add(timeout))
	if err := connection.WriteJSON(clientFrame{Type: "SEND", ClientMessageID: fmt.Sprintf("load-%s-%d", runID, index), ConversationID: conversationID, Content: "load"}); err != nil {
		return
	}
	_ = connection.SetReadDeadline(time.Now().Add(timeout))
	for {
		var frame serverFrame
		if err := connection.ReadJSON(&frame); err != nil {
			return
		}
		if frame.Type == "ACK" && frame.MessageID != 0 {
			measurements.recordAckID(frame.MessageID, time.Since(started))
			return
		}
	}
}

type loadReceiver struct {
	connection                                  *websocket.Conn
	done, updates, stopHeartbeat, heartbeatDone chan struct{}
	err                                         error // read only after done closes
}

func startReceiver(endpoint, token string, timeout time.Duration, measurements *stats) (*loadReceiver, error) {
	dialer := websocket.Dialer{HandshakeTimeout: timeout}
	conn, _, err := dialer.Dial(endpoint, map[string][]string{"Authorization": {"Bearer " + token}})
	if err != nil {
		return nil, err
	}
	// Upgrade alone can precede gateway presence registration. Application PONG
	// proves its read loop is ready before any sender starts.
	_ = conn.SetWriteDeadline(time.Now().Add(timeout))
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	if err := conn.WriteJSON(clientFrame{Type: "PING"}); err != nil {
		conn.Close()
		return nil, err
	}
	for {
		var frame serverFrame
		if err := conn.ReadJSON(&frame); err != nil {
			conn.Close()
			return nil, err
		}
		if frame.Type == "PONG" {
			break
		}
	}
	_ = conn.SetReadDeadline(time.Time{})
	r := &loadReceiver{connection: conn, done: make(chan struct{}), updates: make(chan struct{}, 1), stopHeartbeat: make(chan struct{}), heartbeatDone: make(chan struct{})}
	go func() {
		defer close(r.done)
		for {
			var frame serverFrame
			if err := conn.ReadJSON(&frame); err != nil {
				r.err = err
				return
			}
			if frame.Type == "MESSAGE" {
				measurements.recordReceived(frame.MessageID)
				select {
				case r.updates <- struct{}{}:
				default:
				}
			}
		}
	}()
	go func() {
		defer close(r.heartbeatDone)
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-r.stopHeartbeat:
				return
			case <-r.done:
				return
			case <-ticker.C:
				_ = conn.SetWriteDeadline(time.Now().Add(timeout))
				if conn.WriteJSON(clientFrame{Type: "PING"}) != nil {
					conn.Close()
					return
				}
			}
		}
	}()
	return r, nil
}

func (r *loadReceiver) drain(timeout time.Duration, measurements *stats) error {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for !measurements.deliveriesComplete() {
		select {
		case <-r.updates:
		case <-r.done:
			if measurements.deliveriesComplete() {
				return nil
			}
			return r.err
		case <-timer.C:
			return context.DeadlineExceeded
		}
	}
	return nil
}

func (r *loadReceiver) closeAndWait() {
	close(r.stopHeartbeat)
	_ = r.connection.Close()
	<-r.done
	<-r.heartbeatDone
}
