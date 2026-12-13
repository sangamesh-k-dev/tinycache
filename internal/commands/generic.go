package commands

import (
	"tinycache/internal/metrics"
	"tinycache/internal/protocol"
)

func (r *Registry) handlePing(args [][]byte) Result {
	switch len(args) {
	case 1:
		return okResult(protocol.SimpleString("PONG"))
	case 2:
		return okResult(protocol.BulkString(args[1]))
	default:
		return wrongArity("ping")
	}
}

func (r *Registry) handleEcho(args [][]byte) Result {
	if len(args) != 2 {
		return wrongArity("echo")
	}
	return okResult(protocol.BulkString(args[1]))
}

func (r *Registry) handleDel(args [][]byte) Result {
	if len(args) < 2 {
		return wrongArity("del")
	}
	keys := make([]string, len(args)-1)
	for i := 1; i < len(args); i++ {
		keys[i-1] = string(args[i])
	}
	return okResult(protocol.Integer(r.store.DeleteMany(keys)))
}

func (r *Registry) handleExists(args [][]byte) Result {
	if len(args) < 2 {
		return wrongArity("exists")
	}
	keys := make([]string, len(args)-1)
	for i := 1; i < len(args); i++ {
		keys[i-1] = string(args[i])
	}
	return okResult(protocol.Integer(r.store.ExistsMany(keys)))
}

func (r *Registry) handleKeys(args [][]byte) Result {
	if len(args) != 2 {
		return wrongArity("keys")
	}
	matches, err := r.store.Keys(string(args[1]))
	if err != nil {
		return errResult("ERR " + err.Error())
	}
	items := make([]protocol.Value, len(matches))
	for i, k := range matches {
		items[i] = protocol.BulkString([]byte(k))
	}
	return okResult(protocol.Array(items...))
}

func (r *Registry) handleDBSize(args [][]byte) Result {
	if len(args) != 1 {
		return wrongArity("dbsize")
	}
	return okResult(protocol.Integer(int64(r.store.Size())))
}

func (r *Registry) handleInfo(args [][]byte) Result {
	if len(args) > 2 {
		return wrongArity("info")
	}
	var snap metrics.Snapshot
	if r.metrics != nil {
		snap = r.metrics.Snapshot(r.cfg.Port, r.store.UsedBytes(), r.store.MaxBytes(), r.store.Size())
	} else {
		snap = metrics.Snapshot{
			Version:          metrics.Version,
			TCPPort:          r.cfg.Port,
			LogicalUsedBytes: r.store.UsedBytes(),
			LogicalMaxBytes:  r.store.MaxBytes(),
			Keys:             r.store.Size(),
		}
	}
	return okResult(protocol.BulkString([]byte(metrics.FormatInfo(snap))))
}

func (r *Registry) handleQuit(args [][]byte) Result {
	if len(args) != 1 {
		return wrongArity("quit")
	}
	return Result{
		Value:           protocol.SimpleString("OK"),
		CloseAfterWrite: true,
	}
}
