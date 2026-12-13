package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultHost           = "127.0.0.1"
	DefaultPort           = 6380
	DefaultHTTPPort       = 8080
	DefaultMaxMemory      = 64 * 1024 * 1024 // 64 MiB
	DefaultMaxClients     = 128
	DefaultMaxKeySize     = 1024            // 1 KiB
	DefaultMaxValueSize   = 1024 * 1024     // 1 MiB
	DefaultMaxRequestSize = 4 * 1024 * 1024 // 4 MiB
	DefaultMaxArgs        = 1024
	DefaultIdleTimeout    = 60 * time.Second
	DefaultExpireInterval = 1 * time.Second
	DefaultEvictionPolicy = "lru"
)

// Config holds validated runtime configuration for the TinyCache server.
type Config struct {
	Host           string
	Port           int
	HTTPPort       int
	MaxMemory      int64
	MaxClients     int
	MaxKeySize     int
	MaxValueSize   int
	MaxRequestSize int
	MaxArgs        int
	IdleTimeout    time.Duration
	ExpireInterval time.Duration
	EvictionPolicy string
}

// Default returns a Config populated with the documented experimental defaults.
func Default() Config {
	return Config{
		Host:           DefaultHost,
		Port:           DefaultPort,
		HTTPPort:       DefaultHTTPPort,
		MaxMemory:      DefaultMaxMemory,
		MaxClients:     DefaultMaxClients,
		MaxKeySize:     DefaultMaxKeySize,
		MaxValueSize:   DefaultMaxValueSize,
		MaxRequestSize: DefaultMaxRequestSize,
		MaxArgs:        DefaultMaxArgs,
		IdleTimeout:    DefaultIdleTimeout,
		ExpireInterval: DefaultExpireInterval,
		EvictionPolicy: DefaultEvictionPolicy,
	}
}

// ParseFlags parses command-line flags into a validated Config.
func ParseFlags(args []string, stderr io.Writer) (Config, error) {
	cfg := Default()
	fs := flag.NewFlagSet("tinycache", flag.ContinueOnError)
	if stderr != nil {
		fs.SetOutput(stderr)
	}

	fs.StringVar(&cfg.Host, "host", cfg.Host, "host address to bind")
	fs.IntVar(&cfg.Port, "port", cfg.Port, "TCP port to listen on")
	fs.IntVar(&cfg.HTTPPort, "http-port", cfg.HTTPPort, "HTTP visualizer port (0 disables dashboard)")
	fs.Int64Var(&cfg.MaxMemory, "max-memory", cfg.MaxMemory, "logical cache memory limit in bytes")
	fs.IntVar(&cfg.MaxClients, "max-clients", cfg.MaxClients, "maximum concurrent client connections")
	fs.IntVar(&cfg.MaxKeySize, "max-key-size", cfg.MaxKeySize, "maximum key size in bytes")
	fs.IntVar(&cfg.MaxValueSize, "max-value-size", cfg.MaxValueSize, "maximum value size in bytes")
	fs.IntVar(&cfg.MaxRequestSize, "max-request-size", cfg.MaxRequestSize, "maximum RESP2 request size in bytes")
	fs.IntVar(&cfg.MaxArgs, "max-args", cfg.MaxArgs, "maximum arguments per command")
	fs.DurationVar(&cfg.IdleTimeout, "idle-timeout", cfg.IdleTimeout, "client idle read/write timeout")
	fs.DurationVar(&cfg.ExpireInterval, "expire-interval", cfg.ExpireInterval, "active expiration sweep interval")
	fs.StringVar(&cfg.EvictionPolicy, "eviction-policy", cfg.EvictionPolicy, "cache eviction policy (lru)")

	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}

	cfg.EvictionPolicy = strings.ToLower(strings.TrimSpace(cfg.EvictionPolicy))
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate verifies all configuration bounds and invariants.
func (c Config) Validate() error {
	if strings.TrimSpace(c.Host) == "" {
		return errors.New("host must not be empty")
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535, got %d", c.Port)
	}
	if c.HTTPPort < 0 || c.HTTPPort > 65535 {
		return fmt.Errorf("http-port must be between 0 and 65535, got %d", c.HTTPPort)
	}
	if c.MaxMemory <= 0 {
		return fmt.Errorf("max-memory must be positive, got %d", c.MaxMemory)
	}
	if c.MaxClients <= 0 {
		return fmt.Errorf("max-clients must be positive, got %d", c.MaxClients)
	}
	if c.MaxKeySize <= 0 {
		return fmt.Errorf("max-key-size must be positive, got %d", c.MaxKeySize)
	}
	if c.MaxValueSize <= 0 {
		return fmt.Errorf("max-value-size must be positive, got %d", c.MaxValueSize)
	}
	if c.MaxRequestSize < c.MaxKeySize+c.MaxValueSize {
		return fmt.Errorf("max-request-size (%d) must be at least max-key-size + max-value-size (%d)", c.MaxRequestSize, c.MaxKeySize+c.MaxValueSize)
	}
	if c.MaxArgs <= 0 {
		return fmt.Errorf("max-args must be positive, got %d", c.MaxArgs)
	}
	if c.IdleTimeout <= 0 {
		return fmt.Errorf("idle-timeout must be positive, got %s", c.IdleTimeout)
	}
	if c.ExpireInterval <= 0 {
		return fmt.Errorf("expire-interval must be positive, got %s", c.ExpireInterval)
	}
	if c.EvictionPolicy != "lru" {
		return fmt.Errorf("unsupported eviction-policy %q: only \"lru\" is supported", c.EvictionPolicy)
	}
	return nil
}

// Address returns the host:port TCP listen address.
func (c Config) Address() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// HTTPAddress returns the host:http-port dashboard listen address.
func (c Config) HTTPAddress() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.HTTPPort))
}
