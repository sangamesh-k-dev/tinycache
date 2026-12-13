# Day 01/100 — TinyCache Implementation Plan (`IMPLEMENTATION.md`)

> **Workspace Convention:** Every project in this repository lives under its own day-prefixed directory (`day-01-tinycache/`, `day-02-<name>/`, etc.) containing the full standalone codebase, tests, benchmarks, and documentation.

---

## 1. Project Overview & Goals

**TinyCache** (`v0.1.0`) is an educational, Redis-inspired, in-memory key-value database and caching server built from scratch in Go using only the Go standard library.

- **Architecture:** Client-server over TCP (`127.0.0.1:6380` by default)
- **Wire Protocol:** Supported subset of Redis RESP2 (binary-safe, buffered, pipelining-capable)
- **Storage Engine:** Mutex-protected hash map + doubly linked list for $O(1)$ LRU eviction + lazy & active TTL expiration
- **Executables:**
  - `cmd/tinycache` — TCP server daemon
  - `cmd/tinycache-cli` — Interactive terminal client
- **Non-Goals (Out of Scope for v0.1.0):** Clustering, replication, pub/sub, Lua scripting, TLS/auth/ACLs, full Redis compatibility, and persistence/dashboard (optional P2 only after all P0/P1 tests pass).

---

## 2. Directory Structure

```text
100 day of open source/
└── day-01-tinycache/
    ├── IMPLEMENTATION.md          # This implementation blueprint
    ├── go.mod                     # Module: tinycache
    ├── LICENSE                    # MIT License
    ├── .gitignore                 # Go binaries, coverage files, OS/IDE files
    ├── README.md                  # User guide, architecture, actual benchmarks
    ├── .github/
    │   └── workflows/
    │       └── ci.yml             # gofmt, go vet, go test, race check (Linux)
    ├── cmd/
    │   ├── tinycache/
    │   │   └── main.go            # Server entrypoint, flags, signal handling
    │   └── tinycache-cli/
    │       └── main.go            # Interactive CLI client + one-shot mode
    ├── internal/
    │   ├── config/
    │   │   ├── config.go          # CLI flags, defaults, validation
    │   │   └── config_test.go
    │   ├── metrics/
    │   │   ├── metrics.go         # Atomic server counters & INFO formatter
    │   │   └── metrics_test.go
    │   ├── store/
    │   │   ├── entry.go           # Entry struct & logical byte size helpers
    │   │   ├── expiration.go      # Clock interface, lazy & active TTL sweep
    │   │   ├── lru.go             # Doubly linked list recency & LRU eviction
    │   │   ├── store.go           # Thread-safe Store API
    │   │   └── store_test.go      # Unit tests + deterministic MockClock tests
    │   ├── protocol/
    │   │   ├── resp.go            # RESP2 value types & error definitions
    │   │   ├── parser.go          # Buffered binary-safe RESP2 reader/parser
    │   │   ├── encoder.go         # Allocation-conscious RESP2 writer
    │   │   └── protocol_test.go   # Unit tests + FuzzParse fuzz target
    │   ├── commands/
    │   │   ├── registry.go        # Command router, arity & size validation
    │   │   ├── strings.go         # SET, GET, INCR, DECR, MGET, MSET
    │   │   ├── expiration.go      # EXPIRE, TTL, PTTL, PERSIST
    │   │   ├── generic.go         # PING, ECHO, DEL, EXISTS, KEYS, DBSIZE, INFO, QUIT
    │   │   └── commands_test.go
    │   └── server/
    │       ├── server.go          # TCP listener, client cap, graceful shutdown
    │       ├── connection.go      # Per-client loop, deadlines, panic guard
    │       ├── handler.go         # Bridges parsed RESP2 frames -> Command Registry
    │       └── server_test.go     # TCP integration, pipelining, fragmentation tests
    ├── benchmarks/
    │   └── benchmark_test.go      # Direct store benchmarks & TCP loopback benchmarks
    ├── examples/
    │   └── basic-client/
    │       └── main.go            # Minimal Go TCP/RESP2 usage example
    ├── docs/
    │   ├── architecture.md        # Concurrency, locking, memory, TTL/LRU internals
    │   ├── protocol.md            # Supported RESP2 subset & command semantics
    │   └── benchmarks.md          # Methodology, hardware specs, reproducible results
    └── screenshots/               # Terminal captures (added after real test runs)
```

---

## 3. Package & Module Design

### 3.1 Configuration (`internal/config`)

Parsed via Go's `flag` package and validated before starting the listener or allocating the store.

