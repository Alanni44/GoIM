// Package presence maintains TTL-bound user-to-Gateway routes.
package presence

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

const keyPrefix = "goim:presence:user:"

// ErrRouteLost requires the gateway to reconnect its unroutable sockets. It
// includes expired routes and ownership transferred to another gateway.
var ErrRouteLost = errors.New("presence route is missing or owned by another gateway")

// Repository stores the Gateway that currently owns a user's WebSocket route.
type Repository interface {
	Set(ctx context.Context, userID, gatewayID string, ttl time.Duration) error
	RenewIfOwned(ctx context.Context, userID, gatewayID string, ttl time.Duration) error
	Get(ctx context.Context, userID string) (gatewayID string, ok bool, err error)
	DeleteIfOwned(ctx context.Context, userID, gatewayID string) error
}

type Store interface {
	Set(context.Context, string, string, time.Duration) error
	ExpireIfValue(context.Context, string, string, time.Duration) error
	Get(context.Context, string) (string, bool, error)
	DeleteIfValue(context.Context, string, string) error
}

type repository struct{ store Store }

func NewRepository(store Store) Repository { return &repository{store: store} }

func (r *repository) Set(ctx context.Context, userID, gatewayID string, ttl time.Duration) error {
	return r.store.Set(ctx, presenceKey(userID), gatewayID, ttl)
}

func (r *repository) Get(ctx context.Context, userID string) (string, bool, error) {
	return r.store.Get(ctx, presenceKey(userID))
}

func (r *repository) RenewIfOwned(ctx context.Context, userID, gatewayID string, ttl time.Duration) error {
	return r.store.ExpireIfValue(ctx, presenceKey(userID), gatewayID, ttl)
}

func (r *repository) DeleteIfOwned(ctx context.Context, userID, gatewayID string) error {
	return r.store.DeleteIfValue(ctx, presenceKey(userID), gatewayID)
}

func presenceKey(userID string) string { return keyPrefix + userID }

// RedisStore is the production Store implementation. Its delete script makes
// cleanup conditional, preventing an old connection from removing a new route.
type RedisStore struct{ client redis.UniversalClient }

func NewRedisStore(client redis.UniversalClient) *RedisStore { return &RedisStore{client: client} }

func (s *RedisStore) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	return s.client.Set(ctx, key, value, ttl).Err()
}

func (s *RedisStore) Get(ctx context.Context, key string) (string, bool, error) {
	value, err := s.client.Get(ctx, key).Result()
	if err == redis.Nil {
		return "", false, nil
	}
	return value, err == nil, err
}

var deleteIfValueScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
  return redis.call("DEL", KEYS[1])
end
return 0`)

var expireIfValueScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
  return redis.call("PEXPIRE", KEYS[1], ARGV[2])
end
return 0`)

func (s *RedisStore) ExpireIfValue(ctx context.Context, key, value string, ttl time.Duration) error {
	renewed, err := expireIfValueScript.Run(ctx, s.client, []string{key}, value, ttl.Milliseconds()).Int()
	if err != nil {
		return err
	}
	if renewed == 0 {
		return ErrRouteLost
	}
	return nil
}

func (s *RedisStore) DeleteIfValue(ctx context.Context, key, value string) error {
	return deleteIfValueScript.Run(ctx, s.client, []string{key}, value).Err()
}

// MemoryStore is a deterministic Store for unit tests and local wiring tests.
type MemoryStore struct {
	mu      sync.Mutex
	entries map[string]memoryEntry
}

type memoryEntry struct {
	value     string
	expiresAt time.Time
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{entries: make(map[string]memoryEntry)} }

func (s *MemoryStore) Set(_ context.Context, key, value string, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries[key] = memoryEntry{value: value, expiresAt: time.Now().Add(ttl)}
	return nil
}

func (s *MemoryStore) Get(_ context.Context, key string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[key]
	if !ok || time.Now().After(entry.expiresAt) {
		delete(s.entries, key)
		return "", false, nil
	}
	return entry.value, true, nil
}

func (s *MemoryStore) ExpireIfValue(_ context.Context, key, value string, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[key]
	if ok && entry.value == value && time.Now().Before(entry.expiresAt) {
		entry.expiresAt = time.Now().Add(ttl)
		s.entries[key] = entry
		return nil
	}
	return ErrRouteLost
}

func (s *MemoryStore) DeleteIfValue(_ context.Context, key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[key]
	if ok && time.Now().After(entry.expiresAt) {
		delete(s.entries, key)
		return nil
	}
	if ok && entry.value == value {
		delete(s.entries, key)
	}
	return nil
}
