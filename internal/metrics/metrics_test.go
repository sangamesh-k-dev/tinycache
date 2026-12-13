package metrics

import (
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMetricsCountersAndInfo(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	m := NewWithClock(func() time.Time { return now })

	now = now.Add(45 * time.Second)
	m.IncConnectedClients()
	m.IncConnectedClients()
	m.DecConnectedClients()
	m.IncTotalCommands()
	m.IncCacheHits()
	m.IncCacheMisses()
	m.AddExpiredKeys(3)
	m.AddEvictedKeys(2)

	snap := m.Snapshot(6380, 1024, 65536, 12)
	info := FormatInfo(snap)

	expected := []string{
		"tinycache_version:0.1.0",
		"uptime_seconds:45",
		"tcp_port:6380",
		"connected_clients:1",
		"logical_used_bytes:1024",
		"logical_max_bytes:65536",
		"total_commands_processed:1",
		"cache_hits:1",
		"cache_misses:1",
		"expired_keys:3",
		"evicted_keys:2",
		"keys:12",
	}
	for _, want := range expected {
		if !strings.Contains(info, want) {
			t.Fatalf("INFO output missing %q:\n%s", want, info)
		}
	}
}

func TestMetricsConcurrency(t *testing.T) {
	m := New()
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 1000; j++ {
				m.IncTotalCommands()
				m.IncCacheHits()
			}
		}()
	}
	wg.Wait()

	if m.TotalCommands() != 32000 || m.CacheHits() != 32000 {
		t.Fatalf("unexpected concurrent counts: commands=%d hits=%d", m.TotalCommands(), m.CacheHits())
	}
}
