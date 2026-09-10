// Command load sends WebSocket messages and prints acknowledgement latency and
// delivery counters. It is intentionally a client-only tool: start the stack
// separately, then provide gateway URLs and bearer tokens.
package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"net/url"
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
	timeout := flag.Duration("timeout", 5*time.Second, "per-message acknowledgement timeout")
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
	runID := newRunID()
	var receiverDone chan struct{}
	if *receiverURL != "" && *receiverToken != "" {
		receiverDone = make(chan struct{})
		go receive(*receiverURL, *receiverToken, *timeout, &measurements, receiverDone)
	}

	jobs := make(chan int)
	var workers sync.WaitGroup
	for worker := 0; worker < *concurrency; worker++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := range jobs {
				send(*endpoint, *token, *conversationID, runID, index, *timeout, &measurements)
			}
		}()
	}
	for index := 0; index < *count; index++ {
		jobs <- index
	}
	close(jobs)
	workers.Wait()
	if receiverDone != nil {
		close(receiverDone)
	}

	acknowledged, received, duplicates, latencies := measurements.snapshot()
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	fmt.Printf("attempted=%d acknowledged=%d received=%d duplicates=%d p50_ack=%s p95_ack=%s p99_ack=%s heap_alloc_bytes=%d\n",
		*count, acknowledged, received, duplicates, percentile(latencies, 50), percentile(latencies, 95), percentile(latencies, 99), memory.HeapAlloc)
}

func newRunID() string {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		panic(fmt.Errorf("allocate load run ID: %w", err))
	}
	return hex.EncodeToString(id[:])
}

func send(endpoint, token string, conversationID uint64, runID string, index int, timeout time.Duration, measurements *stats) {
	connection, _, err := websocket.DefaultDialer.Dial(endpoint, map[string][]string{"Authorization": {"Bearer " + token}})
	if err != nil {
		return
	}
	defer connection.Close()
	started := time.Now()
	if err := connection.WriteJSON(clientFrame{Type: "SEND", ClientMessageID: fmt.Sprintf("load-%s-%d", runID, index), ConversationID: conversationID, Content: "load"}); err != nil {
		return
	}
	_ = connection.SetReadDeadline(time.Now().Add(timeout))
	for {
		var frame serverFrame
		if err := connection.ReadJSON(&frame); err != nil {
			return
		}
		if frame.Type == "ACK" {
			measurements.recordAck(time.Since(started), false)
			return
		}
	}
}

func receive(endpoint, token string, timeout time.Duration, measurements *stats, done <-chan struct{}) {
	connection, _, err := websocket.DefaultDialer.Dial(endpoint, map[string][]string{"Authorization": {"Bearer " + token}})
	if err != nil {
		return
	}
	defer connection.Close()
	for {
		_ = connection.SetReadDeadline(time.Now().Add(timeout))
		var frame serverFrame
		if err := connection.ReadJSON(&frame); err != nil {
			return
		}
		if frame.Type == "MESSAGE" {
			measurements.recordReceived(frame.MessageID)
		}
		select {
		case <-done:
			return
		default:
		}
	}
}
