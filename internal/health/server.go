package health

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Serve runs server until ctx is cancelled and waits for graceful shutdown.
func Serve(ctx context.Context, server *http.Server) error {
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
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return err
		}
		err := <-serveErrs
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
