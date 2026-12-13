package protocol

import (
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"
)

var crlf = []byte("\r\n")

// WriteValue serializes a RESP2 Value to w.
func WriteValue(w io.Writer, v Value) error {
	switch v.Type {
	case TypeSimpleString:
		return WriteSimpleString(w, v.Str)
	case TypeError:
		return WriteError(w, v.Str)
	case TypeInteger:
		return WriteInteger(w, v.Int)
	case TypeBulkString:
		if v.IsNull {
			return WriteNullBulkString(w)
		}
		return WriteBulkString(w, v.Bulk)
	case TypeArray:
		if v.IsNull {
			_, err := w.Write([]byte("*-1\r\n"))
			return err
		}
		if err := WriteArrayHeader(w, len(v.Array)); err != nil {
			return err
		}
		for _, item := range v.Array {
			if err := WriteValue(w, item); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrUnsupportedType, v.Type)
	}
}

// WriteSimpleString writes a RESP2 simple string (+...\r\n).
func WriteSimpleString(w io.Writer, s string) error {
	clean := sanitizeInline(s)
	_, err := io.WriteString(w, "+"+clean+"\r\n")
	return err
}

// WriteError writes a RESP2 error (-...\r\n).
func WriteError(w io.Writer, msg string) error {
	clean := sanitizeInline(msg)
	_, err := io.WriteString(w, "-"+clean+"\r\n")
	return err
}

// WriteInteger writes a RESP2 integer (:N\r\n).
func WriteInteger(w io.Writer, n int64) error {
	_, err := io.WriteString(w, ":"+strconv.FormatInt(n, 10)+"\r\n")
	return err
}

// WriteBulkString writes a binary-safe RESP2 bulk string ($len\r\n<bytes>\r\n).
func WriteBulkString(w io.Writer, b []byte) error {
	if _, err := io.WriteString(w, "$"+strconv.Itoa(len(b))+"\r\n"); err != nil {
		return err
	}
	if len(b) > 0 {
		if _, err := w.Write(b); err != nil {
			return err
		}
	}
	_, err := w.Write(crlf)
	return err
}

// WriteNullBulkString writes a RESP2 null bulk string ($-1\r\n).
func WriteNullBulkString(w io.Writer) error {
	_, err := w.Write([]byte("$-1\r\n"))
	return err
}

// WriteArrayHeader writes a RESP2 array header (*N\r\n).
func WriteArrayHeader(w io.Writer, count int) error {
	_, err := io.WriteString(w, "*"+strconv.Itoa(count)+"\r\n")
	return err
}

// EncodeCommand serializes command arguments as a RESP2 array of bulk strings.
func EncodeCommand(args ...string) ([]byte, error) {
	var buf bytes.Buffer
	if err := WriteArrayHeader(&buf, len(args)); err != nil {
		return nil, err
	}
	for _, arg := range args {
		if err := WriteBulkString(&buf, []byte(arg)); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}

func sanitizeInline(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	r := strings.NewReplacer("\r", " ", "\n", " ")
	return r.Replace(s)
}
