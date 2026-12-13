package protocol

import "errors"

// Type identifies a RESP2 wire data type prefix byte.
type Type byte

const (
	TypeSimpleString Type = '+'
	TypeError        Type = '-'
	TypeInteger      Type = ':'
	TypeBulkString   Type = '$'
	TypeArray        Type = '*'
)

var (
	ErrProtocol        = errors.New("protocol error: malformed RESP2 frame")
	ErrRequestTooLarge = errors.New("protocol error: request exceeds maximum size")
	ErrTooManyArgs     = errors.New("protocol error: array exceeds maximum argument count")
	ErrUnsupportedType = errors.New("protocol error: unsupported RESP type")
)

// Value represents a decoded or encoded RESP2 frame.
type Value struct {
	Type   Type
	Str    string
	Int    int64
	Bulk   []byte
	Array  []Value
	IsNull bool
}

func SimpleString(s string) Value {
	return Value{Type: TypeSimpleString, Str: s}
}

func ErrorValue(msg string) Value {
	return Value{Type: TypeError, Str: msg}
}

func Integer(n int64) Value {
	return Value{Type: TypeInteger, Int: n}
}

func BulkString(b []byte) Value {
	return Value{Type: TypeBulkString, Bulk: b}
}

func NullBulkString() Value {
	return Value{Type: TypeBulkString, IsNull: true}
}

func Array(items ...Value) Value {
	return Value{Type: TypeArray, Array: items}
}

func NullArray() Value {
	return Value{Type: TypeArray, IsNull: true}
}
