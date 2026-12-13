# TinyCache — Day 01/100

A lightweight, Redis-inspired, in-memory key-value database and caching server built from scratch in Go (`v0.1.0`) using only the Go standard library.

## 1. Project Overview

TinyCache implements a concurrent TCP server speaking a supported subset of the Redis **RESP2** protocol on port `6380`, backed by a thread-safe hash map, lazy and active **TTL expiration**, **LRU eviction** under a configurable logical byte budget, live server metrics (`INFO`), and an interactive terminal client (`tinycache-cli`).

## 2. Educational Objective

This is **Day 01/100** of the **100 Days of Open Source** engineering challenge. Its purpose is to explore how in-memory databases work internally:
- Buffered, binary-safe wire protocol framing (RESP2)
- Concurrent TCP servers, deadlines, client bounds, and graceful shutdown
- Mutex-protected storage, defensive byte copying, and atomic multi-step commands
- Lazy and periodic active key expiration with deterministic clock injection
- Constant-time $O(1)$ LRU eviction with logical memory accounting

## 3. Supported Features

- **Storage Engine (`internal/store`):** Binary-safe `[]byte` values, defensive copies, atomic `INCR`/`DECR`/`MGET`/`MSET`.
- **Expiration (`internal/store/expiration.go`):** `EX`/`PX` on `SET`, `EXPIRE`, `TTL`, `PTTL`, `PERSIST`, lazy checks + background sweep worker.
- **Eviction (`internal/store/lru.go`):** Hash map + `container/list` doubly linked list with logical byte capacity (`len(key) + len(value)`).
- **RESP2 Protocol (`internal/protocol`):** Simple strings (`+`), errors (`-`), integers (`:`), bulk strings (`$`), null bulk strings (`$-1`), arrays (`*`), fragmented reads, and pipelining.
- **TCP Server (`internal/server`):** Concurrent per-connection goroutines bounded by `--max-clients`, idle read/write deadlines, panic isolation, and graceful shutdown.
- **Interactive CLI (`cmd/tinycache-cli`):** Quote-aware prompt, readable output formatting, one-shot mode, and clean disconnect.
- **Metrics (`internal/metrics`):** Atomic uptime, connected clients, commands processed, cache hits/misses, expired keys, evicted keys, and logical memory gauges via `INFO`.

## 4. Architecture Diagram

```text
  tinycache-cli / redis-cli / Go App
                 │
                 │  TCP · 127.0.0.1:6380 · RESP2
                 ▼
  ┌─────────────────────────────────────────┐
  │            TinyCache Server             │
  │  Connection Manager (bounded goroutines)│
  │  RESP2 Parser & Encoder (bufio)         │
  │  Command Registry (18 commands)         │
  └────────────────────┬────────────────────┘
                       │ sync.Mutex
                       ▼
  ┌─────────────────────────────────────────┐
  │         Thread-Safe Store Engine        │
  │  map[string]*Entry + LRU list + Clock   │
  │  Active Expiration Worker + Metrics     │
  └─────────────────────────────────────────┘
```

See [docs/architecture.md](docs/architecture.md) and [docs/protocol.md](docs/protocol.md) for deeper internals.

## 5. Installation Instructions

Requires **Go 1.22+**:

```bash
git clone https://github.com/nexussoftwareproducts/tinycache.git
cd tinycache
go build ./cmd/tinycache
go build ./cmd/tinycache-cli
```

## 6. Usage Examples

Start the server:

```bash
go run ./cmd/tinycache --port 6380
```

Start the interactive CLI in another terminal:

```bash
go run ./cmd/tinycache-cli --port 6380
```

Example session:

```text
TinyCache CLI v0.1.0
Connected to 127.0.0.1:6380
tinycache> PING
PONG
tinycache> SET project "TinyCache" EX 60
OK
tinycache> GET project
"TinyCache"
tinycache> TTL project
(integer) 60
tinycache> INCR counter
(integer) 1
tinycache> DBSIZE
(integer) 2
tinycache> QUIT
Disconnected.
```

You can also connect using `redis-cli`:

```bash
redis-cli -p 6380 PING
redis-cli -p 6380 SET hello world
redis-cli -p 6380 GET hello
```

## 7. Supported Commands

