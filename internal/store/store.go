package store

import (
	"container/list"
	"encoding/hex"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"tinycache/internal/metrics"
)

// Store is a thread-safe in-memory key-value store with TTL expiration and LRU eviction.
type Store struct {
	mu        sync.Mutex
	items     map[string]*Entry
	lru       *list.List
	lruIndex  map[string]*list.Element
	usedBytes int64
	maxBytes  int64
	clock     Clock
	metrics   *metrics.Metrics
}

// New constructs a Store with the specified logical memory budget, clock, and optional metrics.
func New(maxBytes int64, clock Clock, m *metrics.Metrics) *Store {
	if maxBytes <= 0 {
		maxBytes = 64 * 1024 * 1024
	}
	if clock == nil {
		clock = RealClock{}
	}
	return &Store{
		items:    make(map[string]*Entry),
		lru:      list.New(),
		lruIndex: make(map[string]*list.Element),
		maxBytes: maxBytes,
		clock:    clock,
		metrics:  m,
	}
}

// Set stores a copy of value under key. A ttl of 0 means no expiration.
func (s *Store) Set(key string, value []byte, ttl time.Duration) error {
	if ttl < 0 {
		return ErrInvalidTTL
	}

	newSize := computeEntrySize(key, value)

	s.mu.Lock()
	defer s.mu.Unlock()

	if newSize > s.maxBytes {
		return ErrValueTooLarge
	}

	var expiresAt time.Time
	if ttl > 0 {
		expiresAt = s.clock.Now().Add(ttl)
	}

	s.setLocked(key, value, expiresAt, newSize)
	s.evictIfNeededLocked(key)
	return nil
}

func (s *Store) setLocked(key string, value []byte, expiresAt time.Time, newSize int64) {
	if existing, ok := s.items[key]; ok {
		s.usedBytes += newSize - existing.Size
		existing.Value = cloneBytes(value)
		existing.ExpiresAt = expiresAt
		existing.Size = newSize
		s.touchLocked(key)
		return
	}

	s.items[key] = &Entry{
		Key:       key,
		Value:     cloneBytes(value),
		ExpiresAt: expiresAt,
		Size:      newSize,
	}
	s.usedBytes += newSize
	s.touchLocked(key)
}

// Get returns a defensive copy of the stored value if present and not expired.
func (s *Store) Get(key string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.getLiveLocked(key)
	if !ok {
		if s.metrics != nil {
			s.metrics.IncCacheMisses()
		}
		return nil, false
	}

	s.touchLocked(key)
	if s.metrics != nil {
		s.metrics.IncCacheHits()
	}
	return cloneBytes(entry.Value), true
}

func (s *Store) getLiveLocked(key string) (*Entry, bool) {
	entry, ok := s.items[key]
	if !ok {
		return nil, false
	}
	if isExpired(entry, s.clock.Now()) {
		s.removeEntryLocked(key, entry)
		if s.metrics != nil {
			s.metrics.AddExpiredKeys(1)
		}
		return nil, false
	}
	return entry, true
}

// Delete removes a single live key and reports whether it existed.
func (s *Store) Delete(key string) bool {
	return s.DeleteMany([]string{key}) > 0
}

// DeleteMany atomically deletes all listed live keys and returns how many were removed.
func (s *Store) DeleteMany(keys []string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	var deleted int64
	for _, key := range keys {
		entry, ok := s.getLiveLocked(key)
		if !ok {
			continue
		}
		s.removeEntryLocked(key, entry)
		deleted++
	}
	return deleted
}

// Exists reports whether a live key is present in the store.
func (s *Store) Exists(key string) bool {
	return s.ExistsMany([]string{key}) > 0
}

// ExistsMany counts how many provided keys currently exist (counting duplicate arguments).
func (s *Store) ExistsMany(keys []string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	var count int64
	for _, key := range keys {
		if _, ok := s.getLiveLocked(key); ok {
			count++
		}
	}
	return count
}

// Expire sets a relative TTL on an existing key. Non-positive durations delete the key immediately.
func (s *Store) Expire(key string, ttl time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.getLiveLocked(key)
	if !ok {
		return false
	}
	if ttl <= 0 {
		s.removeEntryLocked(key, entry)
		return true
	}
	entry.ExpiresAt = s.clock.Now().Add(ttl)
	return true
}

