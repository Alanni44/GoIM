// Command verify measures the normal GoIM endpoints against a disposable stack.
package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/gorilla/websocket"
	"goim/internal/auth"
)

type frame struct {
	Type         string `json:"type"`
	ClientID     string `json:"client_message_id,omitempty"`
	Conversation uint64 `json:"conversation_id,omitempty"`
	MessageID    uint64 `json:"message_id"`
	Sequence     uint64 `json:"sequence,omitempty"`
	Content      string `json:"content,omitempty"`
	Retryable    bool   `json:"retryable,omitempty"`
}

type peer struct {
	conn       *websocket.Conn
	writes     sync.Mutex
	replies    chan frame
	done       chan struct{}
	closed     atomic.Bool
	pongs      atomic.Int64
	mu         sync.Mutex
	arrivals   map[uint64]time.Time
	messages   map[uint64]frame
	duplicates int
	readError  string
}

func connect(endpoint, token string, heartbeat bool) (*peer, error) {
	conn, _, err := (&websocket.Dialer{HandshakeTimeout: 10 * time.Second}).Dial(endpoint, http.Header{"Authorization": []string{"Bearer " + token}})
	if err != nil {
		return nil, err
	}
	p := &peer{conn: conn, replies: make(chan frame, 128), done: make(chan struct{}), arrivals: map[uint64]time.Time{}, messages: map[uint64]frame{}}
	go p.read()
	if heartbeat {
		go p.heartbeat()
	}
	if err := p.write(frame{Type: "PING"}); err != nil {
		p.close()
		return nil, err
	}
	deadline := time.Now().Add(5 * time.Second)
	for p.pongs.Load() == 0 {
		select {
		case <-p.done:
			return nil, fmt.Errorf("closed before readiness PONG")
		case <-time.After(5 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			p.close()
			return nil, fmt.Errorf("readiness timeout")
		}
	}
	return p, nil
}

func (p *peer) read() {
	defer close(p.done)
	for {
		var f frame
		if err := p.conn.ReadJSON(&f); err != nil {
			p.mu.Lock()
			p.readError = err.Error()
			p.mu.Unlock()
			return
		}
		switch f.Type {
		case "PONG":
			p.pongs.Add(1)
		case "ACK", "ERROR":
			select {
			case p.replies <- f:
			case <-time.After(time.Second):
				return
			}
		case "MESSAGE":
			p.mu.Lock()
			if _, exists := p.arrivals[f.MessageID]; exists {
				p.duplicates++
			} else {
				p.arrivals[f.MessageID] = time.Now()
				p.messages[f.MessageID] = f
			}
			p.mu.Unlock()
		}
	}
}

func (p *peer) heartbeat() {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-p.done:
			return
		case <-ticker.C:
			if p.write(frame{Type: "PING"}) != nil {
				return
			}
		}
	}
}

func (p *peer) write(f frame) error {
	p.writes.Lock()
	defer p.writes.Unlock()
	p.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	// Client frames and server frames have different allowed field sets.
	request := struct {
		Type         string `json:"type"`
		ClientID     string `json:"client_message_id,omitempty"`
		Conversation uint64 `json:"conversation_id,omitempty"`
		Content      string `json:"content,omitempty"`
	}{f.Type, f.ClientID, f.Conversation, f.Content}
	return p.conn.WriteJSON(request)
}

func (p *peer) send(conversation uint64, key, content string) (frame, time.Duration, error) {
	start := time.Now()
	if err := p.write(frame{Type: "SEND", ClientID: key, Conversation: conversation, Content: content}); err != nil {
		return frame{}, 0, err
	}
	select {
	case response := <-p.replies:
		if response.ClientID != key {
			return response, time.Since(start), fmt.Errorf("unexpected reply client ID")
		}
		if response.Type != "ACK" {
			return response, time.Since(start), fmt.Errorf("SEND returned %s retryable=%v", response.Type, response.Retryable)
		}
		return response, time.Since(start), nil
	case <-p.done:
		return frame{}, 0, fmt.Errorf("sender connection closed")
	case <-time.After(10 * time.Second):
		return frame{}, 0, fmt.Errorf("ACK timeout")
	}
}

