package protocol

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
)

const maxNestingDepth = 8

// Parser reads RESP2 frames from a stream while enforcing request size and arity bounds.
type Parser struct {
	r              *bufio.Reader
	maxRequestSize int
	maxArgs        int
}

// NewParser creates a buffered RESP2 parser with configurable size and argument limits.
func NewParser(r io.Reader, maxRequestSize, maxArgs int) *Parser {
	if maxRequestSize <= 0 {
		maxRequestSize = 4 * 1024 * 1024
	}
	if maxArgs <= 0 {
		maxArgs = 1024
	}
	br, ok := r.(*bufio.Reader)
	if !ok {
		br = bufio.NewReaderSize(r, 16*1024)
	}
	return &Parser{
		r:              br,
		maxRequestSize: maxRequestSize,
		maxArgs:        maxArgs,
	}
}

// Buffered reports how many unread bytes are currently buffered in the reader.
func (p *Parser) Buffered() int {
	return p.r.Buffered()
}

// ReadValue parses the next complete RESP2 Value from the stream.
func (p *Parser) ReadValue() (Value, error) {
	budget := p.maxRequestSize
	return p.readValue(&budget, 0)
}

// ReadCommand parses a RESP2 request array of bulk strings into raw command arguments.
func (p *Parser) ReadCommand() ([][]byte, error) {
	val, err := p.ReadValue()
	if err != nil {
		return nil, err
	}
	if val.Type != TypeArray || val.IsNull {
		return nil, fmt.Errorf("%w: expected RESP2 array command", ErrProtocol)
	}
	if len(val.Array) == 0 {
		return nil, fmt.Errorf("%w: empty command array", ErrProtocol)
	}
	args := make([][]byte, len(val.Array))
	for i, elem := range val.Array {
		if elem.Type != TypeBulkString || elem.IsNull {
			return nil, fmt.Errorf("%w: command argument %d must be a non-null bulk string", ErrProtocol, i)
		}
		args[i] = elem.Bulk
	}
	return args, nil
}

func (p *Parser) readValue(budget *int, depth int) (Value, error) {
	if depth > maxNestingDepth {
		return Value{}, fmt.Errorf("%w: nesting depth exceeded", ErrProtocol)
	}

	line, err := p.readLine(budget, depth == 0)
	if err != nil {
		return Value{}, err
	}
	if len(line) == 0 {
		return Value{}, ErrProtocol
	}

	prefix := Type(line[0])
	payload := line[1:]

	switch prefix {
	case TypeSimpleString:
		return SimpleString(string(payload)), nil

	case TypeError:
		return ErrorValue(string(payload)), nil

	case TypeInteger:
		n, err := parseStrictInt64(payload)
		if err != nil {
			return Value{}, fmt.Errorf("%w: invalid integer", ErrProtocol)
		}
		return Integer(n), nil

	case TypeBulkString:
		n, err := parseStrictInt64(payload)
		if err != nil {
			return Value{}, fmt.Errorf("%w: invalid bulk string length", ErrProtocol)
		}
		if n == -1 {
			return NullBulkString(), nil
		}
		if n < 0 {
			return Value{}, fmt.Errorf("%w: negative bulk string length", ErrProtocol)
		}
		if n > int64(*budget-2) {
			return Value{}, ErrRequestTooLarge
		}

		need := int(n) + 2
		buf := make([]byte, need)
		if _, err := io.ReadFull(p.r, buf); err != nil {
			if errors.Is(err, io.EOF) {
				return Value{}, io.ErrUnexpectedEOF
			}
			return Value{}, err
		}
		*budget -= need

		if buf[n] != '\r' || buf[n+1] != '\n' {
			return Value{}, fmt.Errorf("%w: bulk string missing CRLF terminator", ErrProtocol)
		}
		return BulkString(buf[:n]), nil

	case TypeArray:
		n, err := parseStrictInt64(payload)
		if err != nil {
			return Value{}, fmt.Errorf("%w: invalid array length", ErrProtocol)
		}
		if n == -1 {
			return NullArray(), nil
		}
		if n < 0 {
			return Value{}, fmt.Errorf("%w: negative array length", ErrProtocol)
		}
		if n > int64(p.maxArgs) {
			return Value{}, ErrTooManyArgs
		}

		items := make([]Value, int(n))
		for i := 0; i < int(n); i++ {
			item, err := p.readValue(budget, depth+1)
			if err != nil {
				return Value{}, err
			}
			items[i] = item
		}
		return Array(items...), nil

	default:
		return Value{}, fmt.Errorf("%w: %q", ErrUnsupportedType, line[0])
	}
}

func (p *Parser) readLine(budget *int, atFrameStart bool) ([]byte, error) {
	var line []byte
	for {
		chunk, err := p.r.ReadSlice('\n')
		if len(chunk) > 0 {
			if len(chunk) > *budget {
				return nil, ErrRequestTooLarge
			}
			*budget -= len(chunk)
			line = append(line, chunk...)
		}

		if err == nil {
			break
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			if *budget <= 0 {
				return nil, ErrRequestTooLarge
			}
			continue
		}
		if errors.Is(err, io.EOF) {
			if len(line) == 0 && atFrameStart {
				return nil, io.EOF
			}
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}

	if len(line) < 2 || line[len(line)-2] != '\r' {
		return nil, fmt.Errorf("%w: expected CRLF line ending", ErrProtocol)
	}
	return bytes.TrimSuffix(line, []byte("\r\n")), nil
}

func parseStrictInt64(b []byte) (int64, error) {
	if len(b) == 0 {
		return 0, ErrProtocol
	}
	return strconv.ParseInt(string(b), 10, 64)
}
