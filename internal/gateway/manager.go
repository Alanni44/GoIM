package gateway

import (
	"errors"
	"sync"
	"sync/atomic"

	"goim/internal/transport/ws"
)

const managerShardCount = 64

var (
	ErrNotConnected      = errors.New("user is not connected")
	ErrAlreadyConnected  = errors.New("connection is already registered")
	ErrInvalidConnection = errors.New("invalid connection")

	slowConsumerDisconnects atomic.Uint64
)

type shard struct {
	mu    sync.RWMutex
	conns map[uint64]map[string]*Connection
	gates map[uint64]chan struct{}
}

// Manager stores live connections. Users are independently locked by one of 64
// shards, so a hot user cannot serialize delivery for every other connected user.
type Manager struct {
	shards [managerShardCount]shard
}

func NewManager() *Manager {
	manager := &Manager{}
	for index := range manager.shards {
		manager.shards[index].conns = make(map[uint64]map[string]*Connection)
		manager.shards[index].gates = make(map[uint64]chan struct{})
	}
	return manager
}

func (m *Manager) Register(userID uint64, conn *Connection) error {
	if userID == 0 || conn == nil || conn.ID() == "" {
		return ErrInvalidConnection
	}
	gate := m.gateFor(userID)
	<-gate
	defer func() { gate <- struct{}{} }()
	shard := m.shardFor(userID)
	shard.mu.Lock()
	defer shard.mu.Unlock()
	connections := shard.conns[userID]
	if connections == nil {
		connections = make(map[string]*Connection)
		shard.conns[userID] = connections
	}
	if _, exists := connections[conn.ID()]; exists {
		return ErrAlreadyConnected
	}
	connections[conn.ID()] = conn
	return nil
}

// UnregisterConnection removes conn only if it is still the connection mapped
// to its ID. Use it for lifecycle cleanup: a stale connection must not remove a
// newer connection that reuses its ID.
func (m *Manager) UnregisterConnection(userID uint64, conn *Connection) {
	m.unregisterIfSame(userID, conn)
}

// UnregisterConnectionAndIsLast removes conn only if it is still registered
// and reports whether that removal left no local connections for userID.
// Lifecycle users use this to avoid removing shared user-level state while a
// second WebSocket for the same user remains routable through this Gateway.
func (m *Manager) UnregisterConnectionAndIsLast(userID uint64, conn *Connection) bool {
	return m.unregisterIfSame(userID, conn)
}

// Deliver enqueues a frame for every live connection for userID without waiting
// for any connection's network writer. A full queue disconnects only that client.
func (m *Manager) Deliver(userID uint64, frame ws.MessageFrame) error {
	connections := m.connectionsFor(userID)
	if len(connections) == 0 {
		return ErrNotConnected
	}
	delivered := false
	for _, conn := range connections {
		if err := conn.Enqueue(frame); err == nil {
			delivered = true
			continue
		} else if errors.Is(err, ErrSlowConsumer) {
			slowConsumerDisconnects.Add(1)
		}
		m.unregisterIfSame(userID, conn)
	}
	if !delivered {
		return ErrNotConnected
	}
	return nil
}

// unregisterIfSame prevents a stale delivery snapshot from deleting a newer
// connection that was registered with the same connection ID.
func (m *Manager) unregisterIfSame(userID uint64, conn *Connection) bool {
	if userID == 0 || conn == nil || conn.ID() == "" {
		return false
	}
	gate := m.gateFor(userID)
	<-gate
	shard := m.shardFor(userID)
	shard.mu.Lock()
	connections := shard.conns[userID]
	if connections == nil || connections[conn.ID()] != conn {
		shard.mu.Unlock()
		gate <- struct{}{}
		return false
	}
	delete(connections, conn.ID())
	last := len(connections) == 0
	if len(connections) == 0 {
		delete(shard.conns, userID)
	}
	shard.mu.Unlock()
	if last {
		// Keep the per-user gate until cleanup completes. Register() acquires the
		// same gate, so a reconnect cannot publish a new route before this final
		// connection conditionally deletes its old one. The cleanup itself is off
		// the delivery path and outside the Manager shard lock.
		go func() {
			defer func() { gate <- struct{}{} }()
			conn.unregistered(true)
		}()
		return true
	}
	gate <- struct{}{}
	go conn.unregistered(false)
	return last
}

// SlowConsumerDisconnectsTotal is the gateway_slow_consumer_disconnects_total
// counter. The Prometheus collector is added in the observability task.
func SlowConsumerDisconnectsTotal() uint64 { return slowConsumerDisconnects.Load() }

func (m *Manager) shardFor(userID uint64) *shard { return &m.shards[userID%managerShardCount] }

// gateFor serializes a user's registration with final connection cleanup.
// Gates are retained per observed user so stale asynchronous cleanup and a
// reconnect always coordinate through the same token.
func (m *Manager) gateFor(userID uint64) chan struct{} {
	shard := m.shardFor(userID)
	shard.mu.Lock()
	defer shard.mu.Unlock()
	gate := shard.gates[userID]
	if gate == nil {
		gate = make(chan struct{}, 1)
		gate <- struct{}{}
		shard.gates[userID] = gate
	}
	return gate
}

func (m *Manager) connectionsFor(userID uint64) []*Connection {
	shard := m.shardFor(userID)
	shard.mu.RLock()
	defer shard.mu.RUnlock()
	connections := shard.conns[userID]
	if len(connections) == 0 {
		return nil
	}
	result := make([]*Connection, 0, len(connections))
	for _, conn := range connections {
		result = append(result, conn)
	}
	return result
}
