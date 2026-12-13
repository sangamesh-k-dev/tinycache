package main

import (
	"bytes"
	"flag"
	"fmt"
	"log"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"tinycache/internal/protocol"
)

func main() {
	host := flag.String("host", "127.0.0.1", "TinyCache host")
	port := flag.Int("port", 6380, "TinyCache TCP port")
	count := flag.Int("count", 100000, "total OTP keys to send")
	clients := flag.Int("clients", 50, "concurrent TCP worker connections")
	ttl := flag.Int("ttl", 300, "OTP expiration in seconds")
	batchSize := flag.Int("batch", 250, "commands per RESP2 pipeline flush")
	flag.Parse()

	if *count <= 0 || *clients <= 0 || *ttl <= 0 || *batchSize <= 0 {
		log.Fatal("count, clients, ttl, and batch must all be positive")
	}
	if *clients > *count {
		*clients = *count
	}

	addr := net.JoinHostPort(*host, strconv.Itoa(*port))
	ttlStr := strconv.Itoa(*ttl)

	var succeeded atomic.Int64
	var failed atomic.Int64

	base := *count / *clients
	rem := *count % *clients

	fmt.Printf("Sending %d OTPs to %s using %d concurrent TCP clients (batch=%d, ttl=%ds)...\n",
		*count, addr, *clients, *batchSize, *ttl)

	start := time.Now()
	var wg sync.WaitGroup
	for w := 0; w < *clients; w++ {
		nItems := base
		if w < rem {
			nItems++
		}
		offset := w*base + minInt(w, rem)

		wg.Add(1)
		go func(startID, total int) {
			defer wg.Done()

			conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
			if err != nil {
				failed.Add(int64(total))
				return
			}
			defer conn.Close()

			parser := protocol.NewParser(conn, 4*1024*1024, 1024)
			var buf bytes.Buffer

			for sent := 0; sent < total; {
				chunk := *batchSize
				if sent+chunk > total {
					chunk = total - sent
				}
				buf.Reset()
				for j := 0; j < chunk; j++ {
					id := startID + sent + j + 1
					key := "otp:user:" + strconv.Itoa(id)
					code := strconv.Itoa(100000 + (id*7919)%900000)
					_ = protocol.WriteArrayHeader(&buf, 5)
					_ = protocol.WriteBulkString(&buf, []byte("SET"))
					_ = protocol.WriteBulkString(&buf, []byte(key))
					_ = protocol.WriteBulkString(&buf, []byte(code))
					_ = protocol.WriteBulkString(&buf, []byte("EX"))
					_ = protocol.WriteBulkString(&buf, []byte(ttlStr))
				}

				if _, err := conn.Write(buf.Bytes()); err != nil {
					failed.Add(int64(total - sent))
					return
				}
				for j := 0; j < chunk; j++ {
					val, err := parser.ReadValue()
					if err != nil {
						failed.Add(int64(total - sent - j))
						return
					}
					if val.Type == protocol.TypeError {
						failed.Add(1)
					} else {
						succeeded.Add(1)
					}
				}
				sent += chunk
			}
		}(offset, nItems)
	}
	wg.Wait()

	elapsed := time.Since(start)
	opsSec := float64(succeeded.Load()) / elapsed.Seconds()
	fmt.Printf("Done in %s | Succeeded: %d | Failed: %d | Throughput: %.0f OTPs/sec\n",
		elapsed.Round(time.Millisecond), succeeded.Load(), failed.Load(), opsSec)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
