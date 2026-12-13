package store

import (
	"bytes"
	"context"
	"errors"
	"math"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"

	"tinycache/internal/metrics"
)

func TestStoreCRUDAndDefensiveCopy(t *testing.T) {
	m := metrics.New()
	s := New(1024, RealClock{}, m)

	orig := []byte("hello")
	if err := s.Set("greeting", orig, 0); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	orig[0] = 'X' // mutate caller slice after Set

	got, ok := s.Get("greeting")
	if !ok || string(got) != "hello" {
		t.Fatalf("expected 'hello', got %q (ok=%v)", got, ok)
	}
	got[0] = 'Y' // mutate returned slice after Get

	got2, ok := s.Get("greeting")
	if !ok || string(got2) != "hello" {
		t.Fatalf("expected defensive copy 'hello', got %q", got2)
	}

	if s.Size() != 1 || s.UsedBytes() != int64(len("greeting")+len("hello")) {
		t.Fatalf("unexpected size=%d usedBytes=%d", s.Size(), s.UsedBytes())
	}

	if !s.Delete("greeting") {
		t.Fatal("expected Delete to return true")
	}
	if s.Delete("greeting") {
		t.Fatal("expected second Delete to return false")
	}
	if s.Size() != 0 || s.UsedBytes() != 0 {
		t.Fatalf("expected empty store after delete, got size=%d usedBytes=%d", s.Size(), s.UsedBytes())
	}
	if m.CacheHits() != 2 || m.CacheMisses() != 0 {
		t.Fatalf("unexpected hits/misses: hits=%d misses=%d", m.CacheHits(), m.CacheMisses())
	}
}

func TestBinaryValues(t *testing.T) {
	s := New(1024, RealClock{}, nil)
	bin := []byte{0x00, 0xff, '\r', '\n', 0x01, 0x00}
	if err := s.Set("bin", bin, 0); err != nil {
		t.Fatalf("Set binary failed: %v", err)
	}
	got, ok := s.Get("bin")
	if !ok || !bytes.Equal(got, bin) {
		t.Fatalf("binary mismatch: got %v want %v", got, bin)
	}
}

