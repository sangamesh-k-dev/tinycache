package commands

import (
	"math"
	"strconv"
	"time"

	"tinycache/internal/protocol"
)

func (r *Registry) handleExpire(args [][]byte) Result {
	if len(args) != 3 {
		return wrongArity("expire")
	}
	secs, err := strconv.ParseInt(string(args[2]), 10, 64)
	if err != nil {
		return errResult("ERR value is not an integer or out of range")
	}
	if secs > math.MaxInt64/int64(time.Second) {
		return errResult("ERR invalid expire time in 'expire' command")
	}

	var ttl time.Duration
	if secs > 0 {
		ttl = time.Duration(secs) * time.Second
	}
	if r.store.Expire(string(args[1]), ttl) {
		return okResult(protocol.Integer(1))
	}
	return okResult(protocol.Integer(0))
}

func (r *Registry) handleTTL(args [][]byte) Result {
	if len(args) != 2 {
		return wrongArity("ttl")
	}
	return okResult(protocol.Integer(r.store.TTL(string(args[1]))))
}

func (r *Registry) handlePTTL(args [][]byte) Result {
	if len(args) != 2 {
		return wrongArity("pttl")
	}
	return okResult(protocol.Integer(r.store.PTTL(string(args[1]))))
}

func (r *Registry) handlePersist(args [][]byte) Result {
	if len(args) != 2 {
		return wrongArity("persist")
	}
	if r.store.Persist(string(args[1])) {
		return okResult(protocol.Integer(1))
	}
	return okResult(protocol.Integer(0))
}