func (p *peer) close() { p.closed.Store(true); p.conn.Close(); <-p.done }
func (p *peer) received(id uint64) (time.Time, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	v, ok := p.arrivals[id]
	return v, ok
}

type runner struct {
	db                             *sql.DB
	api, gw1, gw2, project, prefix string
	tokens                         *auth.TokenManager
	results                        map[string]any
	output                         string
}

func (r *runner) fixture() (uint64, string, error) {
	result, err := r.db.Exec("INSERT INTO users (username,password_hash,display_name) VALUES (?,'fixture-no-login','verification')", fmt.Sprintf("%s-%d", r.prefix, time.Now().UnixNano()))
	if err != nil {
		return 0, "", err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, "", err
	}
	token, err := r.tokens.Issue(uint64(id))
	return uint64(id), token, err
}

func (r *runner) request(token, method, path string, body any, target any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(method, r.api+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("HTTP %s %s: %d %s", method, path, resp.StatusCode, body)
	}
	if target != nil {
		return json.NewDecoder(resp.Body).Decode(target)
	}
	return nil
}

func (r *runner) direct(token string, user uint64) (uint64, error) {
	var response struct {
		Conversation struct {
			ID uint64 `json:"id"`
		} `json:"conversation"`
	}
	err := r.request(token, "POST", "/v1/conversations/direct", map[string]any{"peer_id": user}, &response)
	return response.Conversation.ID, err
}

func metrics(endpoint string) (map[string]float64, error) {
	response, err := (&http.Client{Timeout: 5 * time.Second}).Get(endpoint + "/metrics")
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	result := map[string]float64{}
	for _, line := range strings.Split(string(body), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && !strings.HasPrefix(fields[0], "#") {
			var value float64
			if _, err := fmt.Sscan(fields[1], &value); err == nil {
				result[fields[0]] = value
			}
		}
	}
	return result, nil
}

func docker(args ...string) (string, error) {
	output, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		return string(output), fmt.Errorf("docker %v: %w: %s", args, err, output)
	}
	return string(output), nil
}

func quantiles(samples []time.Duration) map[string]float64 {
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	out := map[string]float64{}
	for _, q := range []int{50, 95, 99} {
		if len(samples) > 0 {
			index := int(math.Ceil(float64(len(samples)*q)/100)) - 1
			out[fmt.Sprint("p", q, "_ms")] = float64(samples[index]) / float64(time.Millisecond)
		}
	}
	return out
}

func (r *runner) save(name string, result any) error {
	r.results[name] = result
	data, err := json.MarshalIndent(r.results, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(r.output, data, 0600); err != nil {
		return err
	}
	progressValue := result
	if values, ok := result.(map[string]any); ok {
		summary := make(map[string]any, len(values))
		for key, value := range values {
			if key != "ack_samples_ms" && key != "delivery_samples" {
				summary[key] = value
			}
		}
		progressValue = summary
	}
	progress, _ := json.Marshal(progressValue)
	fmt.Printf("%s %s\n", name, progress)
	return nil
}

func (r *runner) idle(count int, hold time.Duration) error {
	_, token, err := r.fixture()
	if err != nil {
		return err
	}
	before, err := metrics(strings.Replace(r.gw2, "ws://", "http://", 1))
	if err != nil {
		return err
	}
	peers := make([]*peer, count)
	defer func() {
		for _, p := range peers {
			if p != nil {
				p.close()
			}
		}
	}()
	start := time.Now()
	jobs := make(chan int)
	errs := make(chan error, count)
	var workers sync.WaitGroup
	for i := 0; i < 25; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := range jobs {
				p, err := connect(r.gw2, token, true)
				if err != nil {
					errs <- err
				} else {
					peers[index] = p
				}
			}
		}()
	}
	for i := 0; i < count; i++ {
		jobs <- i
	}
	close(jobs)
	workers.Wait()
	close(errs)
	for err := range errs {
		return err
	}
	setup := time.Since(start)
	time.Sleep(hold)
	active := 0
	pongs := int64(0)
	for _, p := range peers {
		select {
		case <-p.done:
		default:
			active++
		}
		pongs += p.pongs.Load()
	}
	after, err := metrics(strings.Replace(r.gw2, "ws://", "http://", 1))
	if err != nil {
		return err
	}
	stats, err := docker("stats", "--no-stream", "--format", "{{json .}}", r.project+"-gateway-2-1")
	if err != nil {
		return err
	}
	result := map[string]any{"connections": count, "alive_after_hold": active, "hold_seconds": hold.Seconds(), "setup_seconds": setup.Seconds(), "pongs": pongs, "metrics_before": before, "metrics_during": after, "docker_stats": strings.TrimSpace(stats), "passed": active == count && after["gateway_connections_active"] == float64(count)}
	r.save("idle", result)
	if result["passed"] != true {
		return fmt.Errorf("idle connections did not remain live")
	}
	return nil
}

