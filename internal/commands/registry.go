package commands

import (
	"fmt"
	"strings"

	"tinycache/internal/config"
	"tinycache/internal/metrics"
	"tinycache/internal/protocol"
	"tinycache/internal/store"
)

// Result holds the RESP2 reply and optional connection lifecycle flags.
type Result struct {
	Value           protocol.Value
	CloseAfterWrite bool
}

// HandlerFunc executes a parsed command with raw byte arguments (including command name at index 0).
type HandlerFunc func(args [][]byte) Result

// Registry dispatches supported commands against a Store, Config, and Metrics instance.
type Registry struct {
	store    *store.Store
	cfg      config.Config
	metrics  *metrics.Metrics
	handlers map[string]HandlerFunc
}

// NewRegistry creates a Registry preloaded with all supported TinyCache commands.
func NewRegistry(s *store.Store, cfg config.Config, m *metrics.Metrics) *Registry {
	r := &Registry{
		store:    s,
		cfg:      cfg,
		metrics:  m,
		handlers: make(map[string]HandlerFunc, 18),
	}

	r.register("PING", r.handlePing)
	r.register("ECHO", r.handleEcho)
	r.register("SET", r.handleSet)
	r.register("GET", r.handleGet)
	r.register("DEL", r.handleDel)
	r.register("EXISTS", r.handleExists)
	r.register("EXPIRE", r.handleExpire)
	r.register("TTL", r.handleTTL)
	r.register("PTTL", r.handlePTTL)
	r.register("PERSIST", r.handlePersist)
	r.register("INCR", r.handleIncr)
	r.register("DECR", r.handleDecr)
	r.register("MGET", r.handleMGet)
	r.register("MSET", r.handleMSet)
	r.register("KEYS", r.handleKeys)
	r.register("DBSIZE", r.handleDBSize)
	r.register("INFO", r.handleInfo)
	r.register("QUIT", r.handleQuit)

	return r
}

func (r *Registry) register(name string, fn HandlerFunc) {
	r.handlers[strings.ToUpper(name)] = fn
}

// Execute runs the command represented by args and returns a RESP2 Result.
func (r *Registry) Execute(args [][]byte) Result {
	if len(args) == 0 {
		return errResult("ERR empty command")
	}

	cmdName := strings.ToUpper(string(args[0]))
	if r.metrics != nil {
		r.metrics.IncTotalCommands()
	}

	handler, ok := r.handlers[cmdName]
	if !ok {
		return errResult(fmt.Sprintf("ERR unknown command '%s'", cmdName))
	}
	return handler(args)
}

func (r *Registry) validateKeySize(key []byte) error {
	if len(key) > r.cfg.MaxKeySize {
		return fmt.Errorf("ERR key exceeds max size of %d bytes", r.cfg.MaxKeySize)
	}
	return nil
}

func (r *Registry) validateValueSize(val []byte) error {
	if len(val) > r.cfg.MaxValueSize {
		return fmt.Errorf("ERR value exceeds max size of %d bytes", r.cfg.MaxValueSize)
	}
	return nil
}

func okResult(v protocol.Value) Result {
	return Result{Value: v}
}

func errResult(msg string) Result {
	return Result{Value: protocol.ErrorValue(msg)}
}

func wrongArity(cmd string) Result {
	return errResult(fmt.Sprintf("ERR wrong number of arguments for '%s' command", strings.ToLower(cmd)))
}
