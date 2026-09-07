package health

import (
	"context"
	"net/http"
	"testing"
)

func TestServeWaitsForCancellationShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := Serve(ctx, &http.Server{Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("Serve() error = %v, want nil", err)
	}
}