type pair struct {
	sender, receiver *peer
	receiverToken    string
	conversation     uint64
	starts           map[uint64]time.Time
	ackLatencies     []time.Duration
}

func (r *runner) pair() (*pair, error) {
	_, senderToken, err := r.fixture()
	if err != nil {
		return nil, err
	}
	receiverID, receiverToken, err := r.fixture()
	if err != nil {
		return nil, err
	}
	conversation, err := r.direct(senderToken, receiverID)
	if err != nil {
		return nil, err
	}
	sender, err := connect(r.gw1, senderToken, true)
	if err != nil {
		return nil, err
	}
	receiver, err := connect(r.gw2, receiverToken, true)
	if err != nil {
		sender.close()
		return nil, err
	}
	return &pair{sender: sender, receiver: receiver, receiverToken: receiverToken, conversation: conversation, starts: map[uint64]time.Time{}}, nil
}

func (r *runner) load(pairs, messages int, interval time.Duration) error {
	tests := make([]*pair, 0, pairs)
	defer func() {
		for _, p := range tests {
			p.sender.close()
			p.receiver.close()
		}
	}()
	for i := 0; i < pairs; i++ {
		p, err := r.pair()
		if err != nil {
			return err
		}
		tests = append(tests, p)
	}
	var wg sync.WaitGroup
	errs := make(chan error, pairs)
	start := time.Now()
	content := strings.Repeat("x", 256)
	for index, p := range tests {
		wg.Add(1)
		go func(index int, p *pair) {
			defer wg.Done()
			for message := 0; message < messages; message++ {
				target := start.Add(time.Duration(message) * interval)
				if remaining := time.Until(target); remaining > 0 {
					time.Sleep(remaining)
				}
				sent := time.Now()
				ack, latency, err := p.sender.send(p.conversation, fmt.Sprintf("%s-load-%d-%d", r.prefix, index, message), content)
				if err != nil {
					errs <- err
					return
				}
				p.starts[ack.MessageID] = sent
				p.ackLatencies = append(p.ackLatencies, latency)
			}
		}(index, p)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		return err
	}
	sendSeconds := time.Since(start).Seconds()
	deadline := time.Now().Add(4 * time.Minute)
	expected := pairs * messages
	for {
		received := 0
		for _, p := range tests {
			for id := range p.starts {
				if _, ok := p.receiver.received(id); ok {
					received++
				}
			}
		}
		if received == expected {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("delivery drain %d/%d", received, expected)
		}
		time.Sleep(100 * time.Millisecond)
	}
	var ackSamples, deliverySamples []time.Duration
	var samples []map[string]any
	duplicates := 0
	maxArrival := start
	for _, p := range tests {
		ackSamples = append(ackSamples, p.ackLatencies...)
		for id, sent := range p.starts {
			arrived, _ := p.receiver.received(id)
			deliverySamples = append(deliverySamples, arrived.Sub(sent))
			samples = append(samples, map[string]any{"message_id": id, "conversation_id": p.conversation, "send_utc": sent.UTC().Format(time.RFC3339Nano), "received_utc": arrived.UTC().Format(time.RFC3339Nano), "delivery_ms": float64(arrived.Sub(sent)) / float64(time.Millisecond)})
			if arrived.After(maxArrival) {
				maxArrival = arrived
			}
		}
		p.receiver.mu.Lock()
		duplicates += p.receiver.duplicates
		p.receiver.mu.Unlock()
	}
	ackMilliseconds := make([]float64, len(ackSamples))
	for i, value := range ackSamples {
		ackMilliseconds[i] = float64(value) / float64(time.Millisecond)
	}
	return r.save("load", map[string]any{"pairs": pairs, "connections": pairs * 2, "messages": expected, "body_bytes": len(content), "per_sender_interval_seconds": interval.Seconds(), "send_elapsed_seconds": sendSeconds, "end_to_end_elapsed_seconds": maxArrival.Sub(start).Seconds(), "ack_latency": quantiles(ackSamples), "delivery_latency": quantiles(deliverySamples), "ack_samples_ms": ackMilliseconds, "delivery_samples": samples, "ack_count": len(ackSamples), "unique_delivered": len(deliverySamples), "duplicates": duplicates, "passed": len(deliverySamples) == expected})
}

