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
	return RunWith(ctx, server, nil)
}

// RunWith runs server and invokes stopping after cancellation, before waiting
// for the HTTP server to drain. Callers use it to close long-lived upgraded
// connections so Shutdown can join their handlers.
func RunWith(ctx context.Context, server *http.Server, stopping func()) error {
	return runWith(ctx, server, gracefulShutdownTimeout, stopping)
}

func run(ctx context.Context, server *http.Server, shutdownTimeout time.Duration) error {
	return runWith(ctx, server, shutdownTimeout, nil)
}

func runWith(ctx context.Context, server *http.Server, shutdownTimeout time.Duration, stopping func()) error {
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
		admissionClosed := make(chan struct{})
		server.RegisterOnShutdown(func() { close(admissionClosed) })
		shutdownDone := make(chan error, 1)
		go func() { shutdownDone <- server.Shutdown(shutdownCtx) }()
		<-admissionClosed
		if stopping != nil {
			stopping()
		}
		shutdownErr := <-shutdownDone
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
