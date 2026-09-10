package gateway

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"goim/internal/transport/ws"
)

func TestDeliverAfterUnregisterReturnsNotConnected(t *testing.T) {
	manager := NewManager()
	conn := NewConnection("connection-1", newTestWire(), 1, realClock{})
	if err := manager.Register(7, conn); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	manager.UnregisterConnection(7, conn)
	err := manager.Deliver(7, ws.MessageFrame{Type: ws.TypeMessage, MessageID: 1})
	if !errors.Is(err, ErrNotConnected) {
		t.Fatalf("Deliver() error = %v, want ErrNotConnected", err)
	}
}

func TestManagerUsesSixtyFourShards(t *testing.T) {
	manager := NewManager()
	if got := len(manager.shards); got != 64 {
		t.Fatalf("shards = %d, want 64", got)
	}
}

// Run with -race: shutdown snapshots must lock the original shard, not copy
// its mutex while Register updates the shard concurrently.
func TestCloseAllConcurrentWithRegister(t *testing.T) {
	manager := NewManager()
	var workers sync.WaitGroup
	workers.Add(2)
	go func() {
		defer workers.Done()
		for i := range 100 {
			_ = manager.Register(uint64(i+1), NewConnection(fmt.Sprintf("%d", i), newTestWire(), 1, realClock{}))
		}
	}()
	go func() {
		defer workers.Done()
		for range 100 {
			manager.CloseAll()
		}
	}()
	workers.Wait()
}

func TestShutdownAndWaitDrainsUnregisterCleanup(t *testing.T) {
	manager := NewManager()
	cleanupStarted := make(chan struct{})
	releaseCleanup := make(chan struct{})
	connection := NewConnectionWithOptions("drain", newTestWire(), ConnectionOptions{OnUnregistered: func(last bool) {
		if last {
			close(cleanupStarted)
			<-releaseCleanup
		}
	}})
	if err := manager.Register(7, connection); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- manager.ShutdownAndWait(context.Background()) }()
	select {
	case <-cleanupStarted:
	case <-time.After(time.Second):
		t.Fatal("cleanup did not start")
	}
	select {
	case <-done:
		t.Fatal("shutdown returned before cleanup completed")
	case <-time.After(50 * time.Millisecond):
	}
	close(releaseCleanup)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown did not drain")
	}
}

func TestShutdownAndWaitRejectsLateRegistration(t *testing.T) {
	manager := NewManager()
	if err := manager.ShutdownAndWait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.Register(9, NewConnection("late", newTestWire(), 1, realClock{})); !errors.Is(err, ErrShuttingDown) {
		t.Fatalf("Register() error = %v, want ErrShuttingDown", err)
	}
}

func TestDeliverDisconnectsOnlySlowConsumerWithoutBlocking(t *testing.T) {
	manager := NewManager()
	slowWire := newBlockingCloseWire()
	fastWire := newTestWire()
	slow := NewConnection("slow", slowWire, 1, realClock{})
	fast := NewConnection("fast", fastWire, 2, realClock{})
	for _, conn := range []*Connection{slow, fast} {
		if err := manager.Register(7, conn); err != nil {
			t.Fatalf("Register() error = %v", err)
		}
	}
	if err := slow.Enqueue(ws.MessageFrame{Type: ws.TypeMessage, MessageID: 1}); err != nil {
		t.Fatalf("slow.Enqueue() error = %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- manager.Deliver(7, ws.MessageFrame{Type: ws.TypeMessage, MessageID: 2}) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Deliver() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Deliver() blocked on a full outbound queue")
	}
	if !slowWire.waitForCloseStart(time.Second) {
		t.Fatal("slow connection close did not start")
	}
	close(slowWire.releaseClose)
	select {
	case <-slowWire.closed:
	case <-time.After(time.Second):
		t.Fatal("slow connection close did not finish")
	}
	if !slow.IsClosed() {
		t.Fatal("slow connection was not closed")
	}
	if code := slowWire.closeCode(); code != SlowConsumerCloseCode {
		t.Fatalf("slow close code = %d, want %d", code, SlowConsumerCloseCode)
	}
	if got := SlowConsumerDisconnectsTotal(); got == 0 {
		t.Fatal("gateway_slow_consumer_disconnects_total was not incremented")
	}
	if got := len(fast.outbound); got != 1 {
		t.Fatalf("fast outbound queue length = %d, want 1", got)
	}
}