| Command | Example | Description |
| :--- | :--- | :--- |
| `PING` | `PING` | Check connectivity (`PONG` or echo message) |
| `ECHO` | `ECHO hello` | Return supplied message |
| `SET` | `SET name Sangamesh [EX s \| PX ms]` | Store key/value with optional TTL |
| `GET` | `GET name` | Retrieve value |
| `DEL` | `DEL name` | Delete one or more keys |
| `EXISTS` | `EXISTS name` | Count existing live keys |
| `EXPIRE` | `EXPIRE name 60` | Set expiration in seconds |
| `TTL` | `TTL name` | Remaining lifetime in seconds (`-1`/`-2`) |
| `PTTL` | `PTTL name` | Remaining lifetime in milliseconds (`-1`/`-2`) |
| `PERSIST` | `PERSIST name` | Remove key expiration |
| `INCR` | `INCR counter` | Atomically increment integer (preserves TTL) |
| `DECR` | `DECR counter` | Atomically decrement integer (preserves TTL) |
| `MGET` | `MGET a b c` | Atomic multi-key get |
| `MSET` | `MSET a 1 b 2` | Atomic multi-key set |
| `KEYS` | `KEYS user/*` | List live keys matching glob pattern |
| `DBSIZE` | `DBSIZE` | Number of live keys |
| `INFO` | `INFO` | Server, client, memory, and cache stats |
| `QUIT` | `QUIT` | Close client connection |

## 8. Configuration

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--host` | `127.0.0.1` | Bind address (localhost only by default) |
| `--port` | `6380` | TCP port |
| `--max-memory` | `67108864` (64 MiB) | Logical byte budget (`len(key) + len(value)`) |
| `--max-clients` | `128` | Maximum concurrent TCP clients |
| `--max-key-size` | `1024` (1 KiB) | Maximum key size in bytes |
| `--max-value-size` | `1048576` (1 MiB) | Maximum value size in bytes |
| `--max-request-size` | `4194304` (4 MiB) | Maximum RESP2 frame size in bytes |
| `--max-args` | `1024` | Maximum arguments per command |
| `--idle-timeout` | `60s` | Client read/write idle deadline |
| `--expire-interval` | `1s` | Active expiration sweep interval |
| `--eviction-policy` | `lru` | Eviction policy (`lru`) |

## 9. Testing Instructions

```bash
go fmt ./...
go vet ./...
go test ./...
go test -cover ./...
go test -race ./...
go test -fuzz=FuzzParse -fuzztime=10s ./internal/protocol
```

> **Windows Note:** `go test -race` requires `CGO_ENABLED=1` with a C compiler (such as MinGW-w64 `gcc`) in `PATH`.

## 10. Benchmark Results

Measured locally on **Windows 11 (`windows/amd64`)**, **11th Gen Intel(R) Core(TM) i5-1135G7 @ 2.40GHz**, **Go 1.27.4** using:

```powershell
go test -v '-bench=.' -benchmem ./benchmarks
```

| Benchmark | Time / op | Extra | Memory / op | Allocs / op |
| :--- | ---: | :--- | ---: | ---: |
| `BenchmarkStoreSet-8` | 99.57 ns/op | — | 48 B/op | 1 allocs/op |
| `BenchmarkStoreGet-8` | 95.24 ns/op | — | 48 B/op | 1 allocs/op |
| `BenchmarkStoreMixed80Read20Write-8` | 101.6 ns/op | — | 48 B/op | 1 allocs/op |
| `BenchmarkStoreEviction-8` | 711.2 ns/op | — | 216 B/op | 6 allocs/op |
| `BenchmarkStoreTTLExpiration-8` | 519.1 ns/op | — | 174 B/op | 5 allocs/op |
| `BenchmarkStoreParallel-8` | 655.4 ns/op | — | 61 B/op | 2 allocs/op |
| `BenchmarkTCPSet-8` | 45,173 ns/op | — | 513 B/op | 15 allocs/op |
| `BenchmarkTCPGet-8` | 28,300 ns/op | — | 351 B/op | 13 allocs/op |
| `BenchmarkTCPConcurrentClients-8` | 12,603 ns/op | — | 328 B/op | 13 allocs/op |
| `BenchmarkTCPLatencyMedianP95-8` | 29,679 ns/op | `29.88 p50-us`, `45.37 p95-us` | 320 B/op | 13 allocs/op |

See [docs/benchmarks.md](docs/benchmarks.md) for benchmark definitions and methodology.

## 11. Known Limitations

- **No authentication, TLS, or ACLs:** Binds to `127.0.0.1` by default and must not be exposed directly to untrusted networks.
- **Logical memory accounting:** `--max-memory` tracks `len(key) + len(value)` only; Go map buckets, linked-list nodes, and runtime heap overhead add to actual OS RSS.
- **Single-mutex store:** Simple and race-free for educational clarity, though high-core-count workloads could contend on the global mutex compared to sharded maps.
- **In-memory only:** Data is lost on server restart (persistence snapshots are not part of `v0.1.0`).
- **Subset of RESP2 & commands:** Inline telnet commands, pub/sub, transactions (`MULTI`/`EXEC`), Lua, and clustering are intentionally excluded.

## 12. Future Improvements

- Sharded lock striping for higher multi-core write throughput
- Optional RDB/AOF-style snapshot persistence
- Sampled active expiration to keep large keyspace sweeps $O(1)$ per tick
- TLS & `AUTH` support

## 13. License

Released under the [MIT License](LICENSE).
