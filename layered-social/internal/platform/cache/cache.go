// Package cache provides a generic, JSON-backed read-through cache. It is
// written once and reused for any entity: cache.NewRedisStore[domain.User]
// today, cache.NewRedisStore[domain.Post] tomorrow, with no new Redis code.
//
// Store is an interface so services depend on "a cache," never on Redis
// directly, and so caching can be disabled entirely by swapping in
// NoopStore — no "if redis enabled" branches anywhere outside main.go.
package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/go-redis/redis/v8"
)

type Store[T any] interface {
	// Get reports (value, true, nil) on a hit, (nil, false, nil) on a
	// clean miss, and (nil, false, err) only on an actual failure — the
	// three states are never conflated.
	Get(ctx context.Context, id string) (*T, bool, error)
	Set(ctx context.Context, id string, value *T) error
	Delete(ctx context.Context, id string) error
}

type RedisStore[T any] struct {
	rdb    *redis.Client
	prefix string
	ttl    time.Duration
}

func NewRedisStore[T any](rdb *redis.Client, prefix string, ttl time.Duration) *RedisStore[T] {
	return &RedisStore[T]{rdb: rdb, prefix: prefix, ttl: ttl}
}

func (s *RedisStore[T]) key(id string) string {
	return fmt.Sprintf("%s-%s", s.prefix, id)
}

func (s *RedisStore[T]) Get(ctx context.Context, id string) (*T, bool, error) {
	data, err := s.rdb.Get(ctx, s.key(id)).Result()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}

	var value T
	if err := json.Unmarshal([]byte(data), &value); err != nil {
		return nil, false, err
	}
	return &value, true, nil
}

func (s *RedisStore[T]) Set(ctx context.Context, id string, value *T) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return s.rdb.SetEX(ctx, s.key(id), data, s.ttl).Err()
}

func (s *RedisStore[T]) Delete(ctx context.Context, id string) error {
	return s.rdb.Del(ctx, s.key(id)).Err()
}

// NoopStore is the cache used when caching is disabled: every Get misses,
// Set/Delete do nothing. Callers can't tell the difference from a Store
// that's simply always cold.
type NoopStore[T any] struct{}

func (NoopStore[T]) Get(ctx context.Context, id string) (*T, bool, error) { return nil, false, nil }
func (NoopStore[T]) Set(ctx context.Context, id string, value *T) error   { return nil }
func (NoopStore[T]) Delete(ctx context.Context, id string) error          { return nil }

func NewClient(addr, password string, db int) *redis.Client {
	return redis.NewClient(&redis.Options{
		Addr:     addr,
		Password: password,
		DB:       db,
	})
}