func TestSlowConsumerEvictionCleansPresenceAfterFinalConnection(t *testing.T) {
	manager := NewManager()
	observer := &presenceObserver{deleteCalls: make(chan struct{}, 1)}
	slowWire := newBlockingCloseWire()
	connection := NewConnectionWithOptions("slow", slowWire, ConnectionOptions{
		OutboundCapacity: 1,
		Clock:            realClock{},
		OnUnregistered: func(last bool) {
			if last {
				_ = observer.DeleteIfOwned(context.Background(), "7", "gateway-1")
			}
		},
	})
	if err := manager.Register(7, connection); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if err := connection.Enqueue(ws.MessageFrame{Type: ws.TypeMessage, MessageID: 1}); err != nil {
		t.Fatalf("Enqueue() error = %v", err)
	}

	err := manager.Deliver(7, ws.MessageFrame{Type: ws.TypeMessage, MessageID: 2})
	if !errors.Is(err, ErrNotConnected) {
		t.Fatalf("Deliver() error = %v, want ErrNotConnected", err)
	}
	select {
	case <-observer.deleteCalls:
	case <-time.After(time.Second):
		t.Fatal("slow final connection did not clean Presence")
	}
	close(slowWire.releaseClose)
	select {
	case <-slowWire.closed:
	case <-time.After(time.Second):
		t.Fatal("slow connection close did not finish")
	}
}

