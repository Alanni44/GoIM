package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"goim/internal/auth"
)

// AttemptStore must atomically increment an expiring counter. Production uses Redis.
type AttemptStore interface {
	Allow(context.Context, string, int, time.Duration) (bool, error)
}

type RedisAttemptStore struct{ Client redis.UniversalClient }

func (s RedisAttemptStore) Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, error) {
	if s.Client == nil {
		return false, errors.New("rate store unavailable")
	}
	hash := sha256.Sum256([]byte(key))
	n, err := s.Client.Eval(ctx, `local n=redis.call('INCR',KEYS[1]); if n==1 then redis.call('PEXPIRE',KEYS[1],ARGV[1]); end; return n`, []string{"goim:http-limit:" + hex.EncodeToString(hash[:])}, window.Milliseconds()).Int64()
	return n <= int64(limit), err
}

type attemptEntry struct {
	count   int
	expires time.Time
}
type memoryAttempts struct {
	mu      sync.Mutex
	entries map[string]attemptEntry
}

func (s *memoryAttempts) Allow(_ context.Context, key string, limit int, window time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.entries == nil {
		s.entries = make(map[string]attemptEntry)
	}
	entry := s.entries[key]
	if !entry.expires.After(now) {
		if len(s.entries) >= 10000 {
			for k, v := range s.entries {
				if !v.expires.After(now) {
					delete(s.entries, k)
				}
			}
			if len(s.entries) >= 10000 {
				return false, nil
			}
		}
		entry = attemptEntry{expires: now.Add(window)}
	}
	entry.count++
	s.entries[key] = entry
	return entry.count <= limit, nil
}

type Protection struct {
	store         AttemptStore
	passwordSlots chan struct{}
}

func NewProtection(store AttemptStore, concurrency int) *Protection {
	if concurrency < 1 {
		concurrency = 16
	}
	// Nil is deliberately fail-closed. NewRouter explicitly supplies the local store.
	return &Protection{store: store, passwordSlots: make(chan struct{}, concurrency)}
}

func (p *Protection) allow(c *gin.Context, key string, limit int, window time.Duration) bool {
	if p == nil || p.store == nil {
		writeError(c, 503, "unavailable", "request protection unavailable")
		return false
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Second)
	defer cancel()
	allowed, err := p.store.Allow(ctx, key, limit, window)
	if err != nil {
		writeError(c, 503, "unavailable", "request protection unavailable")
		return false
	}
	if !allowed {
		c.Header("Retry-After", strconv.Itoa(int(window.Seconds())))
		writeError(c, 429, "rate_limited", "too many requests")
		return false
	}
	return true
}

func (p *Protection) authSource(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
		if err != nil {
			host = c.Request.RemoteAddr
		}
		limit, window := 60, time.Minute
		if action == "register" {
			limit, window = 10, time.Hour
		}
		if !p.allow(c, "source:"+action+":"+host, limit, window) {
			return
		}
		c.Next()
	}
}

func (p *Protection) account(c *gin.Context, action, email string) bool {
	limit, window := 10, time.Minute
	if action == "register" {
		limit, window = 3, time.Hour
	}
	return p.allow(c, "account:"+action+":"+strings.ToLower(strings.TrimSpace(email)), limit, window)
}

// Acquire immediately before invoking bcrypt, after the bounded body is read.
func (p *Protection) acquirePassword(c *gin.Context) (func(), bool) {
	select {
	case p.passwordSlots <- struct{}{}:
		return func() { <-p.passwordSlots }, true
	default:
		c.Header("Retry-After", "1")
		writeError(c, 429, "rate_limited", "authentication busy")
		return nil, false
	}
}

func (p *Protection) groupMutation(c *gin.Context) {
	user, ok := auth.UserIDFromContext(c.Request.Context())
	if !ok {
		writeError(c, 401, "unauthenticated", "authentication required")
		return
	}
	if !p.allow(c, "group:"+strconv.FormatUint(user, 10), 30, time.Minute) {
		return
	}
	c.Next()
}
