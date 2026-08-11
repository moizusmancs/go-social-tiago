// Package ratelimiter provides a per-key fixed-window request limiter.
package ratelimiter

import (
	"sync"
	"time"
)

type Limiter interface {
	Allow(key string) (allowed bool, retryAfter time.Duration)
}

// FixedWindow allows up to `limit` requests per key within `window`. A
// key's window starts on its first request and is not extended by
// subsequent requests inside it. The whole check-and-increment happens
// under one lock, so — unlike a check-then-act split across a read lock
// and a write lock — concurrent requests for the same key can't both
// observe "under the limit" and both be admitted.
type FixedWindow struct {
	mu     sync.Mutex
	counts map[string]int
	limit  int
	window time.Duration
}

func NewFixedWindow(limit int, window time.Duration) *FixedWindow {
	return &FixedWindow{
		counts: make(map[string]int),
		limit:  limit,
		window: window,
	}
}

func (l *FixedWindow) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	count, exists := l.counts[key]
	if !exists {
		l.counts[key] = 1
		go l.expire(key)
		return true, 0
	}

	if count >= l.limit {
		return false, l.window
	}

	l.counts[key]++
	return true, 0
}

func (l *FixedWindow) expire(key string) {
	time.Sleep(l.window)
	l.mu.Lock()
	delete(l.counts, key)
	l.mu.Unlock()
}
