package main

import (
	"fmt"
	"log"
	"net"
	"time"

	"tinycache/internal/protocol"
)

func main() {
	conn, err := net.DialTimeout("tcp", "127.0.0.1:6380", 3*time.Second)
	if err != nil {
		log.Fatalf("connect failed: %v", err)
	}
	defer conn.Close()

	parser := protocol.NewParser(conn, 4*1024*1024, 1024)

	run := func(args ...string) protocol.Value {
		raw, err := protocol.EncodeCommand(args...)
		if err != nil {
			log.Fatalf("encode failed: %v", err)
		}
		if _, err := conn.Write(raw); err != nil {
			log.Fatalf("write failed: %v", err)
		}
		val, err := parser.ReadValue()
		if err != nil {
			log.Fatalf("read failed: %v", err)
		}
		return val
	}

	fmt.Println("PING:", run("PING").Str)
	fmt.Println("SET:", run("SET", "project", "TinyCache", "EX", "30").Str)
	fmt.Println("GET:", string(run("GET", "project").Bulk))
	fmt.Println("TTL:", run("TTL", "project").Int)
	fmt.Println("INCR:", run("INCR", "visits").Int)
	fmt.Println("DBSIZE:", run("DBSIZE").Int)
	fmt.Println("QUIT:", run("QUIT").Str)
}
