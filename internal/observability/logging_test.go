package observability

import (
	"log/slog"
	"testing"
)

func TestNewLoggerUsesConfiguredLevel(t *testing.T) {
	logger := NewLogger("debug")
	if !logger.Enabled(nil, slog.LevelDebug) {
		t.Fatal("NewLogger(debug) does not enable debug logging")
	}
}
