package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"goim/internal/transport/ws"
)

const (
	NormalCloseCode       = 1000
	SlowConsumerCloseCode = 4008
)

var (
	ErrConnectionClosed = errors.New("connection is closed")
	ErrSlowConsumer     = errors.New("connection outbound queue is full")
)

// Wire is the minimal, concurrency-safe WebSocket surface used by Connection.
// Implementations may allow Close concurrently with one reader and one writer.
type Wire interface {
	ReadMessage() ([]byte, error)
	WriteMessage([]byte) error
	Close(code int, reason string) error
}

// Clock permits deterministic activity and heartbeat tests.
type Clock interface{ Now() time.Time }

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

type FrameHandler func(context.Context, ws.Frame) error

type ConnectionOptions struct {
	OutboundCapacity int
	MaxContentBytes  int
	Clock            Clock
	OnFrame          FrameHandler
	OnUnregistered   func(last bool)
	LifecycleDone    <-chan struct{}
}

// Connection owns an individual WebSocket's queues and I/O lifetime.
type Connection struct {
	id               string
	wire             Wire
	outbound         chan ws.MessageFrame
	clock            Clock
	maxContentBytes  int
	onFrame          FrameHandler
	onUnregistered   func(last bool)
	lastActiveUnixNs atomic.Int64
	closed           atomic.Bool
	closeOnce        sync.Once
	done             chan struct{}
	wireCloseDone    chan struct{}
	runOnce          sync.Once
	runDone          chan struct{}
	runMu            sync.Mutex
	runStarted       bool
	lifecycleDone    <-chan struct{}
}

func NewConnection(id string, wire Wire, outboundCapacity int, clock Clock) *Connection {
	return NewConnectionWithOptions(id, wire, ConnectionOptions{
		OutboundCapacity: outboundCapacity,
		MaxContentBytes:  64 * 1024,
		Clock:            clock,
	})
}

func NewConnectionWithOptions(id string, wire Wire, options ConnectionOptions) *Connection {
	if options.OutboundCapacity < 1 {
		options.OutboundCapacity = 1
	}
	if options.MaxContentBytes < 0 {
		options.MaxContentBytes = 0
	}
	if options.Clock == nil {
		options.Clock = realClock{}
	}
	connection := &Connection{
		id:              id,
		wire:            wire,
		outbound:        make(chan ws.MessageFrame, options.OutboundCapacity),
		clock:           options.Clock,
		maxContentBytes: options.MaxContentBytes,
		onFrame:         options.OnFrame,
		onUnregistered:  options.OnUnregistered,
		done:            make(chan struct{}),
		wireCloseDone:   make(chan struct{}),
		runDone:         make(chan struct{}),
		lifecycleDone:   options.LifecycleDone,
	}
	connection.Touch()
	return connection
}

func (c *Connection) unregistered(last bool) {
	if c.onUnregistered != nil {
		c.onUnregistered(last)
	}
}

func (c *Connection) ID() string            { return c.id }
func (c *Connection) IsClosed() bool        { return c.closed.Load() }
func (c *Connection) LastActive() time.Time { return time.Unix(0, c.lastActiveUnixNs.Load()) }
func (c *Connection) Touch()                { c.lastActiveUnixNs.Store(c.clock.Now().UnixNano()) }

// Enqueue never waits for a network writer. It closes an overloaded connection
// and returns ErrSlowConsumer when its bounded queue has no capacity.
func (c *Connection) Enqueue(frame ws.MessageFrame) error {
	if c.IsClosed() {
		return ErrConnectionClosed
	}
	select {
	case c.outbound <- frame:
		return nil
	default:
		if c.closeAsync(SlowConsumerCloseCode, "slow consumer") {
			return ErrSlowConsumer
		}
		return ErrConnectionClosed
	}
}

// EnqueueWait applies bounded backpressure to client-requested history. Live
// push continues to use Enqueue, so a slow history reader cannot block Push.
func (c *Connection) EnqueueWait(ctx context.Context, frame ws.MessageFrame) error {
	if c.IsClosed() {
		return ErrConnectionClosed
	}
	select {
	case <-c.done:
		return ErrConnectionClosed
	case <-ctx.Done():
		return ctx.Err()
	case c.outbound <- frame:
		return nil
	}
}

func (c *Connection) waitWorkers() {
	if c.lifecycleDone != nil {
		<-c.lifecycleDone
	}
	c.runMu.Lock()
	started := c.runStarted
	c.runMu.Unlock()
	if started {
		<-c.runDone
	}
	if c.IsClosed() {
		<-c.wireCloseDone
	}
}

// Run starts precisely one reader and one writer. The first invocation owns
// the connection lifecycle and its context; concurrent or later invocations
// wait for that lifecycle to finish without starting additional I/O workers.
func (c *Connection) Run(ctx context.Context) {
	c.runOnce.Do(func() {
		defer close(c.runDone)
		c.runMu.Lock()
		if c.IsClosed() {
			c.runMu.Unlock()
			return
		}
		c.runStarted = true
		c.runMu.Unlock()
		c.run(ctx)
	})
	<-c.runDone
}

func (c *Connection) run(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if c.wire == nil {
		c.Close(NormalCloseCode, "missing wire")
		return
	}
	var workers sync.WaitGroup
	workers.Add(2)
	go func() { defer workers.Done(); c.readLoop(ctx) }()
	go func() { defer workers.Done(); c.writeLoop(ctx) }()
	select {
	case <-ctx.Done():
		c.Close(NormalCloseCode, "context canceled")
	case <-c.done:
	}
	cancel()
	workers.Wait()
	<-c.wireCloseDone
}

func (c *Connection) Close(code int, reason string) {
	c.startClose(code, reason, false)
}

// closeAsync is reserved for delivery-path backpressure. It marks the
// connection closed before returning and leaves the bounded close-control write
// to a separate owner, so Push never waits on a congested socket.
func (c *Connection) closeAsync(code int, reason string) bool {
	return c.startClose(code, reason, true)
}

func (c *Connection) startClose(code int, reason string, asynchronous bool) bool {
	started := false
	c.closeOnce.Do(func() {
		started = true
		c.closed.Store(true)
		close(c.done)
		finish := func() {
			if c.wire != nil {
				_ = c.wire.Close(code, reason)
			}
			close(c.wireCloseDone)
		}
		if asynchronous {
			go finish()
			return
		}
		finish()
	})
	return started
}

func (c *Connection) readLoop(ctx context.Context) {
	defer c.Close(NormalCloseCode, "reader stopped")
	for {
		data, err := c.wire.ReadMessage()
		if err != nil {
			return
		}
		c.Touch()
		frame, err := ws.ValidateClientFrame(data, c.maxContentBytes)
		if err != nil {
			continue
		}
		if c.onFrame != nil {
			if c.onFrame(ctx, frame) != nil {
				return
			}
			continue
		}
		if frame.Type == ws.TypePing {
			_ = c.Enqueue(ws.MessageFrame{Type: ws.TypePong})
		}
	}
}

func (c *Connection) writeLoop(context.Context) {
	defer c.Close(NormalCloseCode, "writer stopped")
	for {
		select {
		case <-c.done:
			return
		case frame := <-c.outbound:
			data, err := json.Marshal(frame)
			if err != nil || c.wire.WriteMessage(data) != nil {
				return
			}
		}
	}
}