func TestDeterministicExpirationAndWorker(t *testing.T) {
	clk := NewMockClock(time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC))
	m := metrics.New()
	s := New(4096, clk, m)

	if err := s.Set("session", []byte("active"), 10*time.Second); err != nil {
		t.Fatalf("Set with TTL failed: %v", err)
	}
	if ttl := s.TTL("session"); ttl != 10 {
		t.Fatalf("expected TTL 10, got %d", ttl)
	}
	if pttl := s.PTTL("session"); pttl != 10000 {
		t.Fatalf("expected PTTL 10000, got %d", pttl)
	}

	clk.Advance(4 * time.Second)
	if ttl := s.TTL("session"); ttl != 6 {
		t.Fatalf("expected TTL 6 after 4s, got %d", ttl)
	}

	// Overwrite clears previous expiration unless TTL supplied.
	if err := s.Set("session", []byte("persistent"), 0); err != nil {
		t.Fatalf("overwrite Set failed: %v", err)
	}
	if ttl := s.TTL("session"); ttl != -1 {
		t.Fatalf("expected TTL -1 after overwrite without TTL, got %d", ttl)
	}

	// Set expiration again, verify INCR preserves it, then expire.
	if err := s.Set("counter", []byte("5"), 20*time.Second); err != nil {
		t.Fatalf("Set counter failed: %v", err)
	}
	next, err := s.Increment("counter", 1)
	if err != nil || next != 6 {
		t.Fatalf("expected counter=6, got %d err=%v", next, err)
	}
	if ttl := s.TTL("counter"); ttl != 20 {
		t.Fatalf("expected INCR to preserve TTL 20, got %d", ttl)
	}

	clk.Advance(20 * time.Second)
	if _, ok := s.Get("counter"); ok {
		t.Fatal("expected expired key to miss on Get")
	}
	if ttl := s.TTL("counter"); ttl != -2 {
		t.Fatalf("expected TTL -2 for expired key, got %d", ttl)
	}
	if m.ExpiredKeys() != 1 {
		t.Fatalf("expected 1 expired key recorded, got %d", m.ExpiredKeys())
	}

	// Verify active expiration worker cleans up and exits cleanly on cancel.
	if err := s.Set("temp", []byte("123"), 5*time.Second); err != nil {
		t.Fatalf("Set temp failed: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := s.StartExpirationWorker(ctx, 10*time.Millisecond)
	clk.Advance(6 * time.Second)

	deadline := time.Now().Add(time.Second)
	for s.Size() > 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done

	if s.Exists("temp") {
		t.Fatal("expected active expiration worker to purge expired key")
	}
}

func TestPersistAndExpireEdgeCases(t *testing.T) {
	clk := NewMockClock(time.Now())
	s := New(1024, clk, nil)

	if s.Expire("missing", time.Second) {
		t.Fatal("expected Expire on missing key to return false")
	}
	if s.Persist("missing") {
		t.Fatal("expected Persist on missing key to return false")
	}

	_ = s.Set("k", []byte("v"), 0)
	if s.Persist("k") {
		t.Fatal("expected Persist on persistent key to return false")
	}
	if !s.Expire("k", 10*time.Second) {
		t.Fatal("expected Expire on live key to return true")
	}
	if !s.Persist("k") {
		t.Fatal("expected Persist on volatile key to return true")
	}
	if s.TTL("k") != -1 {
		t.Fatalf("expected TTL -1 after Persist, got %d", s.TTL("k"))
	}
	if !s.Expire("k", 0) {
		t.Fatal("expected Expire <= 0 on live key to delete and return true")
	}
	if s.Exists("k") {
		t.Fatal("expected key to be deleted by Expire(..., 0)")
	}
}

func TestLRUEvictionAndCapacityGuard(t *testing.T) {
	m := metrics.New()
	// Each entry ("kX", "vvv") uses 2 + 3 = 5 bytes; maxBytes = 12 fits 2 entries (10 bytes).
	s := New(12, RealClock{}, m)

	_ = s.Set("k1", []byte("vvv"), 0) // LRU: [k1]
	_ = s.Set("k2", []byte("vvv"), 0) // LRU: [k2, k1]
	if _, ok := s.Get("k1"); !ok {    // Touch k1 -> LRU: [k1, k2]
		t.Fatal("expected k1 hit")
	}

	_ = s.Set("k3", []byte("vvv"), 0) // Evicts k2 -> LRU: [k3, k1]
	if s.Exists("k2") {
		t.Fatal("expected least recently used key k2 to be evicted")
	}
	if !s.Exists("k1") || !s.Exists("k3") {
		t.Fatal("expected k1 and k3 to remain")
	}
	if m.EvictedKeys() != 1 {
		t.Fatalf("expected 1 evicted key, got %d", m.EvictedKeys())
	}

	// Reject oversized entry without evicting k1 or k3.
	err := s.Set("big", []byte("0123456789abcdef"), 0)
	if !errors.Is(err, ErrValueTooLarge) {
		t.Fatalf("expected ErrValueTooLarge, got %v", err)
	}
	if !s.Exists("k1") || !s.Exists("k3") || s.UsedBytes() != 10 {
		t.Fatalf("oversized Set corrupted existing entries; usedBytes=%d", s.UsedBytes())
	}
}

func TestIncrementOverflowAndNonInt(t *testing.T) {
	s := New(1024, RealClock{}, nil)

	_ = s.Set("str", []byte("abc"), 0)
	if _, err := s.Increment("str", 1); !errors.Is(err, ErrNotInteger) {
		t.Fatalf("expected ErrNotInteger, got %v", err)
	}

	_ = s.Set("max", []byte(strconv.FormatInt(math.MaxInt64, 10)), 0)
	if _, err := s.Increment("max", 1); !errors.Is(err, ErrIntOverflow) {
		t.Fatalf("expected ErrIntOverflow on MaxInt64+1, got %v", err)
	}

	_ = s.Set("min", []byte(strconv.FormatInt(math.MinInt64, 10)), 0)
	if _, err := s.Increment("min", -1); !errors.Is(err, ErrIntOverflow) {
		t.Fatalf("expected ErrIntOverflow on MinInt64-1, got %v", err)
	}
}

func TestMGetMSetAndKeysGlob(t *testing.T) {
	s := New(4096, RealClock{}, nil)

	err := s.MSet([]KeyValue{
		{Key: "user/1", Value: []byte("alice")},
		{Key: "user/2", Value: []byte("bob")},
		{Key: "session:1", Value: []byte("xyz")},
	})
	if err != nil {
		t.Fatalf("MSet failed: %v", err)
	}

	vals, found := s.MGet([]string{"user/1", "missing", "session:1"})
	if !found[0] || string(vals[0]) != "alice" || found[1] || !found[2] || string(vals[2]) != "xyz" {
		t.Fatalf("unexpected MGet results: vals=%v found=%v", vals, found)
	}

	keys, err := s.Keys("user/*")
	if err != nil {
		t.Fatalf("Keys failed: %v", err)
	}
	sort.Strings(keys)
	if len(keys) != 2 || keys[0] != "user/1" || keys[1] != "user/2" {
		t.Fatalf("unexpected Keys('user/*') result: %v", keys)
	}
}

func TestConcurrentIncrements(t *testing.T) {
	s := New(64*1024, RealClock{}, nil)
	const workers = 32
	const iters = 250

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < iters; j++ {
				if _, err := s.Increment("counter", 1); err != nil {
					t.Errorf("Increment error: %v", err)
				}
			}
		}()
	}
	wg.Wait()

	got, ok := s.Get("counter")
	if !ok || string(got) != strconv.Itoa(workers*iters) {
		t.Fatalf("expected %d, got %q (ok=%v)", workers*iters, got, ok)
	}
}

