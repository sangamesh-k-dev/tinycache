# TinyCache RESP2 Protocol & Command Reference

TinyCache implements a **supported subset of Redis RESP2** over TCP. It does not claim full Redis protocol or command compatibility.

## 1. Wire Types Supported

| Prefix | Name | Example |
| :--- | :--- | :--- |
| `+` | Simple String | `+OK\r\n` |
| `-` | Error | `-ERR unknown command 'FOO'\r\n` |
| `:` | Integer | `:42\r\n` |
| `$` | Bulk String | `$9\r\nSangamesh\r\n` |
| `$-1` | Null Bulk String | `$-1\r\n` |
| `*` | Array | `*2\r\n$3\r\nGET\r\n$4\r\nname\r\n` |
| `*-1` | Null Array | `*-1\r\n` |

## 2. Framing & Safety Limits

- Requests must be sent as **RESP2 arrays of non-null bulk strings**.
- All frames must use strict `\r\n` line endings and exact bulk byte lengths (binary-safe for arbitrary bytes including `\x00`, `\r`, `\n`).
- Default limits enforced by the parser and command registry:
  - `max-request-size`: `4 MiB` (`4194304` bytes)
  - `max-args`: `1024` arguments per command
  - `max-key-size`: `1 KiB` (`1024` bytes)
  - `max-value-size`: `1 MiB` (`1048576` bytes)
- Oversized, truncated, or malformed frames return a `-ERR ...` response and close the malformed connection safely without affecting other clients.

## 3. Supported Commands (18)

| Command | Arguments | Reply Type | Semantics |
| :--- | :--- | :--- | :--- |
| `PING` | `[message]` | `+PONG` or Bulk String | Health check; echoes `message` if supplied |
| `ECHO` | `message` | Bulk String | Returns `message` verbatim |
| `SET` | `key value [EX sec \| PX ms]` | Simple String (`+OK`) | Stores value; clears prior TTL unless `EX`/`PX` given |
| `GET` | `key` | Bulk String or `$-1` | Returns stored value or null if missing/expired |
| `DEL` | `key [key ...]` | Integer | Deletes live keys and returns count removed |
| `EXISTS` | `key [key ...]` | Integer | Returns count of live keys (counting duplicate args) |
| `EXPIRE` | `key seconds` | Integer (`1` or `0`) | Sets TTL in seconds (`<=0` deletes live key immediately) |
| `TTL` | `key` | Integer | Remaining seconds, `-1` (no TTL), or `-2` (missing) |
| `PTTL` | `key` | Integer | Remaining ms, `-1` (no TTL), or `-2` (missing) |
| `PERSIST` | `key` | Integer (`1` or `0`) | Removes TTL from key |
| `INCR` | `key` | Integer | Atomically increments integer value by 1, preserving TTL |
| `DECR` | `key` | Integer | Atomically decrements integer value by 1, preserving TTL |
| `MGET` | `key [key ...]` | Array | Atomic multi-key read (`$-1` for missing entries) |
| `MSET` | `key value [key value ...]` | Simple String (`+OK`) | Atomic multi-key write (clears TTLs) |
| `KEYS` | `pattern` | Array | Lists live keys matching glob (`*`, `?`, `[...]`) |
| `DBSIZE` | *(none)* | Integer | Returns count of live keys |
| `INFO` | `[section]` | Bulk String | Returns Server, Clients, Memory, Stats, Keyspace metrics |
| `QUIT` | *(none)* | Simple String (`+OK`) | Sends `+OK` and closes the client connection |
