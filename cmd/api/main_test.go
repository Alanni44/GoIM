package main

import (
	"net/http"
	"testing"
	"time"
)

func TestAPIServerBoundsEachHTTPPhase(t *testing.T) {
	server := newHTTPServer(":0", http.NotFoundHandler())
	for name, timeout := range map[string]time.Duration{"headers": server.ReadHeaderTimeout, "body": server.ReadTimeout, "response": server.WriteTimeout, "idle": server.IdleTimeout} {
		if timeout <= 0 || timeout > time.Minute {
			t.Errorf("%s timeout = %s; must be bounded within one minute", name, timeout)
		}
	}
	if server.ReadHeaderTimeout > server.ReadTimeout {
		t.Fatal("header deadline exceeds request read deadline")
	}
}