| Flag | Default | Description | Validation |
| :--- | :--- | :--- | :--- |
| `--host` | `127.0.0.1` | Bind address | Non-empty |
| `--port` | `6380` | TCP port | `1 <= port <= 65535` |
| `--max-memory` | `67108864` (64 MiB) | Logical cache byte budget | `> 0` |
| `--max-clients` | `128` | Max concurrent TCP connections | `> 0` |
| `--max-key-size` | `1024` (1 KiB) | Max key length in bytes | `> 0` |
| `--max-value-size` | `1048576` (1 MiB) | Max value length in bytes | `> 0` |
| `--max-request-size` | `4194304` (4 MiB) | Max RESP2 frame payload bytes | `>= maxKeySize + maxValueSize` |
| `--max-args` | `1024` | Max arguments per RESP2 array | `> 0` |
| `--idle-timeout` | `60s` | Per-connection read/write deadline | `> 0` |
| `--expire-interval` | `1s` | Active expiration sweep interval | `> 0` |
| `--eviction-policy` | `lru` | Eviction strategy | Must be `lru` |

---

### 3.2 Metrics (`internal/metrics`)

All counters use `sync/atomic` (`atomic.Int64`) for lock-free updates across goroutines.

**Tracked Counters:**
- `StartTime time.Time` (used to compute `uptime_seconds`)
- `ConnectedClients atomic.Int64`
- `TotalCommands atomic.Int64`
- `CacheHits atomic.Int64`
- `CacheMisses atomic.Int64`
- `ExpiredKeys atomic.Int64`
- `EvictedKeys atomic.Int64`

**`INFO` Output Format:**
```text
# Server
tinycache_version:0.1.0
uptime_seconds:<int64>
tcp_port:<int>

# Clients
connected_clients:<int64>

# Memory
logical_used_bytes:<int64>
logical_max_bytes:<int64>

# Stats
total_commands_processed:<int64>
cache_hits:<int64>
cache_misses:<int64>
expired_keys:<int64>
evicted_keys:<int64>

# Keyspace
keys:<int>
```

---

### 3.3 Storage Engine, TTL & LRU (`internal/store`)

#### Data Structures

```go
type Clock interface {
    Now() time.Time
}

type Entry struct {
    Key       string
    Value     []byte
    ExpiresAt time.Time // zero value = persistent (no expiration)
    Size      int64     // int64(len(Key)) + int64(len(Value))
}

type Store struct {
    mu        sync.Mutex
    items     map[string]*Entry
    lru       *list.List               // front = most recently used, back = least recently used
    lruIndex  map[string]*list.Element
    usedBytes int64
    maxBytes  int64
    clock     Clock
    metrics   *metrics.Metrics
}
```

#### Core Engineering Invariants

1. **Defensive Copying:**
   - On `Set` / `MSet`, copy caller's `[]byte` before storing.
   - On `Get` / `MGet`, return a freshly allocated copy of `entry.Value` so caller mutations never corrupt cache memory.
2. **Logical Memory Accounting:**
   - `Entry.Size = int64(len(key)) + int64(len(value))`.
   - Every insert, update, delete, lazy expiration, active expiration, and LRU eviction updates `usedBytes` atomically under `s.mu` so `usedBytes` always equals the sum of `Entry.Size` for all stored entries.
   - Document clearly in `README.md` and `docs/architecture.md` that logical bytes do **not** include Go map buckets, `list.Element` pointers, or Go runtime heap overhead (process RSS will be higher).
3. **Capacity Guard Before Eviction:**
   - If `newEntrySize > s.maxBytes`, return `ErrValueTooLarge` immediately **before** modifying or evicting any existing keys.
   - For `MSet`, validate that every individual entry fits `maxBytes` (and handle duplicate keys in the same `MSet` atomically under one `mu.Lock()`).
4. **LRU Semantics (`lru.go`):**
   - `Get` hit -> `s.lru.MoveToFront(elem)`.
   - `Set` new key -> `s.lru.PushFront(key)` and store element in `s.lruIndex[key]`.
   - `Set` existing key -> update value/size, `s.lru.MoveToFront(elem)`, adjust `usedBytes`.
   - Eviction loop: while `s.usedBytes > s.maxBytes` and `s.lru.Len() > 0`, pop `s.lru.Back()` (excluding a key just written if somehow needed, though `entrySize <= maxBytes` guarantees room), delete from `items` and `lruIndex`, subtract `entry.Size` from `usedBytes`, increment `metrics.EvictedKeys`.
