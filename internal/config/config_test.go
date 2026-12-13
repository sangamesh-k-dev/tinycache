package config

import (
	"bytes"
	"testing"
	"time"
)

func TestDefaultConfigIsValid(t *testing.T) {
	cfg := Default()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected default config to be valid, got: %v", err)
	}
	if cfg.Address() != "127.0.0.1:6380" {
		t.Fatalf("expected default address 127.0.0.1:6380, got %s", cfg.Address())
	}
}

func TestParseFlags(t *testing.T) {
	var stderr bytes.Buffer
	cfg, err := ParseFlags([]string{
		"--host", "0.0.0.0",
		"--port", "6390",
		"--max-memory", "1048576",
		"--max-clients", "32",
		"--idle-timeout", "15s",
		"--expire-interval", "500ms",
		"--eviction-policy", "LRU",
	}, &stderr)
	if err != nil {
		t.Fatalf("unexpected error parsing flags: %v", err)
	}

	if cfg.Host != "0.0.0.0" || cfg.Port != 6390 {
		t.Fatalf("unexpected address: %s", cfg.Address())
	}
	if cfg.MaxMemory != 1048576 || cfg.MaxClients != 32 {
		t.Fatalf("unexpected limits: %+v", cfg)
	}
	if cfg.IdleTimeout != 15*time.Second || cfg.ExpireInterval != 500*time.Millisecond {
		t.Fatalf("unexpected durations: %+v", cfg)
	}
	if cfg.EvictionPolicy != "lru" {
		t.Fatalf("expected normalized eviction policy lru, got %q", cfg.EvictionPolicy)
	}
}

func TestValidateRejectsInvalidConfig(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{"empty host", func(c *Config) { c.Host = "   " }},
		{"port zero", func(c *Config) { c.Port = 0 }},
		{"port too high", func(c *Config) { c.Port = 70000 }},
		{"negative http port", func(c *Config) { c.HTTPPort = -1 }},
		{"http port too high", func(c *Config) { c.HTTPPort = 70000 }},
		{"non-positive max memory", func(c *Config) { c.MaxMemory = 0 }},
		{"non-positive max clients", func(c *Config) { c.MaxClients = -1 }},
		{"non-positive max key size", func(c *Config) { c.MaxKeySize = 0 }},
		{"non-positive max value size", func(c *Config) { c.MaxValueSize = 0 }},
		{"request size smaller than key+value", func(c *Config) { c.MaxRequestSize = 512 }},
		{"non-positive max args", func(c *Config) { c.MaxArgs = 0 }},
		{"non-positive idle timeout", func(c *Config) { c.IdleTimeout = 0 }},
		{"non-positive expire interval", func(c *Config) { c.ExpireInterval = -time.Second }},
		{"unsupported eviction policy", func(c *Config) { c.EvictionPolicy = "lfu" }},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Default()
			tc.mutate(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatalf("expected validation error for %s, got nil", tc.name)
			}
		})
	}
}
