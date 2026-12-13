package benchmarks

import (
	"context"
	"fmt"
	"net"
	"sort"
	"sync/atomic"
	"testing"
	"time"

	"tinycache/internal/config"
	"tinycache/internal/metrics"
	"tinycache/internal/protocol"
	"tinycache/internal/server"
	"tinycache/internal/store"
)

func BenchmarkStoreSet(b *testing.B) {
	s := store.New(64*1024*1024, store.RealClock{}, nil)
	val := []byte("benchmark-value-payload-0123456789")
	keys := make([]string, 1024)
	for i := range keys {
		keys[i] = fmt.Sprintf("key:%d", i)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := s.Set(keys[i&1023], val, 0); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkStoreGet(b *testing.B) {
	s := store.New(64*1024*1024, store.RealClock{}, nil)
	val := []byte("benchmark-value-payload-0123456789")
	keys := make([]string, 1024)
	for i := range keys {
		keys[i] = fmt.Sprintf("key:%d", i)
		_ = s.Set(keys[i], val, 0)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := s.Get(keys[i&1023]); !ok {
			b.Fatal("expected cache hit")
		}
	}
}

func BenchmarkStoreMixed80Read20Write(b *testing.B) {
	s := store.New(64*1024*1024, store.RealClock{}, nil)
	val := []byte("benchmark-value-payload-0123456789")
	keys := make([]string, 1024)
	for i := range keys {
		keys[i] = fmt.Sprintf("key:%d", i)
		_ = s.Set(keys[i], val, 0)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		k := keys[i&1023]
		if i%5 == 0 {
			if err := s.Set(k, val, 0); err != nil {
				b.Fatal(err)
			}
		} else {
			s.Get(k)
		}
	}
}

func BenchmarkStoreEviction(b *testing.B) {
	// Capacity holds ~100 entries (~44 bytes each) to force steady LRU eviction.
	s := store.New(4096, store.RealClock{}, nil)
	val := []byte("benchmark-value-payload-0123456789")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		k := fmt.Sprintf("evict:%d", i)
		if err := s.Set(k, val, 0); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkStoreParallel(b *testing.B) {
	s := store.New(64*1024*1024, store.RealClock{}, nil)
	val := []byte("benchmark-value-payload-0123456789")
	for i := 0; i < 1024; i++ {
		_ = s.Set(fmt.Sprintf("p:%d", i), val, 0)
	}

	var seq atomic.Int64
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			n := seq.Add(1)
			k := fmt.Sprintf("p:%d", n&1023)
			if n%5 == 0 {
				_ = s.Set(k, val, 0)
			} else {
				s.Get(k)
			}
		}
	})
}

func startBenchServer(b *testing.B) (string, func()) {
	b.Helper()
	cfg := config.Default()
	cfg.Port = 0
	cfg.MaxClients = 512

	m := metrics.New()
	s := store.New(cfg.MaxMemory, store.RealClock{}, m)
	srv := server.New(cfg, s, m, nil)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatalf("listen failed: %v", err)
	}
	go func() {
		_ = srv.Serve(ln)
	}()

	stop := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
	return ln.Addr().String(), stop
}

func BenchmarkTCPSet(b *testing.B) {
	addr, stop := startBenchServer(b)
	defer stop()

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		b.Fatal(err)
	}
	defer conn.Close()

	parser := protocol.NewParser(conn, 4*1024*1024, 1024)
	cmd, _ := protocol.EncodeCommand("SET", "bench-key", "bench-value-123456")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := conn.Write(cmd); err != nil {
			b.Fatal(err)
		}
		if _, err := parser.ReadValue(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTCPGet(b *testing.B) {
	addr, stop := startBenchServer(b)
	defer stop()

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		b.Fatal(err)
	}
	defer conn.Close()

	parser := protocol.NewParser(conn, 4*1024*1024, 1024)
	setCmd, _ := protocol.EncodeCommand("SET", "bench-key", "bench-value-123456")
	_, _ = conn.Write(setCmd)
	_, _ = parser.ReadValue()

	getCmd, _ := protocol.EncodeCommand("GET", "bench-key")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := conn.Write(getCmd); err != nil {
			b.Fatal(err)
		}
		if _, err := parser.ReadValue(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTCPConcurrentClients(b *testing.B) {
	addr, stop := startBenchServer(b)
	defer stop()

	setCmd, _ := protocol.EncodeCommand("SET", "shared", "value-123456")
	getCmd, _ := protocol.EncodeCommand("GET", "shared")

	setupConn, err := net.Dial("tcp", addr)
	if err != nil {
		b.Fatal(err)
	}
	setupParser := protocol.NewParser(setupConn, 4*1024*1024, 1024)
	_, _ = setupConn.Write(setCmd)
	_, _ = setupParser.ReadValue()
	_ = setupConn.Close()

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			b.Fatal(err)
		}
		defer conn.Close()
		parser := protocol.NewParser(conn, 4*1024*1024, 1024)

		for pb.Next() {
			if _, err := conn.Write(getCmd); err != nil {
				b.Fatal(err)
			}
			if _, err := parser.ReadValue(); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkStoreTTLExpiration(b *testing.B) {
	clk := store.NewMockClock(time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC))
	s := store.New(64*1024*1024, clk, nil)
	val := []byte("ttl-payload")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		k := fmt.Sprintf("ttl:%d", i&1023)
		_ = s.Set(k, val, 10*time.Millisecond)
		if i%1024 == 1023 {
			clk.Advance(20 * time.Millisecond)
			s.PurgeExpired()
		}
	}
}

func BenchmarkTCPLatencyMedianP95(b *testing.B) {
	addr, stop := startBenchServer(b)
	defer stop()

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		b.Fatal(err)
	}
	defer conn.Close()

	parser := protocol.NewParser(conn, 4*1024*1024, 1024)
	setCmd, _ := protocol.EncodeCommand("SET", "lat-key", "lat-val")
	_, _ = conn.Write(setCmd)
	_, _ = parser.ReadValue()

	getCmd, _ := protocol.EncodeCommand("GET", "lat-key")
	// Measure 100-request batches so timer granularity on Windows/VM clocks remains accurate.
	const batchSize = 100
	batches := (b.N + batchSize - 1) / batchSize
	latencies := make([]float64, 0, batches)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i += batchSize {
		n := batchSize
		if i+n > b.N {
			n = b.N - i
		}
		start := time.Now()
		for j := 0; j < n; j++ {
			if _, err := conn.Write(getCmd); err != nil {
				b.Fatal(err)
			}
			if _, err := parser.ReadValue(); err != nil {
				b.Fatal(err)
			}
		}
		elapsedUs := float64(time.Since(start).Nanoseconds()) / 1000.0 / float64(n)
		latencies = append(latencies, elapsedUs)
	}
	b.StopTimer()

	if len(latencies) > 0 {
		sort.Float64s(latencies)
		p50 := latencies[len(latencies)/2]
		p95Idx := (len(latencies) * 95) / 100
		if p95Idx >= len(latencies) {
			p95Idx = len(latencies) - 1
		}
		p95 := latencies[p95Idx]
		b.ReportMetric(p50, "p50-us")
		b.ReportMetric(p95, "p95-us")
	}
}
