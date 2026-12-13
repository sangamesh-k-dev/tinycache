package metrics

import (
	"fmt"
	"sync/atomic"
	"time"
)

// Version is the current TinyCache release identifier.
const Version = "0.1.0"

// Metrics tracks synchronized server and cache statistics.
type Metrics struct {
	startTime        time.Time
	nowFn            func() time.Time
	connectedClients atomic.Int64
	totalCommands    atomic.Int64
	cacheHits        atomic.Int64
	cacheMisses      atomic.Int64
	expiredKeys      atomic.Int64
	evictedKeys      atomic.Int64
}

// Snapshot represents a point-in-time view of server and storage metrics.
type Snapshot struct {
	Version          string
	UptimeSeconds    int64
	TCPPort          int
	ConnectedClients int64
	LogicalUsedBytes int64
	LogicalMaxBytes  int64
	TotalCommands    int64
	CacheHits        int64
	CacheMisses      int64
	ExpiredKeys      int64
	EvictedKeys      int64
	Keys             int
}

// New creates a new Metrics collector anchored at time.Now().
func New() *Metrics {
	return NewWithClock(time.Now)
}

// NewWithClock creates a new Metrics collector using an injectable clock function.
func NewWithClock(nowFn func() time.Time) *Metrics {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Metrics{
		startTime: nowFn(),
		nowFn:     nowFn,
	}
}

func (m *Metrics) IncConnectedClients() int64 { return m.connectedClients.Add(1) }
func (m *Metrics) DecConnectedClients() int64 { return m.connectedClients.Add(-1) }
func (m *Metrics) ConnectedClients() int64    { return m.connectedClients.Load() }

func (m *Metrics) IncTotalCommands() int64 { return m.totalCommands.Add(1) }
func (m *Metrics) TotalCommands() int64    { return m.totalCommands.Load() }

func (m *Metrics) IncCacheHits() int64 { return m.cacheHits.Add(1) }
func (m *Metrics) CacheHits() int64    { return m.cacheHits.Load() }

func (m *Metrics) IncCacheMisses() int64 { return m.cacheMisses.Add(1) }
func (m *Metrics) CacheMisses() int64    { return m.cacheMisses.Load() }

func (m *Metrics) AddExpiredKeys(n int64) int64 { return m.expiredKeys.Add(n) }
func (m *Metrics) ExpiredKeys() int64           { return m.expiredKeys.Load() }

func (m *Metrics) AddEvictedKeys(n int64) int64 { return m.evictedKeys.Add(n) }
func (m *Metrics) EvictedKeys() int64           { return m.evictedKeys.Load() }

// UptimeSeconds returns elapsed seconds since server start (clamped to >= 0).
func (m *Metrics) UptimeSeconds() int64 {
	d := m.nowFn().Sub(m.startTime)
	if d < 0 {
		return 0
	}
	return int64(d.Seconds())
}

// Snapshot builds a complete metrics snapshot combined with storage gauges.
func (m *Metrics) Snapshot(tcpPort int, usedBytes, maxBytes int64, keys int) Snapshot {
	return Snapshot{
		Version:          Version,
		UptimeSeconds:    m.UptimeSeconds(),
		TCPPort:          tcpPort,
		ConnectedClients: m.ConnectedClients(),
		LogicalUsedBytes: usedBytes,
		LogicalMaxBytes:  maxBytes,
		TotalCommands:    m.TotalCommands(),
		CacheHits:        m.CacheHits(),
		CacheMisses:      m.CacheMisses(),
		ExpiredKeys:      m.ExpiredKeys(),
		EvictedKeys:      m.EvictedKeys(),
		Keys:             keys,
	}
}

// FormatInfo formats a Snapshot in Redis-style INFO sections using CRLF line endings.
func FormatInfo(s Snapshot) string {
	return fmt.Sprintf(
		"# Server\r\ntinycache_version:%s\r\nuptime_seconds:%d\r\ntcp_port:%d\r\n\r\n"+
			"# Clients\r\nconnected_clients:%d\r\n\r\n"+
			"# Memory\r\nlogical_used_bytes:%d\r\nlogical_max_bytes:%d\r\n\r\n"+
			"# Stats\r\ntotal_commands_processed:%d\r\ncache_hits:%d\r\ncache_misses:%d\r\nexpired_keys:%d\r\nevicted_keys:%d\r\n\r\n"+
			"# Keyspace\r\nkeys:%d\r\n",
		s.Version,
		s.UptimeSeconds,
		s.TCPPort,
		s.ConnectedClients,
		s.LogicalUsedBytes,
		s.LogicalMaxBytes,
		s.TotalCommands,
		s.CacheHits,
		s.CacheMisses,
		s.ExpiredKeys,
		s.EvictedKeys,
		s.Keys,
	)
}
