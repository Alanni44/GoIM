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
	}
	return manager
}

func (m *Manager) Register(userID uint64, conn *Connection) error {
	if userID == 0 || conn == nil || conn.ID() == "" {
		return ErrInvalidConnection
	}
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
	shard := m.shardFor(userID)
	shard.mu.Lock()
	defer shard.mu.Unlock()
	connections := shard.conns[userID]
	if connections == nil || connections[conn.ID()] != conn {
		return false
	}
	delete(connections, conn.ID())
	last := len(connections) == 0
	if len(connections) == 0 {
		delete(shard.conns, userID)
	}
	// Invoke cleanup while holding the user shard lock. This prevents a new
	// local session from registering between the final removal and cleanup,
	// which would otherwise let an old route deletion remove the new route.
	conn.unregistered(last)
	return last
}

// SlowConsumerDisconnectsTotal is the gateway_slow_consumer_disconnects_total
// counter. The Prometheus collector is added in the observability task.
func SlowConsumerDisconnectsTotal() uint64 { return slowConsumerDisconnects.Load() }

func (m *Manager) shardFor(userID uint64) *shard { return &m.shards[userID%managerShardCount] }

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