func (r *runner) fault() error {
	p, err := r.pair()
	if err != nil {
		return err
	}
	defer p.sender.close()
	defer p.receiver.close()
	container := r.project + "-kafka-1"
	if _, err := docker("pause", container); err != nil {
		return err
	}
	paused := true
	defer func() {
		if paused {
			docker("unpause", container)
		}
	}()
	start := time.Now()
	var ackSamples []time.Duration
	for i := 0; i < 10; i++ {
		sent := time.Now()
		ack, latency, err := p.sender.send(p.conversation, fmt.Sprintf("%s-fault-%d", r.prefix, i), "during Kafka pause")
		if err != nil {
			return err
		}
		p.starts[ack.MessageID] = sent
		ackSamples = append(ackSamples, latency)
	}
	if delay := 10*time.Second - time.Since(start); delay > 0 {
		time.Sleep(delay)
	}
	var stored, unpublished int
	if err := r.db.QueryRow("SELECT COUNT(*) FROM messages WHERE conversation_id=?", p.conversation).Scan(&stored); err != nil {
		return err
	}
	if err := r.db.QueryRow("SELECT COUNT(*) FROM outbox_events WHERE event_key=? AND published_at IS NULL", fmt.Sprint(p.conversation)).Scan(&unpublished); err != nil {
		return err
	}
	pauseDuration := time.Since(start)
	resume := time.Now()
	if _, err := docker("unpause", container); err != nil {
		return err
	}
	paused = false
	deadline := time.Now().Add(3 * time.Minute)
	lastArrival := resume
	for {
		count := 0
		for id := range p.starts {
			if arrived, ok := p.receiver.received(id); ok {
				count++
				if arrived.After(lastArrival) {
					lastArrival = arrived
				}
			}
		}
		if count == 10 {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("Kafka recovery incomplete: %d/10", count)
		}
		time.Sleep(100 * time.Millisecond)
	}
	var history struct {
		Messages []struct {
			ID       uint64 `json:"id"`
			Sequence uint64 `json:"sequence"`
		} `json:"messages"`
	}
	if err := r.request(p.receiverToken, "GET", fmt.Sprintf("/v1/conversations/%d/messages?after_sequence=0", p.conversation), nil, &history); err != nil {
		return err
	}
	var sequences []uint64
	for _, message := range history.Messages {
		if _, ok := p.starts[message.ID]; !ok {
			return fmt.Errorf("unexpected history identity")
		}
		sequences = append(sequences, message.Sequence)
	}
	syncPeer, err := connect(r.gw2, p.receiverToken, true)
	if err != nil {
		return err
	}
	defer syncPeer.close()
	if err := syncPeer.write(frame{Type: "SYNC", Conversation: p.conversation}); err != nil {
		return err
	}
	syncDeadline := time.Now().Add(10 * time.Second)
	for {
		count := 0
		for id := range p.starts {
			if _, ok := syncPeer.received(id); ok {
				count++
			}
		}
		if count == 10 {
			break
		}
		if time.Now().After(syncDeadline) {
			return fmt.Errorf("WebSocket SYNC incomplete %d/10", count)
		}
		time.Sleep(10 * time.Millisecond)
	}
	passed := stored == 10 && unpublished == 10 && len(sequences) == 10
	for i, seq := range sequences {
		passed = passed && seq == uint64(i+1)
	}
	if err := r.save("kafka_pause", map[string]any{"pause_seconds": pauseDuration.Seconds(), "acked_while_paused": len(ackSamples), "persisted_while_paused": stored, "unpublished_while_paused": unpublished, "ack_latency": quantiles(ackSamples), "unique_recovered": 10, "recovery_seconds": lastArrival.Sub(resume).Seconds(), "http_history_count": len(history.Messages), "websocket_sync_count": 10, "sequences": sequences, "passed": passed}); err != nil {
		return err
	}
	if !passed {
		return fmt.Errorf("fault assertions failed")
	}
	return nil
}

