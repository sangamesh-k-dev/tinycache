package store

import (
	"context"
	"sync"
	"time"
)

// Clock provides the current time so expiration logic can be tested deterministically.
type Clock interface {
	Now() time.Time
}

// RealClock delegates to the system wall clock.
type RealClock struct{}

// Now returns the current system time.
func (RealClock) Now() time.Time {
	return time.Now()
}

// MockClock is a thread-safe controllable clock for deterministic tests.
type MockClock struct {
	mu  sync.Mutex
	now time.Time
}

// NewMockClock initializes a MockClock at the given start time.
func NewMockClock(start time.Time) *MockClock {
	return &MockClock{now: start}
}

// Now returns the current mock time.
func (c *MockClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance moves the mock clock forward by d.
func (c *MockClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// Set sets the mock clock to an exact timestamp.
func (c *MockClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}

func isExpired(entry *Entry, now time.Time) bool {
	return !entry.ExpiresAt.IsZero() && !now.Before(entry.ExpiresAt)
}

// PurgeExpired removes all expired keys and returns the number of entries removed.
func (s *Store) PurgeExpired() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.clock.Now()
	removed := 0
	for key, entry := range s.items {
		if isExpired(entry, now) {
			s.removeEntryLocked(key, entry)
			removed++
		}
	}
	if removed > 0 && s.metrics != nil {
		s.metrics.AddExpiredKeys(int64(removed))
	}
	return removed
}

// StartExpirationWorker runs periodic active expiration until ctx is cancelled.
// The returned channel closes once the background worker exits.
func (s *Store) StartExpirationWorker(ctx context.Context, interval time.Duration) <-chan struct{} {
	done := make(chan struct{})
	if interval <= 0 {
		close(done)
		return done
	}

	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.PurgeExpired()
			}
		}
	}()

	return done
}
