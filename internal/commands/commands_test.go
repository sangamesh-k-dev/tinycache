package commands

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"tinycache/internal/config"
	"tinycache/internal/metrics"
	"tinycache/internal/protocol"
	"tinycache/internal/store"
)

func newTestRegistry() (*Registry, *store.MockClock) {
	clk := store.NewMockClock(time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC))
	cfg := config.Default()
	cfg.MaxKeySize = 16
	cfg.MaxValueSize = 32
	m := metrics.NewWithClock(clk.Now)
	s := store.New(cfg.MaxMemory, clk, m)
	return NewRegistry(s, cfg, m), clk
}

func exec(r *Registry, parts ...string) Result {
	args := make([][]byte, len(parts))
	for i, p := range parts {
		args[i] = []byte(p)
	}
	return r.Execute(args)
}

func TestAllCommandsHappyPath(t *testing.T) {
	reg, clk := newTestRegistry()

	if res := exec(reg, "ping"); res.Value.Type != protocol.TypeSimpleString || res.Value.Str != "PONG" {
		t.Fatalf("PING failed: %+v", res)
	}
	if res := exec(reg, "PING", "hello"); string(res.Value.Bulk) != "hello" {
		t.Fatalf("PING arg failed: %+v", res)
	}
	if res := exec(reg, "ECHO", "hi"); string(res.Value.Bulk) != "hi" {
		t.Fatalf("ECHO failed: %+v", res)
	}

	if res := exec(reg, "SET", "name", "Sangamesh"); res.Value.Str != "OK" {
		t.Fatalf("SET failed: %+v", res)
	}
	if res := exec(reg, "GET", "name"); string(res.Value.Bulk) != "Sangamesh" {
		t.Fatalf("GET failed: %+v", res)
	}
	if res := exec(reg, "EXISTS", "name", "missing", "name"); res.Value.Int != 2 {
		t.Fatalf("EXISTS expected 2, got %+v", res)
	}

	if res := exec(reg, "SET", "session", "active", "EX", "60"); res.Value.Str != "OK" {
		t.Fatalf("SET EX failed: %+v", res)
	}
	if res := exec(reg, "TTL", "session"); res.Value.Int != 60 {
		t.Fatalf("TTL expected 60, got %+v", res)
	}

	if res := exec(reg, "SET", "token", "abc123", "PX", "5000"); res.Value.Str != "OK" {
		t.Fatalf("SET PX failed: %+v", res)
	}
	if res := exec(reg, "PTTL", "token"); res.Value.Int != 5000 {
		t.Fatalf("PTTL expected 5000, got %+v", res)
	}

	if res := exec(reg, "PERSIST", "token"); res.Value.Int != 1 {
		t.Fatalf("PERSIST expected 1, got %+v", res)
	}
	if res := exec(reg, "TTL", "token"); res.Value.Int != -1 {
		t.Fatalf("TTL expected -1 after PERSIST, got %+v", res)
	}

	if res := exec(reg, "EXPIRE", "token", "10"); res.Value.Int != 1 {
		t.Fatalf("EXPIRE expected 1, got %+v", res)
	}
	clk.Advance(10 * time.Second)
	if res := exec(reg, "GET", "token"); !res.Value.IsNull {
		t.Fatalf("expected expired token to return null, got %+v", res)
	}

	if res := exec(reg, "INCR", "counter"); res.Value.Int != 1 {
		t.Fatalf("INCR expected 1, got %+v", res)
	}
	if res := exec(reg, "DECR", "counter"); res.Value.Int != 0 {
		t.Fatalf("DECR expected 0, got %+v", res)
	}

	if res := exec(reg, "MSET", "a", "1", "b", "2"); res.Value.Str != "OK" {
		t.Fatalf("MSET failed: %+v", res)
	}
	mget := exec(reg, "MGET", "a", "missing", "b")
	if len(mget.Value.Array) != 3 || string(mget.Value.Array[0].Bulk) != "1" || !mget.Value.Array[1].IsNull || string(mget.Value.Array[2].Bulk) != "2" {
		t.Fatalf("MGET unexpected: %+v", mget)
	}

	keysRes := exec(reg, "KEYS", "*")
	gotKeys := make([]string, len(keysRes.Value.Array))
	for i, item := range keysRes.Value.Array {
		gotKeys[i] = string(item.Bulk)
	}
	sort.Strings(gotKeys)
	if len(gotKeys) != 5 {
		t.Fatalf("expected 5 live keys, got %v", gotKeys)
	}

	if res := exec(reg, "DBSIZE"); res.Value.Int != 5 {
		t.Fatalf("DBSIZE expected 5, got %+v", res)
	}
	if res := exec(reg, "DEL", "a", "b"); res.Value.Int != 2 {
		t.Fatalf("DEL expected 2, got %+v", res)
	}

	info := exec(reg, "INFO")
	if !strings.Contains(string(info.Value.Bulk), "tinycache_version:0.1.0") {
		t.Fatalf("INFO missing version: %s", info.Value.Bulk)
	}

	quit := exec(reg, "QUIT")
	if !quit.CloseAfterWrite || quit.Value.Str != "OK" {
		t.Fatalf("QUIT unexpected: %+v", quit)
	}
}

func TestCommandValidationAndErrors(t *testing.T) {
	reg, _ := newTestRegistry()

	cases := [][]string{
		{"UNKNOWN"},
		{"SET", "k"},
		{"SET", "k", "v", "EX", "0"},
		{"SET", "k", "v", "EX", "-5"},
		{"SET", "k", "v", "PX", "abc"},
		{"SET", "k", "v", "EX", "10", "PX", "100"},
		{"SET", "k", "v", "NX"},
		{"SET", strings.Repeat("k", 17), "v"},
		{"SET", "k", strings.Repeat("v", 33)},
		{"GET"},
		{"MSET", "a", "1", "b"},
		{"EXPIRE", "k", "notint"},
		{"KEYS", "[unclosed"},
	}

	for _, args := range cases {
		res := exec(reg, args...)
		if res.Value.Type != protocol.TypeError {
			t.Fatalf("expected error for %v, got %+v", args, res)
		}
	}

	_ = exec(reg, "SET", "big", strconv.FormatInt(math.MaxInt64, 10))
	if res := exec(reg, "INCR", "big"); res.Value.Type != protocol.TypeError {
		t.Fatalf("expected overflow error, got %+v", res)
	}
}
