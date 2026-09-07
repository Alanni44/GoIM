package health

import (
	"context"
	"errors"
	"net/http"
	"time"
)

const gracefulShutdownTimeout = 5 * time.Second

// Run runs server until ctx is cancelled and waits for graceful shutdown.
func Run(ctx context.Context, server *http.Server) error {
	return run(ctx, server, gracefulShutdownTimeout)
}

func run(ctx context.Context, server *http.Server, shutdownTimeout time.Duration) error {
	serveErrs := make(chan error, 1)
	go func() {
		serveErrs <- server.ListenAndServe()
	}()

	select {
	case err := <-serveErrs:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		shutdownErr := server.Shutdown(shutdownCtx)
		serveErr := <-serveErrs
		if shutdownErr != nil {
			return shutdownErr
		}
		if errors.Is(serveErr, http.ErrServerClosed) {
			return nil
		}
		return serveErr
	}
}