5. **TTL Semantics (`expiration.go`):**
   - **Lazy expiration:** Every key access (`Get`, `Exists`, `TTL`, `PTTL`, `Expire`, `Persist`, `Increment`, `Keys`, `Size`) checks `!entry.ExpiresAt.IsZero() && !now.Before(entry.ExpiresAt)`. If expired, remove from `items`, `lru`, `lruIndex`, adjust `usedBytes`, increment `metrics.ExpiredKeys`, and treat as nonexistent.
   - **Active expiration:** Background goroutine driven by `time.Ticker(expireInterval)` calls `PurgeExpired()`. Stops cleanly when `context.Context` is cancelled during server shutdown.
   - **`SET` overwrite rule:** `SET` clears any prior `ExpiresAt` unless `EX` or `PX` is provided.
   - **`INCR` / `DECR` preservation rule:** Updating an existing integer key preserves its existing `ExpiresAt` timestamp.
   - **Overflow check:** `INCR` / `DECR` checks `math.MaxInt64` and `math.MinInt64` boundaries before arithmetic and rejects non-integer values.
   - **Return values for `TTL` / `PTTL`:**
     - `-2` if key does not exist or is expired.
     - `-1` if key exists without expiration.
     - Remaining time in seconds (`TTL`) or milliseconds (`PTTL`) if expiration is set.

#### Public Store Methods

- `New(maxBytes int64, clock Clock, m *metrics.Metrics) *Store`
- `Set(key string, value []byte, ttl time.Duration) error` (`ttl == 0` = no expiration; `ttl < 0` rejected)
- `Get(key string) ([]byte, bool)`
- `Delete(key string) bool`
- `Exists(key string) bool`
- `Expire(key string, ttl time.Duration) bool` (if `ttl <= 0` on a live key, deletes it and returns `true` per Redis semantics)
- `TTL(key string) int64`
- `PTTL(key string) int64`
- `Persist(key string) bool`
- `Increment(key string, delta int64) (int64, error)`
- `MGet(keys []string) ([][]byte, []bool)`
- `MSet(items []KeyValue) error`
- `Keys(pattern string) []string`
- `Size() int`
- `UsedBytes() int64`
- `MaxBytes() int64`
- `PurgeExpired() int`
- `StartExpirationWorker(ctx context.Context, interval time.Duration)`

---

### 3.4 RESP2 Protocol Engine (`internal/protocol`)

Implements a strict, binary-safe subset of RESP2 over `*bufio.Reader` / `*bufio.Writer` (or `io.Writer`).

#### Supported Types

| Prefix | Type | Wire Example |
| :--- | :--- | :--- |
| `+` | Simple String | `+OK\r\n` |
| `-` | Error | `-ERR unknown command 'FOO'\r\n` |
| `:` | Integer | `:42\r\n` |
| `$` | Bulk String | `$5\r\nhello\r\n` |
| `$-1` | Null Bulk String | `$-1\r\n` |
| `*` | Array | `*2\r\n$3\r\nGET\r\n$3\r\nkey\r\n` |
| `*-1` | Null Array | `*-1\r\n` |

#### Parser Safety & Framing Rules

1. **Fragmentation & Pipelining:** `Parser` holds a single persistent `*bufio.Reader` per connection. Partial TCP reads naturally block in `bufio.Reader` until `\r\n` or `io.ReadFull` completes (bounded by connection read deadline). Leftover bytes from pipelined commands stay in the `bufio.Reader` buffer for the next iteration.
2. **Limits Enforced During Parsing:**
   - Line length bounded (`maxRequestSize`) so malicious clients sending gigabytes without `\n` cannot OOM the server.
   - Array element count validated (`0 <= n <= maxArgs`).
   - Bulk string length validated (`0 <= n <= maxRequestSize`, or `-1` for null bulk string).
   - Total cumulative frame bytes bounded by `maxRequestSize`.
   - Strict `\r\n` terminator verification after every bulk string payload.
3. **Command Request Decoding:**
   - Expects RESP2 Array of Bulk Strings (`*N\r\n$...\r\n`), rejecting non-array frames, empty arrays, or null bulk elements inside command arrays with clean `-ERR ...` responses.
   - Optional inline command support (e.g., `PING\r\n` without `*`) can be cleanly supported for raw `nc`/`telnet` usability while keeping RESP2 arrays as the primary path.
4. **Fuzzing:**
   - `FuzzParse(f *testing.F)` in `internal/protocol/protocol_test.go` verifies that arbitrary malformed bytes never panic or leak allocations out of bounds.

