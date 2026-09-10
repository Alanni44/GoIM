// Package worker coordinates long-running service workers during shutdown.
package worker

import (
	"context"
	"errors"
)

// Await waits for a worker result. Context cancellation is the expected result
// of a cooperative worker; every other result is surfaced to the caller.
func Await(ctx context.Context, results <-chan error) error {
	err := <-results
	if errors.Is(err, context.Canceled) && ctx.Err() != nil {
		return nil
	}
	if err == nil {
		return errors.New("worker exited unexpectedly")
	}
	return err
}
