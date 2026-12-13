# TinyCache Benchmarks

TinyCache separates **direct in-memory store benchmarks** from **end-to-end TCP RESP2 loopback benchmarks** in [`benchmarks/benchmark_test.go`](../benchmarks/benchmark_test.go).

## Running Benchmarks

```bash
go test -bench=. -benchmem ./benchmarks
```

On Windows PowerShell, quote the `-bench` flag so `.` is not split as a package path:

```powershell
go test '-bench=.' -benchmem ./benchmarks
```

## Included Benchmarks

| Benchmark | Layer | What It Measures |
| :--- | :--- | :--- |
| `BenchmarkStoreSet` | `internal/store` | Single-threaded `Set` throughput & allocations |
| `BenchmarkStoreGet` | `internal/store` | Single-threaded `Get` cache hits & defensive copy cost |
| `BenchmarkStoreMixed80Read20Write` | `internal/store` | 80% read / 20% write workload |
| `BenchmarkStoreEviction` | `internal/store` | Steady-state LRU eviction cost under 4 KiB cap |
| `BenchmarkStoreTTLExpiration` | `internal/store` | TTL writes combined with periodic active expiration sweeps |
| `BenchmarkStoreParallel` | `internal/store` | Multi-goroutine contention on `Store.mu` |
| `BenchmarkTCPSet` | `internal/server` | End-to-end TCP RESP2 `SET` round-trip latency & throughput |
| `BenchmarkTCPGet` | `internal/server` | End-to-end TCP RESP2 `GET` round-trip latency & throughput |
| `BenchmarkTCPConcurrentClients` | `internal/server` | Parallel TCP clients hitting localhost server |
| `BenchmarkTCPLatencyMedianP95` | `internal/server` | Reports `p50-us` and `p95-us` TCP GET request latencies (100-op batches) |

## Measured Results

- **Environment:** `go1.27.4`, `windows/amd64`
- **CPU:** `11th Gen Intel(R) Core(TM) i5-1135G7 @ 2.40GHz`
- **Command:** `go test -v '-bench=.' -benchmem ./benchmarks`

| Benchmark | Iterations (`b.N`) | Time / op | Extra Metrics | Bytes / op | Allocs / op |
| :--- | ---: | ---: | :--- | ---: | ---: |
| `BenchmarkStoreSet-8` | 10,546,342 | 99.57 ns/op | — | 48 B/op | 1 allocs/op |
| `BenchmarkStoreGet-8` | 12,815,446 | 95.24 ns/op | — | 48 B/op | 1 allocs/op |
| `BenchmarkStoreMixed80Read20Write-8` | 12,861,969 | 101.6 ns/op | — | 48 B/op | 1 allocs/op |
| `BenchmarkStoreEviction-8` | 2,122,750 | 711.2 ns/op | — | 216 B/op | 6 allocs/op |
| `BenchmarkStoreTTLExpiration-8` | 2,226,328 | 519.1 ns/op | — | 174 B/op | 5 allocs/op |
| `BenchmarkStoreParallel-8` | 1,969,076 | 655.4 ns/op | — | 61 B/op | 2 allocs/op |
| `BenchmarkTCPSet-8` | 33,482 | 45,173 ns/op | — | 513 B/op | 15 allocs/op |
| `BenchmarkTCPGet-8` | 37,813 | 28,300 ns/op | — | 351 B/op | 13 allocs/op |
| `BenchmarkTCPConcurrentClients-8` | 133,765 | 12,603 ns/op | — | 328 B/op | 13 allocs/op |
| `BenchmarkTCPLatencyMedianP95-8` | 43,401 | 29,679 ns/op | `29.88 p50-us`, `45.37 p95-us` | 320 B/op | 13 allocs/op |