func TestMemoryAccountingConsistency(t *testing.T) {
	clk := NewMockClock(time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC))
	s := New(50, clk, nil)

	assertBytes := func(want int64) {
		t.Helper()
		if got := s.UsedBytes(); got != want {
			t.Fatalf("UsedBytes() = %d, want %d", got, want)
		}
	}

	_ = s.Set("a", []byte("12345"), 0) // 1 + 5 = 6
	assertBytes(6)

	_ = s.Set("a", []byte("12"), 0) // overwrite smaller: 1 + 2 = 3
	assertBytes(3)

	_ = s.Set("b", []byte("123456789"), 5*time.Second) // 1 + 9 = 10 -> total 13
	assertBytes(13)

	_, _ = s.Increment("a", 100) // "12" -> "112" (1 + 3 = 4) -> total 14
	assertBytes(14)

	clk.Advance(5 * time.Second)
	s.PurgeExpired() // removes "b" (10) -> total 4
	assertBytes(4)

	_ = s.Delete("a") // total 0
	assertBytes(0)
}

func TestStoreInspectMRUOrderAndExpiry(t *testing.T) {
	clk := NewMockClock(time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC))
	s := New(1024, clk, nil)

	_ = s.Set("oldest", []byte("1"), 0)
	_ = s.Set("temp", []byte("2"), 5*time.Second)
	_ = s.Set("newest", []byte("3"), 0)
	_, _ = s.Get("oldest") // touch oldest -> MRU order: [oldest, newest, temp]

	items := s.Inspect(0)
	if len(items) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(items))
	}
	if items[0].Key != "oldest" || items[1].Key != "newest" || items[2].Key != "temp" {
		t.Fatalf("unexpected MRU order: %+v", items)
	}
	if items[0].TTLMillis != -1 || items[2].TTLMillis != 5000 {
		t.Fatalf("unexpected TTLs: %+v", items)
	}

	limited := s.Inspect(2)
	if len(limited) != 2 || limited[0].Key != "oldest" || limited[1].Key != "newest" {
		t.Fatalf("unexpected limited Inspect(2): %+v", limited)
	}

	page2, total := s.InspectPage(1, 2, "")
	if total != 3 || len(page2) != 2 || page2[0].Key != "newest" || page2[1].Key != "temp" {
		t.Fatalf("unexpected InspectPage(1,2): total=%d entries=%+v", total, page2)
	}

	filtered, fTotal := s.InspectPage(0, 10, "NEW")
	if fTotal != 1 || len(filtered) != 1 || filtered[0].Key != "newest" {
		t.Fatalf("unexpected filtered InspectPage: total=%d entries=%+v", fTotal, filtered)
	}

	clk.Advance(5 * time.Second)
	itemsAfter := s.Inspect(0)
	if len(itemsAfter) != 2 || itemsAfter[0].Key != "oldest" || itemsAfter[1].Key != "newest" {
		t.Fatalf("expected expired key removed by Inspect, got %+v", itemsAfter)
	}
}