// TTL returns remaining lifetime in whole seconds (-2 if missing/expired, -1 if persistent).
func (s *Store) TTL(key string) int64 {
	pttl := s.PTTL(key)
	if pttl < 0 {
		return pttl
	}
	return (pttl + 500) / 1000
}

// PTTL returns remaining lifetime in milliseconds (-2 if missing/expired, -1 if persistent).
func (s *Store) PTTL(key string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.getLiveLocked(key)
	if !ok {
		return -2
	}
	if entry.ExpiresAt.IsZero() {
		return -1
	}
	rem := entry.ExpiresAt.Sub(s.clock.Now()).Milliseconds()
	if rem < 0 {
		return 0
	}
	return rem
}

// Persist removes the expiration from a key. Returns true if an expiration was cleared.
func (s *Store) Persist(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.getLiveLocked(key)
	if !ok || entry.ExpiresAt.IsZero() {
		return false
	}
	entry.ExpiresAt = time.Time{}
	return true
}

// Increment atomically adds delta to an integer key, preserving any existing expiration.
func (s *Store) Increment(key string, delta int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var current int64
	var expiresAt time.Time

	if entry, ok := s.getLiveLocked(key); ok {
		parsed, err := strconv.ParseInt(string(entry.Value), 10, 64)
		if err != nil {
			return 0, ErrNotInteger
		}
		current = parsed
		expiresAt = entry.ExpiresAt
	}

	if (delta > 0 && current > math.MaxInt64-delta) || (delta < 0 && current < math.MinInt64-delta) {
		return 0, ErrIntOverflow
	}

	next := current + delta
	encoded := []byte(strconv.FormatInt(next, 10))
	newSize := computeEntrySize(key, encoded)
	if newSize > s.maxBytes {
		return 0, ErrValueTooLarge
	}

	s.setLocked(key, encoded, expiresAt, newSize)
	s.evictIfNeededLocked(key)
	return next, nil
}

// MGet atomically retrieves defensive copies for multiple keys.
func (s *Store) MGet(keys []string) ([][]byte, []bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	values := make([][]byte, len(keys))
	found := make([]bool, len(keys))

	for i, key := range keys {
		entry, ok := s.getLiveLocked(key)
		if !ok {
			if s.metrics != nil {
				s.metrics.IncCacheMisses()
			}
			continue
		}
		s.touchLocked(key)
		if s.metrics != nil {
			s.metrics.IncCacheHits()
		}
		values[i] = cloneBytes(entry.Value)
		found[i] = true
	}

	return values, found
}

