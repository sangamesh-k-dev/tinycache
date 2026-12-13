# TinyCache — Day 01/100

<div align="center">

**A fast, Redis-inspired in-memory key-value database built from scratch in Go (`v0.1.0`) — using only the Go standard library.**

[![Go](https://img.shields.io/badge/Go-1.22%2B_Stdlib-00ADD8?style=flat-square&logo=go&logoColor=white)](go.mod)
[![Release](https://img.shields.io/badge/Release-v0.1.0-0969da?style=flat-square)](https://github.com/sangamesh-k-dev/tinycache/releases/tag/v0.1.0)
[![License](https://img.shields.io/badge/License-MIT-2ea44f?style=flat-square)](LICENSE)
[![CI](https://github.com/sangamesh-k-dev/tinycache/actions/workflows/ci.yml/badge.svg)](https://github.com/sangamesh-k-dev/tinycache/actions)

</div>

---

> [!NOTE]
> **Local & Educational Scope:** TinyCache (`v0.1.0`) is built for **local development, testing, and learning database internals** — not for production use (no `AUTH`, TLS, disk persistence, or clustering). Because it speaks standard RESP2, you can test locally with TinyCache and switch your host/port to **Redis** or **Valkey** in production.

## Why TinyCache? (Real-Life Story)

Imagine a user logging into your app with a 5-minute OTP, a bot spamming your submit button, or 10,000 shoppers opening the same product page at the same time.

Without a cache, your app repeats heavy work on every single request and needs extra cleanup jobs for temporary data. **TinyCache** runs alongside your app in memory so temporary data expires on its own, counters never lose counts under heavy traffic, and memory stays bounded automatically.

<div align="center">
  <img src="screenshots/tinycache-realworld-overview.svg" alt="Where TinyCache Helps: Real-Life User Flows" width="100%" />
</div>

---

## Real-World Examples

### 1. Temporary OTPs & User Sessions (Auto-Expiring Keys)
Instead of storing short-lived 5-minute OTP codes or login sessions in your main database and running cron jobs to delete old rows, let TinyCache expire them automatically:

```text
tinycache> SET otp:user:42 "482910" EX 300
OK
tinycache> GET otp:user:42
"482910"
tinycache> TTL otp:user:42
(integer) 298
# After 300 seconds, TinyCache automatically removes it:
tinycache> GET otp:user:42
(nil)
```

### 2. Thread-Safe API Rate Limiting & Live Counters
When 100 requests hit your backend at the same millisecond, naive `read -> +1 -> write` logic loses updates. TinyCache executes `INCR` / `DECR` atomically under its mutex while **preserving the existing TTL**:

```text
tinycache> SET ratelimit:127.0.0.1 "0" EX 60
OK
tinycache> INCR ratelimit:127.0.0.1
(integer) 1
tinycache> INCR ratelimit:127.0.0.1
(integer) 2
tinycache> TTL ratelimit:127.0.0.1
(integer) 58
```

### 3. Bounded RAM Cache with Automatic LRU Eviction
Run TinyCache with a strict memory cap (for example, `1 MiB` for testing or `64 MiB` by default). Frequently read items stay hot in cache; when capacity fills up, the **Least Recently Used (LRU)** key is automatically evicted so memory never grows unbounded:

```bash
go run ./cmd/tinycache --max-memory 1048576
```

### 4. Batch Fetching Hot Dashboard Data (`MSET` / `MGET`)
Fetch multiple user profile fields or feature flags in one atomic round-trip:

```text
tinycache> MSET flag:dark_mode "on" flag:beta_ui "off"
OK
tinycache> MGET flag:dark_mode flag:beta_ui flag:missing
1) "on"
2) "off"
3) (nil)
```

---

## 30-Second Quick Start

Requires **Go 1.22+**:

```bash
git clone https://github.com/sangamesh-k-dev/tinycache.git
cd tinycache
```

**Terminal 1 — Start the server (and live browser visualizer):**
```bash
go run ./cmd/tinycache --port 6380
```
Then open **`http://127.0.0.1:8080`** in your browser to watch live keys, TTL countdown bars, LRU eviction order (`MRU -> LRU`), memory usage, and **1-click demos (including a 1,00,000 concurrent OTP stress test)** in real time! *(Pass `--http-port 0` to disable the web visualizer.)*

You can also run the 1-lakh concurrent OTP burst from a second terminal while watching the dashboard:
```bash
go run ./examples/otp-load --count 100000 --clients 50 --port 6380
```

**Terminal 2 — Connect with the interactive CLI (or `redis-cli`):**
```bash
go run ./cmd/tinycache-cli --port 6380
```

Or run one-shot commands / use standard `redis-cli`:
```bash
go run ./cmd/tinycache-cli --port 6380 PING
redis-cli -p 6380 SET hello world
redis-cli -p 6380 GET hello
```

> Also see [`examples/basic-client/main.go`](examples/basic-client/main.go) for connecting directly from a Go application.

---

## Architecture Overview

```text
  tinycache-cli / redis-cli / Go App
                 │
                 │  TCP · 127.0.0.1:6380 · RESP2
                 ▼
  ┌─────────────────────────────────────────┐
  │            TinyCache Server             │
  │  • Bounded goroutine pool (max-clients) │
  │  • Buffered binary-safe RESP2 parser    │
  │  • 18-command router & size validation  │
  └────────────────────┬────────────────────┘
                       │ sync.Mutex
                       ▼
  ┌─────────────────────────────────────────┐
  │         Thread-Safe Store Engine        │
  │  • Hash map + O(1) doubly-linked LRU    │
  │  • Defensive []byte copying             │
  │  • Lazy + periodic TTL sweep + metrics  │
  └─────────────────────────────────────────┘
```

Deep dives:
- [docs/architecture.md](docs/architecture.md) — Locking strategy, defensive copying, logical vs. RSS memory, LRU & TTL internals
- [docs/protocol.md](docs/protocol.md) — Supported RESP2 wire types, framing limits, and command semantics

---

## Supported Commands (18)

| Command | Example | What It Does |
| :--- | :--- | :--- |
| `PING` | `PING` | Health check (`PONG` or echo message) |
| `ECHO` | `ECHO hello` | Return supplied message |
| `SET` | `SET name Sangamesh [EX s \| PX ms]` | Store value with optional seconds (`EX`) or ms (`PX`) TTL |
| `GET` | `GET name` | Retrieve value (or `(nil)` if missing/expired) |
| `DEL` | `DEL name` | Delete one or more keys |
| `EXISTS` | `EXISTS name` | Count existing live keys |
| `EXPIRE` | `EXPIRE name 60` | Set expiration in seconds |
| `TTL` | `TTL name` | Remaining lifetime in seconds (`-1` persistent, `-2` missing) |
| `PTTL` | `PTTL name` | Remaining lifetime in milliseconds (`-1` / `-2`) |
| `PERSIST` | `PERSIST name` | Remove expiration from a key |
| `INCR` | `INCR counter` | Atomically increment integer (preserves TTL) |
| `DECR` | `DECR counter` | Atomically decrement integer (preserves TTL) |
| `MGET` | `MGET a b c` | Atomic multi-key read |
| `MSET` | `MSET a 1 b 2` | Atomic multi-key write |
| `KEYS` | `KEYS user/*` | List live keys matching glob pattern (`*`, `?`, `[...]`) |
| `DBSIZE` | `DBSIZE` | Count of live keys |
| `INFO` | `INFO` | Live server, client, memory, hit/miss, and eviction stats |
| `QUIT` | `QUIT` | Close client connection cleanly |

---

## Configuration Flags

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--host` | `127.0.0.1` | Bind address (localhost only by default) |
| `--port` | `6380` | TCP port |
| `--http-port` | `8080` | Live web visualizer port (`0` disables dashboard) |
| `--max-memory` | `67108864` (64 MiB) | Logical byte budget (`len(key) + len(value)`) |
| `--max-clients` | `128` | Maximum concurrent TCP clients |
| `--max-key-size` | `1024` (1 KiB) | Maximum key size in bytes |
| `--max-value-size` | `1048576` (1 MiB) | Maximum value size in bytes |
| `--max-request-size` | `4194304` (4 MiB) | Maximum RESP2 frame size in bytes |
| `--max-args` | `1024` | Maximum arguments per command |
| `--idle-timeout` | `60s` | Client read/write idle deadline |
| `--expire-interval` | `1s` | Active expiration sweep interval |
| `--eviction-policy` | `lru` | Eviction policy (`lru`) |

---

## Testing & Verification

```bash
go fmt ./...
go vet ./...
go test ./...
go test -cover ./...
go test -race ./...
go test -fuzz=FuzzParse -fuzztime=10s ./internal/protocol
```

> **Windows Note:** `go test -race` requires `CGO_ENABLED=1` with a C compiler (such as MinGW-w64 `gcc`) in `PATH`. CI runs `-race` automatically on `ubuntu-latest`.

---

## Benchmark Results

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

---

## Known Limitations & Future Improvements

**Current Scope (v0.1.0):**
- **Localhost only by default:** No authentication, TLS, or ACLs — do not expose directly to untrusted networks.
- **Logical memory accounting:** `--max-memory` tracks `len(key) + len(value)` only, excluding Go map/list/runtime heap overhead.
- **Single-mutex store & volatile memory:** Simple and race-free for learning; data is not persisted across restarts.
- **Supported RESP2 subset:** Pub/sub, `MULTI`/`EXEC`, Lua scripting, and clustering are excluded.

**Planned Improvements:**
- Sharded lock striping for higher multi-core write throughput
- Optional RDB/AOF-style snapshot persistence
- Sampled active expiration for $O(1)$ per-tick sweeps on huge keyspaces
- TLS & `AUTH` support

---

## License

Released under the [MIT License](LICENSE). Built as **Day 01/100** of **100 Days of Open Source** by **Sangamesh K**.
