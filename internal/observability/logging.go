package observability

import (
	"log/slog"
	"os"
)

// NewLogger returns the JSON logger configured at level.
func NewLogger(level string) *slog.Logger {
	var configured slog.Level
	if err := configured.UnmarshalText([]byte(level)); err != nil {
		configured = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: configured}))
}
