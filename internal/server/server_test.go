package server

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"tinycache/internal/config"
	"tinycache/internal/metrics"
	"tinycache/internal/protocol"
	"tinycache/internal/store"
)

func startTestServer(t *testing.T, mutate func(*config.Config)) (*Server, string, func()) {
	t.Helper()
	cfg := config.Default()
	cfg.Port = 0
	cfg.ExpireInterval = 50 * time.Millisecond
	if mutate != nil {
		mutate(&cfg)
	}

	m := metrics.New()
	s := store.New(cfg.MaxMemory, store.RealClock{}, m)
	srv := New(cfg, s, m, nil)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()

	cleanup := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			t.Errorf("shutdown error: %v", err)
		}
		if err := <-errCh; err != nil {
			t.Errorf("serve error: %v", err)
		}
	}

	return srv, ln.Addr().String(), cleanup
}

func dialClient(t *testing.T, addr string) (net.Conn, *protocol.Parser) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	return conn, protocol.NewParser(conn, 4*1024*1024, 1024)
}

func sendCmd(t *testing.T, conn net.Conn, p *protocol.Parser, args ...string) protocol.Value {
	t.Helper()
	raw, err := protocol.EncodeCommand(args...)
	if err != nil {
		t.Fatalf("EncodeCommand failed: %v", err)
	}
	if _, err := conn.Write(raw); err != nil {
		t.Fatalf("conn.Write failed: %v", err)
	}
	val, err := p.ReadValue()
	if err != nil {
		t.Fatalf("ReadValue failed: %v", err)
	}
	return val
}

func TestServerCommandsPipeliningAndFragmentation(t *testing.T) {
	_, addr, cleanup := startTestServer(t, nil)
	defer cleanup()

	conn, p := dialClient(t, addr)
	defer conn.Close()

	// Basic PING / SET / GET
	if v := sendCmd(t, conn, p, "PING"); v.Str != "PONG" {
		t.Fatalf("expected PONG, got %+v", v)
	}
	if v := sendCmd(t, conn, p, "SET", "name", "Sangamesh"); v.Str != "OK" {
		t.Fatalf("expected OK, got %+v", v)
	}
	if v := sendCmd(t, conn, p, "GET", "name"); string(v.Bulk) != "Sangamesh" {
		t.Fatalf("expected Sangamesh, got %+v", v)
	}

	// Fragmented TCP write
	rawSet, _ := protocol.EncodeCommand("SET", "frag", "value123")
	mid := len(rawSet) / 2
	if _, err := conn.Write(rawSet[:mid]); err != nil {
		t.Fatalf("write part 1 failed: %v", err)
	}
	time.Sleep(15 * time.Millisecond)
	if _, err := conn.Write(rawSet[mid:]); err != nil {
		t.Fatalf("write part 2 failed: %v", err)
	}
	v, err := p.ReadValue()
	if err != nil || v.Str != "OK" {
		t.Fatalf("fragmented SET failed: val=%+v err=%v", v, err)
	}

	// Pipelined commands in one Write
	c1, _ := protocol.EncodeCommand("SET", "pipe", "10")
	c2, _ := protocol.EncodeCommand("INCR", "pipe")
	c3, _ := protocol.EncodeCommand("GET", "pipe")
	pipelined := append(append(c1, c2...), c3...)
	if _, err := conn.Write(pipelined); err != nil {
		t.Fatalf("pipelined write failed: %v", err)
	}

	r1, err := p.ReadValue()
	r2, err2 := p.ReadValue()
	r3, err3 := p.ReadValue()
	if err != nil || err2 != nil || err3 != nil {
		t.Fatalf("pipelined read errors: %v %v %v", err, err2, err3)
	}
	if r1.Str != "OK" || r2.Int != 11 || string(r3.Bulk) != "11" {
		t.Fatalf("unexpected pipelined results: %+v %+v %+v", r1, r2, r3)
	}

	// QUIT closes cleanly
	q := sendCmd(t, conn, p, "QUIT")
	if q.Str != "OK" {
		t.Fatalf("QUIT expected OK, got %+v", q)
	}
}