---

### 3.5 Command Registry (`internal/commands`)

Routes commands case-insensitively (`strings.ToUpper(args[0])`), increments `metrics.TotalCommands`, validates key/value size limits (`maxKeySize`, `maxValueSize`), and returns typed RESP2 values.

| # | Command | Syntax | Behavior & Edge Cases |
| :--- | :--- | :--- | :--- |
| 1 | `PING` | `PING [message]` | Returns `+PONG` (0 args) or bulk string `message` (1 arg) |
| 2 | `ECHO` | `ECHO message` | Returns bulk string `message` |
| 3 | `SET` | `SET key value [EX sec \| PX ms]` | Validates key/value sizes; rejects `<= 0` TTL, duplicate/conflicting TTL flags, or unknown options |
| 4 | `GET` | `GET key` | Returns bulk string or `$-1` |
| 5 | `DEL` | `DEL key [key ...]` | Deletes 1+ keys, returns count `:N` |
| 6 | `EXISTS` | `EXISTS key [key ...]` | Counts existing live keys (counting duplicates per Redis semantics) |
| 7 | `EXPIRE` | `EXPIRE key seconds` | Sets TTL in seconds; `:1` if set, `:0` if missing |
| 8 | `TTL` | `TTL key` | Returns seconds, `-1` (no TTL), or `-2` (missing/expired) |
| 9 | `PTTL` | `PTTL key` | Returns milliseconds, `-1`, or `-2` |
| 10 | `PERSIST` | `PERSIST key` | Removes TTL; `:1` if removed, `:0` if missing or persistent |
| 11 | `INCR` | `INCR key` | Atomic `+1` preserving TTL; initializes missing key to `1` |
| 12 | `DECR` | `DECR key` | Atomic `-1` preserving TTL; initializes missing key to `-1` |
| 13 | `MGET` | `MGET key [key ...]` | Atomic snapshot array of bulk strings / `$-1` |
| 14 | `MSET` | `MSET key value [key value ...]` | Atomic multi-key insert/overwrite; rejects odd argument counts |
| 15 | `KEYS` | `KEYS pattern` | Glob pattern match (`*`, `?`, `[...]`) over live keys |
| 16 | `DBSIZE` | `DBSIZE` | Returns live key count `:N` |
| 17 | `INFO` | `INFO` | Returns formatted multi-section server statistics bulk string |
| 18 | `QUIT` | `QUIT` | Returns `+OK` and signals connection close |

---

### 3.6 TCP Server (`internal/server`)

- **Listener:** `net.Listen("tcp", fmt.Sprintf("%s:%d", cfg.Host, cfg.Port))`.
- **Client Cap:** Semaphore channel (`make(chan struct{}, cfg.MaxClients)`) or atomic check before spawning goroutine. When full, respond `-ERR max number of clients reached\r\n` and close immediately so goroutines remain bounded.
- **Connection Loop (`connection.go`):**
  - Increment `metrics.ConnectedClients` on accept, decrement via `defer`.
  - Set `conn.SetReadDeadline(time.Now().Add(cfg.IdleTimeout))` before reading each command, and write deadline before flushing response.
  - Recover panics inside connection goroutine so one malformed edge case cannot bring down the server.
  - Flush buffered writer after processing available commands (supporting pipelined batches efficiently).
- **Graceful Shutdown (`server.go`):**
  - `Shutdown(ctx context.Context) error`: closes `net.Listener`, cancels server context (stopping expiration worker), closes active connections to unblock reads, and waits on `sync.WaitGroup` until workers exit or `ctx` expires.

---

### 3.7 Interactive CLI (`cmd/tinycache-cli`)

- Flags: `--host` (default `127.0.0.1`), `--port` (default `6380`).
- Connects via `net.DialTimeout("tcp", addr, 5*time.Second)`.
- Prints banner:
  ```text
  TinyCache CLI v0.1.0
  Connected to 127.0.0.1:6380
  ```
- **Quote-aware tokenizer:** Supports `"quoted strings"`, `'single quotes'`, and `\"` escapes (e.g., `SET greeting "hello world"`).
- **Readable Response Formatting:**
  - `+OK` -> `OK`
  - `-ERR ...` -> `(error) ERR ...`
  - `:42` -> `(integer) 42`
  - `$5\r\nhello\r\n` -> `"hello"`
  - `$-1` -> `(nil)`
  - `*N` -> `1) ...`, `2) ...` (or `(empty array)`)
- Handles `QUIT` / `exit` / `EOF` (`Ctrl+D` / `Ctrl+Z`) cleanly and exits with `Disconnected.`.

