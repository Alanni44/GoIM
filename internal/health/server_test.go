package health

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestServeWaitsForCancellationShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := Run(ctx, &http.Server{Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("Run() error = %v, want nil", err)
	}
}

func TestRunJoinsServeAfterShutdownTimeout(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	server := &http.Server{
		Addr: address,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-release
		}),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- run(ctx, server, 10*time.Millisecond) }()

	requestDone := make(chan struct{})
	go func() {
		response, _ := http.Get("http://" + address)
		if response != nil {
			_ = response.Body.Close()
		}
		close(requestDone)
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("request handler did not start")
	}
	cancel()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("run() error = nil, want shutdown timeout")
		}
	case <-time.After(time.Second):
		t.Fatal("run() did not return after joining the serve goroutine")
	}
	close(release)
	<-requestDone
}
