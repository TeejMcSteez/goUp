package server

import (
	"crypto/rand"
	"sync"
	"time"
)

// expiringStore keeps values in memory under random, unguessable ids until
// they expire. Contents are lost on restart.
type expiringStore[T any] struct {
	mu      sync.Mutex
	ttl     time.Duration
	entries map[string]expiringEntry[T]
}

type expiringEntry[T any] struct {
	value   T
	expires time.Time
}

func newExpiringStore[T any](ttl time.Duration) *expiringStore[T] {
	return &expiringStore[T]{ttl: ttl, entries: make(map[string]expiringEntry[T])}
}

// put stores value and returns its id, dropping expired entries on the way.
func (s *expiringStore[T]) put(value T) string {
	id := rand.Text()
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, e := range s.entries {
		if now.After(e.expires) {
			delete(s.entries, k)
		}
	}
	s.entries[id] = expiringEntry[T]{value: value, expires: now.Add(s.ttl)}
	return id
}

func (s *expiringStore[T]) get(id string) (T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lookup(id)
}

// take is get, but the value can only be read once.
func (s *expiringStore[T]) take(id string) (T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.lookup(id)
	delete(s.entries, id)
	return value, ok
}

func (s *expiringStore[T]) lookup(id string) (T, bool) {
	e, ok := s.entries[id]
	if !ok || time.Now().After(e.expires) {
		var zero T
		return zero, false
	}
	return e.value, true
}
