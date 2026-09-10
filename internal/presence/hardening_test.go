package presence

import (
	"context"
	"testing"
	"time"
)

func TestHeartbeatCannotReclaimNewerGateway(t *testing.T) {
	repo := NewRepository(NewMemoryStore())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_ = repo.Set(ctx, "7", "new", time.Minute)
	done := make(chan struct{})
	go func() { defer close(done); NewHeartbeat(repo, "7", "old", 30*time.Millisecond).Run(ctx) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done
	got, ok, err := repo.Get(context.Background(), "7")
	if err != nil || !ok || got != "new" {
		t.Fatalf("route=(%q,%t,%v), old heartbeat stole route", got, ok, err)
	}
}
