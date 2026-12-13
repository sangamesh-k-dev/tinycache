package main

import (
	"reflect"
	"testing"

	"tinycache/internal/protocol"
)

func TestSplitArgs(t *testing.T) {
	args, err := splitArgs(`SET greeting "hello \"tiny\" world" EX 60`)
	if err != nil {
		t.Fatalf("splitArgs failed: %v", err)
	}
	want := []string{"SET", "greeting", `hello "tiny" world`, "EX", "60"}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("got %#v, want %#v", args, want)
	}

	args2, err := splitArgs(`SET empty ""`)
	if err != nil {
		t.Fatalf("splitArgs empty quotes failed: %v", err)
	}
	if !reflect.DeepEqual(args2, []string{"SET", "empty", ""}) {
		t.Fatalf("got %#v", args2)
	}

	if _, err := splitArgs(`SET k "unclosed`); err == nil {
		t.Fatal("expected error for unclosed quote")
	}
}

func TestFormatValue(t *testing.T) {
	if got := formatValue(protocol.SimpleString("PONG"), 0); got != "PONG" {
		t.Fatalf("unexpected simple string format: %q", got)
	}
	if got := formatValue(protocol.BulkString([]byte("TinyCache")), 0); got != `"TinyCache"` {
		t.Fatalf("unexpected bulk string format: %q", got)
	}
	if got := formatValue(protocol.NullBulkString(), 0); got != "(nil)" {
		t.Fatalf("unexpected null format: %q", got)
	}
	if got := formatValue(protocol.Integer(42), 0); got != "(integer) 42" {
		t.Fatalf("unexpected integer format: %q", got)
	}
}