// MSet atomically writes multiple key-value pairs without expiration.
func (s *Store) MSet(pairs []KeyValue) error {
	for _, pair := range pairs {
		if computeEntrySize(pair.Key, pair.Value) > s.maxBytes {
			return ErrValueTooLarge
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, pair := range pairs {
		newSize := computeEntrySize(pair.Key, pair.Value)
		s.setLocked(pair.Key, pair.Value, time.Time{}, newSize)
		s.evictIfNeededLocked(pair.Key)
	}
	return nil
}

// Keys returns all live keys matching the glob pattern (*, ?, [abc]).
func (s *Store) Keys(pattern string) ([]string, error) {
	if !validateGlob(pattern) {
		return nil, errors.New("invalid glob pattern")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.clock.Now()
	var expired int64
	matches := make([]string, 0)

	for key, entry := range s.items {
		if isExpired(entry, now) {
			s.removeEntryLocked(key, entry)
			expired++
			continue
		}
		if matchGlob(pattern, key) {
			matches = append(matches, key)
		}
	}

	if expired > 0 && s.metrics != nil {
		s.metrics.AddExpiredKeys(expired)
	}
	return matches, nil
}

// Size returns the number of live (non-expired) keys in the store.
func (s *Store) Size() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.clock.Now()
	var expired int64
	for key, entry := range s.items {
		if isExpired(entry, now) {
			s.removeEntryLocked(key, entry)
			expired++
		}
	}
	if expired > 0 && s.metrics != nil {
		s.metrics.AddExpiredKeys(expired)
	}
	return len(s.items)
}

// UsedBytes returns the current logical byte usage (keys + values).
func (s *Store) UsedBytes() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.usedBytes
}

// MaxBytes returns the configured logical byte capacity.
func (s *Store) MaxBytes() int64 {
	return s.maxBytes
}

// Inspect returns up to limit live entries ordered from Most Recently Used to Least Recently Used.
// A limit <= 0 returns all live entries.
func (s *Store) Inspect(limit int) []EntrySnapshot {
	entries, _ := s.InspectPage(0, limit, "")
	return entries
}

// InspectPage returns a paginated slice of live entries in MRU-to-LRU order matching filter (case-insensitive substring),
// along with the total number of matching live entries.
func (s *Store) InspectPage(offset, limit int, filter string) ([]EntrySnapshot, int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if offset < 0 {
		offset = 0
	}
	filterLower := strings.ToLower(strings.TrimSpace(filter))

	now := s.clock.Now()
	var expired int64
	capHint := 100
	if limit > 0 && limit < capHint {
		capHint = limit
	}
	out := make([]EntrySnapshot, 0, capHint)
	matched := 0

	for elem := s.lru.Front(); elem != nil; {
		next := elem.Next()
		key := elem.Value.(string)
		entry, ok := s.items[key]
		if !ok {
			s.lru.Remove(elem)
			delete(s.lruIndex, key)
			elem = next
			continue
		}
		if isExpired(entry, now) {
			s.removeEntryLocked(key, entry)
			expired++
			elem = next
			continue
		}

		if filterLower != "" && !strings.Contains(strings.ToLower(key), filterLower) {
			elem = next
			continue
		}

		if matched >= offset && (limit <= 0 || len(out) < limit) {
			ttlMs := int64(-1)
			if !entry.ExpiresAt.IsZero() {
				ttlMs = entry.ExpiresAt.Sub(now).Milliseconds()
				if ttlMs < 0 {
					ttlMs = 0
				}
			}

			out = append(out, EntrySnapshot{
				Key:        key,
				Value:      formatPreviewValue(entry.Value),
				ValueBytes: len(entry.Value),
				EntryBytes: entry.Size,
				TTLMillis:  ttlMs,
			})
		}
		matched++
		elem = next
	}

	if expired > 0 && s.metrics != nil {
		s.metrics.AddExpiredKeys(expired)
	}
	return out, matched
}

func formatPreviewValue(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	return "0x" + hex.EncodeToString(b)
}

func validateGlob(pattern string) bool {
	inClass := false
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '\\':
			i++
			if i >= len(pattern) {
				return false
			}
		case '[':
			inClass = true
		case ']':
			inClass = false
		}
	}
	return !inClass
}

// matchGlob matches Redis-style glob patterns (*, ?, [...], \) across full keys including '/'.
func matchGlob(pattern, name string) bool {
	if pattern == "*" {
		return true
	}
	return matchGlobRec(pattern, name)
}

func matchGlobRec(p, s string) bool {
	for len(p) > 0 {
		switch p[0] {
		case '*':
			for len(p) > 0 && p[0] == '*' {
				p = p[1:]
			}
			if len(p) == 0 {
				return true
			}
			for i := 0; i <= len(s); i++ {
				if matchGlobRec(p, s[i:]) {
					return true
				}
			}
			return false
		case '?':
			if len(s) == 0 {
				return false
			}
			p = p[1:]
			s = s[1:]
		case '\\':
			if len(p) < 2 || len(s) == 0 || p[1] != s[0] {
				return false
			}
			p = p[2:]
			s = s[1:]
		case '[':
			if len(s) == 0 {
				return false
			}
			matched, nextIdx := matchCharClass(p[1:], s[0])
			if !matched {
				return false
			}
			p = p[1+nextIdx:]
			s = s[1:]
		default:
			if len(s) == 0 || p[0] != s[0] {
				return false
			}
			p = p[1:]
			s = s[1:]
		}
	}
	return len(s) == 0
}

func matchCharClass(p string, ch byte) (bool, int) {
	negated := false
	i := 0
	if i < len(p) && (p[i] == '^' || p[i] == '!') {
		negated = true
		i++
	}
	matched := false
	for i < len(p) && p[i] != ']' {
		if i+2 < len(p) && p[i+1] == '-' && p[i+2] != ']' {
			lo, hi := p[i], p[i+2]
			if lo <= ch && ch <= hi {
				matched = true
			}
			i += 3
		} else {
			if p[i] == ch {
				matched = true
			}
			i++
		}
	}
	if i >= len(p) || p[i] != ']' {
		return false, 0
	}
	if negated {
		matched = !matched
	}
	return matched, i + 1
}