---

## 4. Testing, Fuzzing & Benchmarking Plan

### Automated Tests
1. **`internal/store/store_test.go`:**
   - CRUD correctness, defensive slice copying, overwrite clearing TTL.
   - `MockClock` deterministic expiration (`TTL`, `PTTL`, lazy expiry on `Get`/`Exists`/`Keys`, `INCR` preserving TTL, active worker cleanup).
   - LRU order updates on `Get` and `Set`, eviction of least-recently-used keys, oversized value rejection without evicting existing keys, `usedBytes` accounting invariant.
   - Concurrent stress test (`100` goroutines running `INCR`, `SET`, `GET`, `DEL` simultaneously) verifying zero lost increments and zero races.
2. **`internal/protocol/protocol_test.go`:**
   - Round-trip encoding/decoding for all 7 RESP2 representations.
   - Binary values (`\x00`, `\r\n` inside bulk strings).
   - Fragmented 1-byte-at-a-time reader (`iotest.OneByteReader`) and pipelined multi-command buffers.
   - Rejection of negative/oversized bulk lengths, missing `\r\n`, oversized arrays, unsupported prefixes.
   - `FuzzParse(f *testing.F)` fuzz test.
3. **`internal/commands/commands_test.go`:**
   - All 18 commands, `SET EX/PX`, arity errors, integer overflow (`math.MaxInt64`), negative TTLs, `MGET`/`MSET` atomicity, `INFO` formatting.
4. **`internal/server/server_test.go`:**
   - End-to-end TCP tests on ephemeral port (`127.0.0.1:0`), concurrent clients, pipelined requests, fragmented TCP writes, client limit enforcement, idle timeout, `QUIT`, and graceful shutdown.

### Benchmarks (`benchmarks/benchmark_test.go`)
- **Direct Store:** `BenchmarkStoreSet`, `BenchmarkStoreGet`, `BenchmarkStoreMixed80Read20Write`, `BenchmarkStoreEviction`, `BenchmarkStoreParallel`.
- **TCP Server:** `BenchmarkTCPSet`, `BenchmarkTCPGet`, `BenchmarkTCPPipelined`, `BenchmarkTCPConcurrentClients`.
- Report actual `ns/op`, ops/sec, `B/op`, `allocs/op`, plus CPU/OS/Go version in `docs/benchmarks.md` and `README.md`.

### Verification Commands

```powershell
go fmt ./...
go vet ./...
go test ./...
go test -cover ./...
go test -race ./...
go test -bench=. -benchmem ./benchmarks/...
```

> **Environment Note (observed on this machine):** `go` is not currently installed on `PATH` (nor in `C:\Program Files\Go\bin` or `C:\Go\bin`). Install Go (`>= 1.22` recommended) before running the build, tests, and benchmarks. On Windows, `go test -race` additionally requires `CGO_ENABLED=1` with a working C toolchain (such as MSYS2/MinGW-w64 `gcc`); CI (`.github/workflows/ci.yml`) will also run `go test -race` on `ubuntu-latest`.

---

## 5. Step-by-Step Execution Order

1. **Initialize Module & Repo Files:** Create `day-01-tinycache/go.mod`, `.gitignore`, `LICENSE` (MIT).
2. **Config & Metrics:** Implement `internal/config` and `internal/metrics` with tests.
3. **Storage Engine, TTL & LRU:** Implement `internal/store` (`entry.go`, `expiration.go`, `lru.go`, `store.go`) + `store_test.go`.
4. **RESP2 Protocol:** Implement `internal/protocol` (`resp.go`, `parser.go`, `encoder.go`) + `protocol_test.go` + `FuzzParse`.
5. **Command Engine:** Implement `internal/commands` (`registry.go`, `strings.go`, `expiration.go`, `generic.go`) + `commands_test.go`.
6. **TCP Server:** Implement `internal/server` (`server.go`, `connection.go`, `handler.go`) + `server_test.go`.
7. **Binaries & Example:** Implement `cmd/tinycache/main.go`, `cmd/tinycache-cli/main.go`, and `examples/basic-client/main.go`.
8. **Verification & Benchmarks:** Run `go fmt`, `go vet`, `go test`, `-race` (where supported), `-cover`, and `go test -bench`. Fix any issues found.
9. **Documentation & CI:** Write `docs/architecture.md`, `docs/protocol.md`, `docs/benchmarks.md`, `README.md` (with actual measured outputs), and `.github/workflows/ci.yml`.