func (r *runner) slow(count int) error {
	_, senderToken, err := r.fixture()
	if err != nil {
		return err
	}
	healthyID, healthyToken, err := r.fixture()
	if err != nil {
		return err
	}
	slowID, slowToken, err := r.fixture()
	if err != nil {
		return err
	}
	var group struct {
		Conversation struct {
			ID uint64 `json:"id"`
		} `json:"conversation"`
	}
	if err := r.request(senderToken, "POST", "/v1/groups", map[string]any{"member_ids": []uint64{healthyID, slowID}}, &group); err != nil {
		return err
	}
	sender, err := connect(r.gw1, senderToken, true)
	if err != nil {
		return err
	}
	defer sender.close()
	healthy, err := connect(r.gw2, healthyToken, true)
	if err != nil {
		return err
	}
	defer healthy.close()
	slow, _, err := websocket.DefaultDialer.Dial(r.gw2, http.Header{"Authorization": []string{"Bearer " + slowToken}})
	if err != nil {
		return err
	}
	defer slow.Close()
	if tcp, ok := slow.UnderlyingConn().(*net.TCPConn); ok {
		tcp.SetReadBuffer(1024)
	}
	// Keep the application heartbeat alive while deliberately never reading data.
	heartbeatDone := make(chan struct{})
	defer close(heartbeatDone)
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-heartbeatDone:
				return
			case <-ticker.C:
				slow.SetWriteDeadline(time.Now().Add(time.Second))
				if slow.WriteJSON(map[string]string{"type": "PING"}) != nil {
					return
				}
			}
		}
	}()
	before, err := metrics(strings.Replace(r.gw2, "ws://", "http://", 1))
	if err != nil {
		return err
	}
	body := strings.Repeat("s", 60000)
	var ackSamples []time.Duration
	ids := []uint64{}
	start := time.Now()
	windowStart := start
	for i := 0; i < count; i++ {
		if i > 0 && i%90 == 0 {
			if remaining := time.Until(windowStart.Add(61 * time.Second)); remaining > 0 {
				time.Sleep(remaining)
			}
			windowStart = time.Now()
		}
		ack, latency, err := sender.send(group.Conversation.ID, fmt.Sprintf("%s-slow-%d", r.prefix, i), body)
		if err != nil {
			return err
		}
		ids = append(ids, ack.MessageID)
		ackSamples = append(ackSamples, latency)
	}
	deadline := time.Now().Add(3 * time.Minute)
	healthyCount := 0
	var after map[string]float64
	for {
		healthyCount = 0
		for _, id := range ids {
			if _, ok := healthy.received(id); ok {
				healthyCount++
			}
		}
		after, err = metrics(strings.Replace(r.gw2, "ws://", "http://", 1))
		if err != nil {
			return err
		}
		if healthyCount == count && after["gateway_slow_consumer_disconnects_total"] > before["gateway_slow_consumer_disconnects_total"] {
			break
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	delta := after["gateway_slow_consumer_disconnects_total"] - before["gateway_slow_consumer_disconnects_total"]
	passed := healthyCount == count && delta >= 1
	r.save("slow_receiver", map[string]any{"messages": count, "body_bytes": len(body), "burst_messages": 90, "burst_window_seconds": 61, "slow_socket_receive_buffer_bytes": 1024, "healthy_delivered": healthyCount, "slow_disconnect_counter_delta": delta, "elapsed_seconds": time.Since(start).Seconds(), "ack_latency": quantiles(ackSamples), "passed": passed})
	if !passed {
		return fmt.Errorf("slow-client isolation not demonstrated under this workload")
	}
	return nil
}

func (r *runner) idempotency() error {
	p, err := r.pair()
	if err != nil {
		return err
	}
	defer p.sender.close()
	defer p.receiver.close()
	var first frame
	for i := 0; i < 20; i++ {
		ack, _, err := p.sender.send(p.conversation, r.prefix+"-same-key", "same body")
		if err != nil {
			return err
		}
		if i == 0 {
			first = ack
		} else if ack.MessageID != first.MessageID || ack.Sequence != first.Sequence {
			return fmt.Errorf("duplicate identity changed")
		}
	}
	conflict, _, err := p.sender.send(p.conversation, r.prefix+"-same-key", "changed body")
	if err == nil || conflict.Type != "ERROR" || conflict.Retryable {
		return fmt.Errorf("conflict was not permanent")
	}
	var rows int
	if err := r.db.QueryRow("SELECT COUNT(*) FROM messages WHERE conversation_id=?", p.conversation).Scan(&rows); err != nil {
		return err
	}
	r.save("idempotency", map[string]any{"identical_attempts": 20, "persisted_rows": rows, "same_id_and_sequence": true, "changed_content_permanent_error": true, "passed": rows == 1})
	if rows != 1 {
		return fmt.Errorf("wrong message row count")
	}
	return nil
}

func main() {
	mode := flag.String("mode", "all", "all, idle, load, fault, slow, idempotency")
	output := flag.String("output", "verification-results.json", "raw results path")
	count := flag.Int("connections", 1000, "idle connections")
	hold := flag.Duration("hold", 30*time.Second, "idle hold duration after all connections become ready")
	pairs := flag.Int("pairs", 20, "independent sender/receiver pairs")
	messages := flag.Int("messages", 6, "messages per pair")
	interval := flag.Duration("interval", 5*time.Second, "per-sender message interval")
	slowMessages := flag.Int("slow-messages", 180, "slow-receiver messages; bursts of at most 90 per 61 seconds respect default user rate limit")
	flag.Parse()
	dsn := os.Getenv("GOIM_VERIFY_DSN")
	if dsn == "" {
		fmt.Fprintln(os.Stderr, "GOIM_VERIFY_DSN must point to a disposable test database")
		os.Exit(2)
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		panic(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(4)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	err = db.PingContext(ctx)
	cancel()
	if err != nil {
		panic(err)
	}
	r := &runner{db: db, api: "http://127.0.0.1:18080", gw1: "ws://127.0.0.1:18081", gw2: "ws://127.0.0.1:18082", project: "goim-resume-20261130", prefix: fmt.Sprint(time.Now().UnixNano()), tokens: auth.NewTokenManager("integration-only-secret", time.Hour), results: map[string]any{}, output: *output}
	r.results["metadata"] = map[string]any{"started_utc": time.Now().UTC().Format(time.RFC3339Nano), "mode": *mode, "fixtures": "isolated database users; tokens signed with test deployment key; normal HTTP/WS/RPC paths and rate limits unchanged", "api": r.api, "gateway_sender": r.gw1, "gateway_receiver": r.gw2}
	stages := []struct {
		name string
		run  func() error
	}{{"idle", func() error { return r.idle(*count, *hold) }}, {"load", func() error { return r.load(*pairs, *messages, *interval) }}, {"idempotency", r.idempotency}, {"fault", r.fault}, {"slow", func() error { return r.slow(*slowMessages) }}}
	matched := false
	for _, stage := range stages {
		if *mode != "all" && *mode != stage.name {
			continue
		}
		matched = true
		fmt.Printf("starting %s\n", stage.name)
		if err := stage.run(); err != nil {
			r.save("failure", map[string]any{"stage": stage.name, "error": err.Error()})
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if !matched {
		fmt.Fprintln(os.Stderr, "unknown mode")
		os.Exit(2)
	}
}
