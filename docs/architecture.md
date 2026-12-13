# TinyCache Architecture

TinyCache is structured as a modular client-server engine where each subsystem has clear boundaries and can be tested independently.

## 1. High-Level Request Flow

```text
Client (tinycache-cli / redis-cli / Go TCP client)
  │
  ▼  TCP (127.0.0.1:6380, RESP2 frames)
internal/server (Listener + bounded worker semaphore)
  │  1 goroutine per accepted connection
  ▼
internal/protocol.Parser (buffered *bufio.Reader, frame & size limits)
  │  decoded [][]byte command arguments
  ▼
internal/commands.Registry (case-insensitive dispatch + validation)
  │
  ▼
internal/store.Store (sync.Mutex + map + list.List + Clock + metrics)
  │
  ▼
internal/protocol.WriteValue -> bufio.Writer -> TCP Socket
```

## 2. Storage Engine & Concurrency (`internal/store`)

- **Data Layout:** `Store` stores entries in `items map[string]*Entry`. Each `Entry` holds `Key`, `Value []byte`, `ExpiresAt time.Time`, and `Size int64`.
- **Mutual Exclusion:** All mutable storage state (`items`, `lru`, `lruIndex`, `usedBytes`) is guarded by a single `sync.Mutex`. This ensures multi-step commands such as `INCR`, `DECR`, `MGET`, `MSET`, and LRU updates execute atomically without lock-ordering deadlocks.
- **Defensive Copying:** Input byte slices are cloned on `Set`/`MSet`, and stored byte slices are cloned on `Get`/`MGet`. Callers cannot corrupt internal cache state by mutating slices afterward.

## 3. Logical Memory Accounting & LRU Eviction (`internal/store/lru.go`)

- **O(1) Recency Tracking:** `lru *container/list.List` maintains keys ordered from most-recently-used (`Front`) to least-recently-used (`Back`), paired with `lruIndex map[string]*list.Element` for constant-time `MoveToFront` and deletion.
- **Logical Byte Budget:** `Entry.Size` is `int64(len(key)) + int64(len(value))`. Before inserting or updating an entry, TinyCache verifies `newSize <= maxBytes` so an oversized entry is rejected immediately without evicting existing live keys.
- **Logical vs. Process Memory:** `logical_used_bytes` tracks only key and value payload bytes. It does **not** include Go `map` bucket overhead, `list.Element` pointers, `Entry` struct headers, or Go runtime heap fragmentation (RSS will be higher).

## 4. Expiration Engine (`internal/store/expiration.go`)

- **Injectable Clock:** `Clock` interface (`Now() time.Time`) enables deterministic time progression via `MockClock` in unit tests.
- **Lazy Expiration:** Every read/mutation lookup (`getLiveLocked`) checks `!entry.ExpiresAt.IsZero() && !now.Before(entry.ExpiresAt)` and removes expired entries immediately.
- **Active Expiration:** `StartExpirationWorker` runs a background goroutine on `time.Ticker(expireInterval)` calling `PurgeExpired()`, exiting cleanly when the server shuts down and cancels its context.
- **TTL Preservation Rules:**
  - `SET` overwrites a key and clears any prior TTL unless `EX` or `PX` is specified.
  - `INCR` and `DECR` preserve the existing key's `ExpiresAt` timestamp.

## 5. TCP Server & Resource Bounds (`internal/server`)

- **Bounded Concurrency:** A buffered semaphore channel of size `MaxClients` (default `128`) caps active client goroutines. Excess connections receive `-ERR max number of clients reached` and close immediately.
- **Idle Deadlines & Panic Isolation:** Connections refresh read/write deadlines (`IdleTimeout`, default `60s`) per request and recover any unexpected panics inside the per-connection goroutine.
- **Pipelining-Aware Flushing:** After executing a command, the connection handler flushes its `bufio.Writer` only when `parser.Buffered() == 0` (or on `QUIT`), allowing pipelined batches to coalesce into fewer syscalls.
- **Graceful Shutdown:** `Server.Shutdown` closes the listener, cancels the expiration worker context, closes active sockets to unblock reads, and waits for all goroutines to terminate.

## 6. Local Visual Inspector (`internal/dashboard`)

- **Zero-Dependency Web UI:** Embedded HTML/CSS/JS via `//go:embed static/index.html`, served on `--http-port` (default `127.0.0.1:8080`, disable with `--http-port 0`).
- **Live Inspection:** `GET /api/state` calls `Store.Inspect()` to stream current entries in exact `MRU -> LRU` order along with remaining TTLs and atomic metrics.
- **Unified Execution:** `POST /api/command` routes interactive browser commands through the same `commands.Registry` used by TCP clients.
