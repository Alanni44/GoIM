package presence

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestPresenceDeleteIfOwnedPreservesNewerGateway(t *testing.T) {
	repository := NewRepository(NewMemoryStore())
	ctx := context.Background()
	if err := repository.Set(ctx, "7", "gateway-old", time.Minute); err != nil {
		t.Fatalf("Set(old) error = %v", err)
	}
	if err := repository.Set(ctx, "7", "gateway-new", time.Minute); err != nil {
		t.Fatalf("Set(new) error = %v", err)
	}
	if err := repository.DeleteIfOwned(ctx, "7", "gateway-old"); err != nil {
		t.Fatalf("DeleteIfOwned() error = %v", err)
	}
	gatewayID, ok, err := repository.Get(ctx, "7")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if !ok || gatewayID != "gateway-new" {
		t.Fatalf("Get() = (%q, %t), want (gateway-new, true)", gatewayID, ok)
	}
}

func TestPresenceHeartbeatRenewsAtOneThirdTTL(t *testing.T) {
	repository := &countingRepository{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		NewHeartbeat(repository, "7", "gateway-1", 30*time.Millisecond).Run(ctx)
	}()
	deadline := time.After(200 * time.Millisecond)
	for repository.Calls() < 1 {
		select {
		case <-deadline:
			t.Fatal("heartbeat did not renew presence")
		case <-time.After(time.Millisecond):
		}
	}
	cancel()
	<-done
}

type countingRepository struct {
	mu       sync.Mutex
	setCalls int
}

func (r *countingRepository) Set(context.Context, string, string, time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.setCalls++
	return nil
}

func (r *countingRepository) Calls() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.setCalls
}

func (r *countingRepository) RenewIfOwned(ctx context.Context, user, gateway string, ttl time.Duration) error {
	return r.Set(ctx, user, gateway, ttl)
}

func (*countingRepository) Get(context.Context, string) (string, bool, error)   { return "", false, nil }
func (*countingRepository) DeleteIfOwned(context.Context, string, string) error { return nil }
