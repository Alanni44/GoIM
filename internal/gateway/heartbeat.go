package gateway

import (
	"context"
	"time"
)

// HeartbeatMonitor closes connections that have not read client activity within
// idleTimeout. Check is deliberately synchronous for deterministic clock tests.
type HeartbeatMonitor struct {
	clock       Clock
	idleTimeout time.Duration
}

func NewHeartbeatMonitor(clock Clock, idleTimeout time.Duration) *HeartbeatMonitor {
	if clock == nil {
		clock = realClock{}
	}
	return &HeartbeatMonitor{clock: clock, idleTimeout: idleTimeout}
}

func (m *HeartbeatMonitor) Check(conn *Connection) {
	if conn == nil || conn.IsClosed() || m.idleTimeout <= 0 {
		return
	}
	if m.clock.Now().Sub(conn.LastActive()) > m.idleTimeout {
		conn.Close(NormalCloseCode, "idle timeout")
	}
}

// Run checks one connection periodically. The caller owns its goroutine and
// must wait for this method to return during shutdown.
func (m *HeartbeatMonitor) Run(ctx context.Context, conn *Connection, interval time.Duration) {
	if interval <= 0 {
		interval = m.idleTimeout / 2
		if interval <= 0 {
			interval = time.Second
		}
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-conn.done:
			return
		case <-ticker.C:
			m.Check(conn)
		}
	}
}