func TestSlowConsumerCleanupDoesNotBlockDeliver(t *testing.T) {
	manager := NewManager()
	cleanupStarted := make(chan struct{})
	releaseCleanup := make(chan struct{})
	connection := NewConnectionWithOptions("slow", newTestWire(), ConnectionOptions{
		OutboundCapacity: 1,
		Clock:            realClock{},
		OnUnregistered: func(last bool) {
			if !last {
				return
			}
			close(cleanupStarted)
			<-releaseCleanup
		},
	})
	if err := manager.Register(7, connection); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if err := connection.Enqueue(ws.MessageFrame{Type: ws.TypeMessage, MessageID: 1}); err != nil {
		t.Fatalf("Enqueue() error = %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- manager.Deliver(7, ws.MessageFrame{Type: ws.TypeMessage, MessageID: 2}) }()
	select {
	case <-cleanupStarted:
	case <-time.After(time.Second):
		t.Fatal("final cleanup did not start")
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrNotConnected) {
			t.Fatalf("Deliver() error = %v, want ErrNotConnected", err)
		}
	case <-time.After(100 * time.Millisecond):
		close(releaseCleanup)
		t.Fatal("Deliver() blocked on final connection cleanup")
	}
	close(releaseCleanup)
}

func TestManagerReclaimsGateAfterFinalCleanup(t *testing.T) {
	manager := NewManager()
	cleanupDone := make(chan struct{})
	connection := NewConnectionWithOptions("connection-1", newTestWire(), ConnectionOptions{
		OutboundCapacity: 1,
		Clock:            realClock{},
		OnUnregistered: func(last bool) {
			if last {
				close(cleanupDone)
			}
		},
	})
	if err := manager.Register(7, connection); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	manager.UnregisterConnection(7, connection)
	select {
	case <-cleanupDone:
	case <-time.After(time.Second):
		t.Fatal("final cleanup did not finish")
	}
	waitFor(t, time.Second, func() bool {
		shard := manager.shardFor(7)
		shard.mu.RLock()
		defer shard.mu.RUnlock()
		return len(shard.gates) == 0
	})
}

func TestStaleUnregisterDoesNotRecreateReclaimedGate(t *testing.T) {
	manager := NewManager()
	cleanupDone := make(chan struct{})
	connection := NewConnectionWithOptions("connection-1", newTestWire(), ConnectionOptions{
		OutboundCapacity: 1,
		Clock:            realClock{},
		OnUnregistered: func(last bool) {
			if last {
				close(cleanupDone)
			}
		},
	})
	if err := manager.Register(7, connection); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	manager.UnregisterConnection(7, connection)
	select {
	case <-cleanupDone:
	case <-time.After(time.Second):
		t.Fatal("final cleanup did not finish")
	}
	waitFor(t, time.Second, func() bool {
		shard := manager.shardFor(7)
		shard.mu.RLock()
		defer shard.mu.RUnlock()
		return len(shard.gates) == 0
	})

	manager.UnregisterConnection(7, connection)
	shard := manager.shardFor(7)
	shard.mu.RLock()
	defer shard.mu.RUnlock()
	if len(shard.gates) != 0 {
		t.Fatalf("gates = %d, want 0 after stale unregister", len(shard.gates))
	}
}

func TestPublicLifecycleUnregisterDoesNotRemoveReplacementConnection(t *testing.T) {
	manager := NewManager()
	oldConnection := NewConnection("connection-1", newTestWire(), 1, realClock{})
	if err := manager.Register(7, oldConnection); err != nil {
		t.Fatalf("Register(old) error = %v", err)
	}
	snapshot := manager.connectionsFor(7)
	manager.UnregisterConnection(7, oldConnection)
	replacement := NewConnection("connection-1", newTestWire(), 1, realClock{})
	if err := manager.Register(7, replacement); err != nil {
		t.Fatalf("Register(replacement) error = %v", err)
	}

	manager.UnregisterConnection(7, snapshot[0])

	if err := manager.Deliver(7, ws.MessageFrame{Type: ws.TypeMessage, MessageID: 1}); err != nil {
		t.Fatalf("Deliver() error = %v, want replacement to remain registered", err)
	}
}

func TestHeartbeatClosesIdleConnectionWithoutSleeping(t *testing.T) {
	clock := newFakeClock(time.Unix(0, 0))
	conn := NewConnection("connection-1", newTestWire(), 1, clock)
	monitor := NewHeartbeatMonitor(clock, time.Minute)

	clock.Advance(61 * time.Second)
	monitor.Check(conn)

	if !conn.IsClosed() {
		t.Fatal("idle connection was not closed")
	}
}

func TestConnectionRunOwnsOneReaderAndOneWriter(t *testing.T) {
	wire := newTestWire()
	conn := NewConnection("connection-1", wire, 1, realClock{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		conn.Run(ctx)
		close(done)
	}()
	if !wire.waitForReaders(1, time.Second) {
		t.Fatal("reader did not start")
	}
	if err := conn.Enqueue(ws.MessageFrame{Type: ws.TypeMessage, MessageID: 1}); err != nil {
		t.Fatalf("Enqueue() error = %v", err)
	}
	if !wire.waitForWriters(1, time.Second) {
		t.Fatal("writer did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run() did not stop after cancellation")
	}
	if got := wire.readers(); got != 1 {
		t.Fatalf("reader goroutines = %d, want 1", got)
	}
	if got := wire.writers(); got != 1 {
		t.Fatalf("writer goroutines = %d, want 1", got)
	}
}

func TestConnectionRunConcurrentCallsShareOneLifecycle(t *testing.T) {
	wire := newTestWire()
	conn := NewConnection("connection-1", wire, 1, realClock{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	firstDone := make(chan struct{})
	go func() {
		conn.Run(ctx)
		close(firstDone)
	}()
	if !wire.waitForReaders(1, time.Second) {
		t.Fatal("original reader did not start")
	}
	if err := conn.Enqueue(ws.MessageFrame{Type: ws.TypeMessage, MessageID: 1}); err != nil {
		t.Fatalf("Enqueue() error = %v", err)
	}
	if !wire.waitForWriters(1, time.Second) {
		t.Fatal("original writer did not start")
	}

	const concurrentCalls = 16
	start := make(chan struct{})
	var callers sync.WaitGroup
	callers.Add(concurrentCalls)
	for range concurrentCalls {
		go func() {
			defer callers.Done()
			<-start
			conn.Run(context.Background())
		}()
	}
	close(start)

	select {
	case <-wire.readStarted:
		t.Fatal("concurrent Run() call started a second reader")
	case <-time.After(250 * time.Millisecond):
	}

	cancel()
	select {
	case <-firstDone:
	case <-time.After(time.Second):
		t.Fatal("original Run() did not stop after cancellation")
	}
	callers.Wait()
	if got := wire.readers(); got != 1 {
		t.Fatalf("reader goroutines = %d, want 1", got)
	}
	if got := wire.writers(); got != 1 {
		t.Fatalf("writer goroutines = %d, want 1", got)
	}
}

type testWire struct {
	mu           sync.Mutex
	readCount    int
	writeCount   int
	closeStatus  int
	readStarted  chan struct{}
	writeStarted chan struct{}
	closed       chan struct{}
}

type blockingCloseWire struct {
	*testWire
	closeStarted chan struct{}
	releaseClose chan struct{}
	closeOnce    sync.Once
}

func newBlockingCloseWire() *blockingCloseWire {
	return &blockingCloseWire{
		testWire:     newTestWire(),
		closeStarted: make(chan struct{}),
		releaseClose: make(chan struct{}),
	}
}

func (w *blockingCloseWire) Close(code int, reason string) error {
	w.closeOnce.Do(func() {
		close(w.closeStarted)
		<-w.releaseClose
		_ = w.testWire.Close(code, reason)
	})
	return nil
}

func (w *blockingCloseWire) waitForCloseStart(timeout time.Duration) bool {
	select {
	case <-w.closeStarted:
		return true
	case <-time.After(timeout):
		return false
	}
}

func newTestWire() *testWire {
	return &testWire{readStarted: make(chan struct{}, 4), writeStarted: make(chan struct{}, 4), closed: make(chan struct{})}
}

func (w *testWire) ReadMessage() ([]byte, error) {
	w.mu.Lock()
	w.readCount++
	w.mu.Unlock()
	w.readStarted <- struct{}{}
	<-w.closed
	return nil, errors.New("closed")
}

func (w *testWire) WriteMessage([]byte) error {
	w.mu.Lock()
	w.writeCount++
	w.mu.Unlock()
	w.writeStarted <- struct{}{}
	<-w.closed
	return errors.New("closed")
}

func (w *testWire) Close(code int, _ string) error {
	w.mu.Lock()
	w.closeStatus = code
	w.mu.Unlock()
	select {
	case <-w.closed:
	default:
		close(w.closed)
	}
	return nil
}

func (w *testWire) closeCode() int { w.mu.Lock(); defer w.mu.Unlock(); return w.closeStatus }
func (w *testWire) readers() int   { w.mu.Lock(); defer w.mu.Unlock(); return w.readCount }
func (w *testWire) writers() int   { w.mu.Lock(); defer w.mu.Unlock(); return w.writeCount }
func (w *testWire) waitForReaders(n int, timeout time.Duration) bool {
	return w.wait(w.readStarted, n, timeout)
}
func (w *testWire) waitForWriters(n int, timeout time.Duration) bool {
	return w.wait(w.writeStarted, n, timeout)
}
func (w *testWire) wait(ch <-chan struct{}, n int, timeout time.Duration) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for range n {
		select {
		case <-ch:
		case <-deadline.C:
			return false
		}
	}
	return true
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(now time.Time) *fakeClock  { return &fakeClock{now: now} }
func (c *fakeClock) Now() time.Time          { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *fakeClock) Advance(d time.Duration) { c.mu.Lock(); c.now = c.now.Add(d); c.mu.Unlock() }
