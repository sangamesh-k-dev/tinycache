package commands

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"tinycache/internal/protocol"
	"tinycache/internal/store"
)

func (r *Registry) handleSet(args [][]byte) Result {
	if len(args) < 3 {
		return wrongArity("set")
	}
	if err := r.validateKeySize(args[1]); err != nil {
		return errResult(err.Error())
	}
	if err := r.validateValueSize(args[2]); err != nil {
		return errResult(err.Error())
	}

	var ttl time.Duration
	hasTTL := false

	for i := 3; i < len(args); i++ {
		opt := strings.ToUpper(string(args[i]))
		switch opt {
		case "EX", "PX":
			if hasTTL || i+1 >= len(args) {
				return errResult("ERR syntax error")
			}
			n, err := strconv.ParseInt(string(args[i+1]), 10, 64)
			if err != nil {
				return errResult("ERR value is not an integer or out of range")
			}
			if n <= 0 {
				return errResult("ERR invalid expire time in 'set' command")
			}

			unit := time.Second
			if opt == "PX" {
				unit = time.Millisecond
			}
			if n > math.MaxInt64/int64(unit) {
				return errResult("ERR invalid expire time in 'set' command")
			}
			ttl = time.Duration(n) * unit
			hasTTL = true
			i++
		default:
			return errResult("ERR syntax error")
		}
	}

	if err := r.store.Set(string(args[1]), args[2], ttl); err != nil {
		return errResult("ERR " + err.Error())
	}
	return okResult(protocol.SimpleString("OK"))
}

func (r *Registry) handleGet(args [][]byte) Result {
	if len(args) != 2 {
		return wrongArity("get")
	}
	val, ok := r.store.Get(string(args[1]))
	if !ok {
		return okResult(protocol.NullBulkString())
	}
	return okResult(protocol.BulkString(val))
}

func (r *Registry) handleIncr(args [][]byte) Result {
	return r.handleDelta(args, 1, "incr")
}

func (r *Registry) handleDecr(args [][]byte) Result {
	return r.handleDelta(args, -1, "decr")
}

func (r *Registry) handleDelta(args [][]byte, delta int64, name string) Result {
	if len(args) != 2 {
		return wrongArity(name)
	}
	if err := r.validateKeySize(args[1]); err != nil {
		return errResult(err.Error())
	}

	next, err := r.store.Increment(string(args[1]), delta)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotInteger):
			return errResult("ERR value is not an integer or out of range")
		case errors.Is(err, store.ErrIntOverflow):
			return errResult("ERR increment or decrement would overflow")
		default:
			return errResult("ERR " + err.Error())
		}
	}
	return okResult(protocol.Integer(next))
}

func (r *Registry) handleMGet(args [][]byte) Result {
	if len(args) < 2 {
		return wrongArity("mget")
	}
	keys := make([]string, len(args)-1)
	for i := 1; i < len(args); i++ {
		keys[i-1] = string(args[i])
	}

	vals, found := r.store.MGet(keys)
	resp := make([]protocol.Value, len(keys))
	for i := range keys {
		if !found[i] {
			resp[i] = protocol.NullBulkString()
		} else {
			resp[i] = protocol.BulkString(vals[i])
		}
	}
	return okResult(protocol.Array(resp...))
}

func (r *Registry) handleMSet(args [][]byte) Result {
	if len(args) < 3 || (len(args)-1)%2 != 0 {
		return wrongArity("mset")
	}
	pairs := make([]store.KeyValue, 0, (len(args)-1)/2)
	for i := 1; i < len(args); i += 2 {
		if err := r.validateKeySize(args[i]); err != nil {
			return errResult(err.Error())
		}
		if err := r.validateValueSize(args[i+1]); err != nil {
			return errResult(err.Error())
		}
		pairs = append(pairs, store.KeyValue{
			Key:   string(args[i]),
			Value: args[i+1],
		})
	}

	if err := r.store.MSet(pairs); err != nil {
		return errResult("ERR " + err.Error())
	}
	return okResult(protocol.SimpleString("OK"))
}
