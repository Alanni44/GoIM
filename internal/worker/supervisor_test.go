package worker

import (
	"context"
	"errors"
	"testing"
)

func TestAwaitAcceptsWorkerCancellationAfterShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	results := make(chan error, 1)
	results <- context.Canceled
	if err := Await(ctx, results); err != nil {
		t.Fatalf("Await() error = %v, want nil", err)
	}
}

func TestAwaitReportsUnexpectedWorkerExit(t *testing.T) {
	results := make(chan error, 1)
	results <- nil
	if err := Await(context.Background(), results); err == nil {
		t.Fatal("Await() error = nil, want unexpected worker exit")
	}
}

func TestAwaitReportsWorkerFailureDuringShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	results := make(chan error, 1)
	results <- errors.New("close failure")
	if err := Await(ctx, results); err == nil || err.Error() != "close failure" {
		t.Fatalf("Await() error = %v, want close failure", err)
	}
}
