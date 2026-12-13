package protocol

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"testing/iotest"
)

func TestRoundTripAllRESP2Types(t *testing.T) {
	values := []Value{
		SimpleString("OK"),
		ErrorValue("ERR invalid command"),
		Integer(-42),
		Integer(0),
		BulkString([]byte("hello\r\n\x00world")),
		BulkString([]byte{}),
		NullBulkString(),
		Array(BulkString([]byte("SET")), BulkString([]byte("name")), BulkString([]byte("Sangamesh"))),
		NullArray(),
	}

	var buf bytes.Buffer
	for _, v := range values {
		if err := WriteValue(&buf, v); err != nil {
			t.Fatalf("WriteValue failed: %v", err)
		}
	}

	p := NewParser(&buf, 4096, 64)
	for i, want := range values {
		got, err := p.ReadValue()
		if err != nil {
			t.Fatalf("case %d ReadValue failed: %v", i, err)
		}
		if got.Type != want.Type || got.IsNull != want.IsNull || got.Str != want.Str || got.Int != want.Int || !bytes.Equal(got.Bulk, want.Bulk) || len(got.Array) != len(want.Array) {
			t.Fatalf("case %d mismatch: got %+v want %+v", i, got, want)
		}
	}

	if _, err := p.ReadValue(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF after consuming all values, got %v", err)
	}
}

func TestFragmentedAndPipelinedReads(t *testing.T) {
	cmd1, _ := EncodeCommand("SET", "k", "v")
	cmd2, _ := EncodeCommand("GET", "k")
	stream := append(cmd1, cmd2...)

	// OneByteReader simulates extreme TCP fragmentation (1 byte per Read call).
	p := NewParser(iotest.OneByteReader(bytes.NewReader(stream)), 4096, 64)

	args1, err := p.ReadCommand()
	if err != nil {
		t.Fatalf("ReadCommand 1 failed: %v", err)
	}
	if len(args1) != 3 || string(args1[0]) != "SET" || string(args1[1]) != "k" || string(args1[2]) != "v" {
		t.Fatalf("unexpected args1: %q", args1)
	}

	args2, err := p.ReadCommand()
	if err != nil {
		t.Fatalf("ReadCommand 2 failed: %v", err)
	}
	if len(args2) != 2 || string(args2[0]) != "GET" || string(args2[1]) != "k" {
		t.Fatalf("unexpected args2: %q", args2)
	}
}

func TestParserRejectsMalformedAndOversizedFrames(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		wantErr error
	}{
		{"unsupported prefix", "%1\r\n+a\r\n+b\r\n", ErrUnsupportedType},
		{"missing CR", "+OK\n", ErrProtocol},
		{"negative bulk len", "$-2\r\n", ErrProtocol},
		{"missing bulk CRLF", "$3\r\nabcXX", ErrProtocol},
		{"oversized bulk len", "$1024\r\n", ErrRequestTooLarge},
		{"too many args", "*10\r\n$1\r\na\r\n", ErrTooManyArgs},
		{"non-array command", "+PING\r\n", ErrProtocol},
		{"empty array command", "*0\r\n", ErrProtocol},
		{"null bulk arg in command", "*1\r\n$-1\r\n", ErrProtocol},
		{"truncated stream", "*2\r\n$3\r\nGET\r\n$3\r\nab", io.ErrUnexpectedEOF},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := NewParser(bytes.NewBufferString(tc.payload), 64, 4)
			_, err := p.ReadCommand()
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("expected %v, got %v", tc.wantErr, err)
			}
		})
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte("*3\r\n$3\r\nSET\r\n$4\r\nname\r\n$9\r\nSangamesh\r\n"))
	f.Add([]byte("+OK\r\n"))
	f.Add([]byte(":123\r\n"))
	f.Add([]byte("$-1\r\n"))
	f.Add([]byte("*-1\r\n"))
	f.Add([]byte("-ERR bad\r\n"))
	f.Add([]byte("*1\r\n$0\r\n\r\n"))

	f.Fuzz(func(t *testing.T, data []byte) {
		p := NewParser(bytes.NewReader(data), 4096, 64)
		for i := 0; i < 8; i++ {
			_, err := p.ReadValue()
			if err != nil {
				break
			}
		}
	})
}
