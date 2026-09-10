// Package ratelimit provides an atomic Redis-backed per-user send limit.
package ratelimit

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// Evaluator is the minimal Redis EVAL surface used by Limiter.
type Evaluator interface {
	Eval(context.Context, string, []string, ...any) (int64, error)
}

type Limiter struct {
	client Evaluator
	limit  int64
	window time.Duration
	prefix string
}

func New(client Evaluator, limit int, window time.Duration) *Limiter {
	if limit < 1 {
		limit = 1
	}
	if window <= 0 {
		window = time.Minute
	}
	return &Limiter{client: client, limit: int64(limit), window: window, prefix: "goim:send-limit:"}
}

// NewRedis adapts a go-redis client to the limiter's small, testable surface.
func NewRedis(client redis.UniversalClient, limit int, window time.Duration) *Limiter {
	return New(redisEvaluator{client: client}, limit, window)
}

type redisEvaluator struct{ client redis.UniversalClient }

func (e redisEvaluator) Eval(ctx context.Context, script string, keys []string, args ...any) (int64, error) {
	return e.client.Eval(ctx, script, keys, args...).Int64()
}

const incrementWithExpiry = `local n = redis.call('INCR', KEYS[1]); if n == 1 then redis.call('PEXPIRE', KEYS[1], ARGV[1]); end; return n`

// Allow increments the user's expiring counter atomically and reports whether
// the resulting request is within the configured window limit.
func (l *Limiter) Allow(ctx context.Context, userID uint64) (bool, error) {
	if l == nil || l.client == nil {
		return false, fmt.Errorf("rate limiter is not configured")
	}
	count, err := l.client.Eval(ctx, incrementWithExpiry, []string{l.prefix + strconv.FormatUint(userID, 10)}, l.window.Milliseconds())
	if err != nil {
		return false, fmt.Errorf("increment send limit: %w", err)
	}
	return count <= l.limit, nil
}