func TestServerConcurrencyAndClientLimits(t *testing.T) {
	_, addr, cleanup := startTestServer(t, func(c *config.Config) {
		c.MaxClients = 4
	})
	defer cleanup()

	// Hold 4 clients open simultaneously.
	conns := make([]net.Conn, 4)
	parsers := make([]*protocol.Parser, 4)
	for i := 0; i < 4; i++ {
		conns[i], parsers[i] = dialClient(t, addr)
		if v := sendCmd(t, conns[i], parsers[i], "PING"); v.Str != "PONG" {
			t.Fatalf("client %d PING failed: %+v", i, v)
		}
	}

	// 5th client should receive max-clients error and be closed.
	extra, extraP := dialClient(t, addr)
	v, err := extraP.ReadValue()
	if err != nil || v.Type != protocol.TypeError || !strings.Contains(v.Str, "max number of clients") {
		t.Fatalf("expected max clients error, got val=%+v err=%v", v, err)
	}
	_ = extra.Close()

	// Concurrent increments across the 4 connected clients.
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				res := sendCmd(t, conns[idx], parsers[idx], "INCR", "shared")
				if res.Type != protocol.TypeInteger {
					t.Errorf("unexpected INCR reply: %+v", res)
				}
			}
		}(i)
	}
	wg.Wait()

	final := sendCmd(t, conns[0], parsers[0], "GET", "shared")
	if string(final.Bulk) != "100" {
		t.Fatalf("expected shared=100, got %+v", final)
	}

	for _, c := range conns {
		_ = c.Close()
	}
}

func TestServerRejectsMalformedAndOversizedWithoutCrashing(t *testing.T) {
	_, addr, cleanup := startTestServer(t, func(c *config.Config) {
		c.MaxKeySize = 32
		c.MaxValueSize = 64
		c.MaxRequestSize = 128
	})
	defer cleanup()

	badConn, badP := dialClient(t, addr)
	_, _ = badConn.Write([]byte(fmt.Sprintf("*1\r\n$%d\r\n%s\r\n", 512, bytes.Repeat([]byte("a"), 512))))
	val, err := badP.ReadValue()
	if err != nil || val.Type != protocol.TypeError {
		t.Fatalf("expected error reply for oversized request, got val=%+v err=%v", val, err)
	}
	_ = badConn.Close()

	// Server remains healthy for subsequent clients.
	goodConn, goodP := dialClient(t, addr)
	defer goodConn.Close()
	if v := sendCmd(t, goodConn, goodP, "PING"); v.Str != "PONG" {
		t.Fatalf("server unhealthy after bad client: %+v", v)
	}
}

func TestServerIdleTimeout(t *testing.T) {
	_, addr, cleanup := startTestServer(t, func(c *config.Config) {
		c.IdleTimeout = 80 * time.Millisecond
	})
	defer cleanup()

	conn, p := dialClient(t, addr)
	defer conn.Close()

	time.Sleep(150 * time.Millisecond)
	_, err := p.ReadValue()
	if err == nil {
		t.Fatal("expected idle connection to be closed by server")
	}
}

func TestServerGracefulShutdownWithActiveClients(t *testing.T) {
	cfg := config.Default()
	cfg.Port = 0
	cfg.ExpireInterval = 20 * time.Millisecond

	m := metrics.New()
	s := store.New(cfg.MaxMemory, store.RealClock{}, m)
	srv := New(cfg, s, m, nil)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}

	serveDone := make(chan error, 1)
	go func() {
		serveDone <- srv.Serve(ln)
	}()

	c1, p1 := dialClient(t, ln.Addr().String())
	c2, p2 := dialClient(t, ln.Addr().String())
	defer c1.Close()
	defer c2.Close()

	if v := sendCmd(t, c1, p1, "PING"); v.Str != "PONG" {
		t.Fatalf("expected PONG, got %+v", v)
	}
	if v := sendCmd(t, c2, p2, "PING"); v.Str != "PONG" {
		t.Fatalf("expected PONG, got %+v", v)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}
	if err := <-serveDone; err != nil {
		t.Fatalf("Serve returned error: %v", err)
	}

	if _, err := p1.ReadValue(); err == nil {
		t.Fatal("expected active client 1 to be closed on shutdown")
	}
	if _, err := p2.ReadValue(); err == nil {
		t.Fatal("expected active client 2 to be closed on shutdown")
	}
}
