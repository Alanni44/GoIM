package presence

import (
	"context"
	"time"
)

// Heartbeat renews a live connection's presence before its route expires.
type Heartbeat struct {
	repository Repository
	userID     string
	gatewayID  string
	ttl        time.Duration
}

func NewHeartbeat(repository Repository, userID, gatewayID string, ttl time.Duration) *Heartbeat {
	return &Heartbeat{repository: repository, userID: userID, gatewayID: gatewayID, ttl: ttl}
}

func (h *Heartbeat) Run(ctx context.Context) {
	if h == nil || h.repository == nil || h.ttl <= 0 {
		return
	}
	interval := h.ttl / 3
	if interval <= 0 {
		interval = time.Nanosecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = h.repository.RenewIfOwned(ctx, h.userID, h.gatewayID, h.ttl)
		}
	}
}
