package store

import (
	"errors"
	"time"
)

var (
	ErrValueTooLarge = errors.New("entry exceeds configured max memory")
	ErrInvalidTTL    = errors.New("ttl must not be negative")
	ErrNotInteger    = errors.New("value is not an integer or out of range")
	ErrIntOverflow   = errors.New("increment or decrement would overflow")
)

// Entry represents a stored key-value record and its metadata.
type Entry struct {
	Key       string
	Value     []byte
	ExpiresAt time.Time
	Size      int64
}

// KeyValue represents a single key-value pair for batch writes.
type KeyValue struct {
	Key   string
	Value []byte
}

// EntrySnapshot represents a read-only view of a live entry ordered in the LRU list.
type EntrySnapshot struct {
	Key        string `json:"key"`
	Value      string `json:"value"`
	ValueBytes int    `json:"value_bytes"`
	EntryBytes int64  `json:"entry_bytes"`
	TTLMillis  int64  `json:"ttl_ms"` // -1 means persistent
}

func computeEntrySize(key string, value []byte) int64 {
	return int64(len(key)) + int64(len(value))
}

func cloneBytes(src []byte) []byte {
	if src == nil {
		return nil
	}
	dst := make([]byte, len(src))
	copy(dst, src)
	return dst
}
