package presence

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRenewReportsExpiredOrReplacedRoute(t *testing.T) {
	for _, kind := range []string{"expired", "replaced"} {
		t.Run(kind, func(t *testing.T) {
			repo := NewRepository(NewMemoryStore())
			ctx := context.Background()
			if kind == "expired" {
				_ = repo.Set(ctx, "7", "old", -time.Second)
			} else {
				_ = repo.Set(ctx, "7", "new", time.Minute)
			}
			if err := repo.RenewIfOwned(ctx, "7", "old", time.Minute); !errors.Is(err, ErrRouteLost) {
				t.Fatalf("renew=%v, want lost route", err)
			}
			got, ok, err := repo.Get(ctx, "7")
			if err != nil || (kind == "expired" && ok) || (kind == "replaced" && (!ok || got != "new")) {
				t.Fatalf("route changed: %q %t %v", got, ok, err)
			}
		})
	}
}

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
