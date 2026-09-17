package gateway

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"goim/internal/observability"
	"goim/internal/transport/ws"
)

const managerShardCount = 64

var (
	ErrNotConnected      = errors.New("user is not connected")
	ErrAlreadyConnected  = errors.New("connection is already registered")
	ErrInvalidConnection = errors.New("invalid connection")
	ErrShuttingDown      = errors.New("gateway is shutting down")

	slowConsumerDisconnects atomic.Uint64
)

type shard struct {
	mu    sync.RWMutex
	conns map[uint64]map[string]*Connection
	gates map[uint64]*userGate
}

type userGate struct{ token chan struct{} }

// Manager stores live connections. Users are independently locked by one of 64
// shards, so a hot user cannot serialize delivery for every other connected user.
type Manager struct {
	shards      [managerShardCount]shard
	metrics     *observability.Metrics
	lifecycleMu sync.Mutex
	draining    bool
	active      int
	drained     chan struct{}
}

// SetMetrics installs the metrics sink before the manager begins serving.
func (m *Manager) SetMetrics(metrics *observability.Metrics) { m.metrics = metrics }

func NewManager() *Manager {
	manager := &Manager{}
	for index := range manager.shards {
		manager.shards[index].conns = make(map[uint64]map[string]*Connection)
		manager.shards[index].gates = make(map[uint64]*userGate)
	}
	return manager
}

func (m *Manager) Register(userID uint64, conn *Connection) error {
	if userID == 0 || conn == nil || conn.ID() == "" {
		return ErrInvalidConnection
	}
	m.lifecycleMu.Lock()
	defer m.lifecycleMu.Unlock()
	if m.draining {
		return ErrShuttingDown
	}
	for {
		gate := m.gateFor(userID)
		<-gate.token
		shard := m.shardFor(userID)
		shard.mu.Lock()
		if shard.gates[userID] != gate {
			shard.mu.Unlock()
			gate.token <- struct{}{}
			continue
		}
		connections := shard.conns[userID]
		if connections == nil {
			connections = make(map[string]*Connection)
			shard.conns[userID] = connections
		}
		if _, exists := connections[conn.ID()]; exists {
			shard.mu.Unlock()
			gate.token <- struct{}{}
			return ErrAlreadyConnected
		}
		connections[conn.ID()] = conn
		m.active++
		shard.mu.Unlock()
		gate.token <- struct{}{}
		return nil
	}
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
			if m.metrics != nil {
				m.metrics.SlowConsumerDisconnected()
			}
		}
		m.unregisterIfSame(userID, conn)
	}
	if !delivered {
		return ErrNotConnected
	}
	return nil
}

// CloseAll terminates current WebSocket sessions so their normal lifecycle
// unregisters presence before the Gateway process stops.
func (m *Manager) CloseAll() {
	for index := range m.shards {
		shard := &m.shards[index]
		shard.mu.RLock()
		connections := make([]*Connection, 0)
		for _, userConnections := range shard.conns {
			for _, connection := range userConnections {
				connections = append(connections, connection)
			}
		}
		shard.mu.RUnlock()
		for _, connection := range connections {
			connection.Close(NormalCloseCode, "gateway shutting down")
		}
	}
}

// ShutdownAndWait closes every connection, performs its lifecycle unregistration,
// and waits for all presence cleanup callbacks before dependencies are closed.
func (m *Manager) ShutdownAndWait(ctx context.Context) error {
	type entry struct {
		userID uint64
		conn   *Connection
	}
	m.lifecycleMu.Lock()
	m.draining = true
	if m.active > 0 && m.drained == nil {
		m.drained = make(chan struct{})
	}
	var entries []entry
	for index := range m.shards {
		shard := &m.shards[index]
		shard.mu.RLock()
		for userID, connections := range shard.conns {
			for _, conn := range connections {
				entries = append(entries, entry{userID, conn})
			}
		}
		shard.mu.RUnlock()
	}
	m.lifecycleMu.Unlock()
	for _, item := range entries {
		item.conn.closeAsync(NormalCloseCode, "gateway shutting down")
		m.unregisterIfSame(item.userID, item.conn)
	}
	m.lifecycleMu.Lock()
	done := m.drained
	if m.active == 0 {
		done = nil
	}
	m.lifecycleMu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// unregisterIfSame prevents a stale delivery snapshot from deleting a newer
// connection that was registered with the same connection ID.
func (m *Manager) unregisterIfSame(userID uint64, conn *Connection) bool {
	if userID == 0 || conn == nil || conn.ID() == "" {
		return false
	}
	for {
		gate := m.existingGateFor(userID)
		if gate == nil {
			return false
		}
		<-gate.token
		shard := m.shardFor(userID)
		shard.mu.Lock()
		if shard.gates[userID] != gate {
			shard.mu.Unlock()
			gate.token <- struct{}{}
			continue
		}
		connections := shard.conns[userID]
		if connections == nil || connections[conn.ID()] != conn {
			shard.mu.Unlock()
			gate.token <- struct{}{}
			return false
		}
		delete(connections, conn.ID())
		last := len(connections) == 0
		if last {
			delete(shard.conns, userID)
		}
		shard.mu.Unlock()
		if last {
			go func() {
				conn.unregistered(true)
				m.releaseFinalGate(userID, gate)
				conn.waitWorkers()
				m.completeLifecycle()
			}()
			return true
		}
		gate.token <- struct{}{}
		go func() { conn.unregistered(false); conn.waitWorkers(); m.completeLifecycle() }()
		return false
	}
}

func (m *Manager) completeLifecycle() {
	m.lifecycleMu.Lock()
	m.active--
	if m.draining && m.active == 0 && m.drained != nil {
		close(m.drained)
		m.drained = nil
	}
	m.lifecycleMu.Unlock()
}

// SlowConsumerDisconnectsTotal is the gateway_slow_consumer_disconnects_total
// counter. The Prometheus collector is added in the observability task.
func SlowConsumerDisconnectsTotal() uint64 { return slowConsumerDisconnects.Load() }

func (m *Manager) shardFor(userID uint64) *shard { return &m.shards[userID%managerShardCount] }

// gateFor serializes a user's registration with final connection cleanup.
func (m *Manager) gateFor(userID uint64) *userGate {
	shard := m.shardFor(userID)
	shard.mu.Lock()
	defer shard.mu.Unlock()
	gate := shard.gates[userID]
	if gate == nil {
		gate = &userGate{token: make(chan struct{}, 1)}
		gate.token <- struct{}{}
		shard.gates[userID] = gate
	}
	return gate
}

// existingGateFor returns no gate when this user has no live connection or
// cleanup generation. Stale unregistration must not allocate a new one.
func (m *Manager) existingGateFor(userID uint64) *userGate {
	shard := m.shardFor(userID)
	shard.mu.RLock()
	defer shard.mu.RUnlock()
	return shard.gates[userID]
}

// releaseFinalGate retires exactly the generation whose final cleanup just
// completed. A waiter holding that retired gate retries through gateFor, while
// new users get a fresh gate; neither can race an old route deletion.
func (m *Manager) releaseFinalGate(userID uint64, gate *userGate) {
	shard := m.shardFor(userID)
	shard.mu.Lock()
	if shard.gates[userID] == gate && len(shard.conns[userID]) == 0 {
		delete(shard.gates, userID)
	}
	shard.mu.Unlock()
	gate.token <- struct{}{}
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
