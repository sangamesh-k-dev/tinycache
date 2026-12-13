package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	"tinycache/internal/metrics"
	"tinycache/internal/protocol"
)

func main() {
	host := flag.String("host", "127.0.0.1", "TinyCache server host")
	port := flag.Int("port", 6380, "TinyCache server port")
	timeout := flag.Duration("timeout", 5*time.Second, "connection and request timeout")
	flag.Parse()

	addr := net.JoinHostPort(*host, strconv.Itoa(*port))
	conn, err := net.DialTimeout("tcp", addr, *timeout)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Could not connect to TinyCache at %s: %v\n", addr, err)
		os.Exit(1)
	}
	defer conn.Close()

	parser := protocol.NewParser(conn, 4*1024*1024, 1024)

	// Optional one-shot execution when arguments follow flags (e.g. tinycache-cli PING).
	if flag.NArg() > 0 {
		if err := executeAndPrint(conn, parser, flag.Args(), *timeout); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	fmt.Printf("TinyCache CLI v%s\nConnected to %s\n", metrics.Version, addr)
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	for {
		fmt.Print("tinycache> ")
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				fmt.Fprintf(os.Stderr, "\nInput error: %v\n", err)
			} else {
				fmt.Println("\nDisconnected.")
			}
			return
		}

		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		args, err := splitArgs(line)
		if err != nil {
			fmt.Printf("(error) %v\n", err)
			continue
		}
		if len(args) == 0 {
			continue
		}

		cmdUpper := strings.ToUpper(args[0])
		if cmdUpper == "EXIT" {
			args[0] = "QUIT"
			cmdUpper = "QUIT"
		}

		if err := executeAndPrint(conn, parser, args, *timeout); err != nil {
			fmt.Fprintf(os.Stderr, "Connection error: %v\n", err)
			os.Exit(1)
		}

		if cmdUpper == "QUIT" {
			fmt.Println("Disconnected.")
			return
		}
	}
}

func executeAndPrint(conn net.Conn, parser *protocol.Parser, args []string, timeout time.Duration) error {
	payload, err := protocol.EncodeCommand(args...)
	if err != nil {
		return err
	}
	if timeout > 0 {
		_ = conn.SetWriteDeadline(time.Now().Add(timeout))
	}
	if _, err := conn.Write(payload); err != nil {
		return err
	}

	if timeout > 0 {
		_ = conn.SetReadDeadline(time.Now().Add(timeout))
	}
	reply, err := parser.ReadValue()
	if err != nil {
		return err
	}

	if strings.EqualFold(args[0], "QUIT") && reply.Type == protocol.TypeSimpleString && reply.Str == "OK" {
		return nil
	}
	fmt.Println(formatValue(reply, 0))
	return nil
}

func formatValue(v protocol.Value, indent int) string {
	switch v.Type {
	case protocol.TypeSimpleString:
		return v.Str
	case protocol.TypeError:
		return "(error) " + v.Str
	case protocol.TypeInteger:
		return fmt.Sprintf("(integer) %d", v.Int)
	case protocol.TypeBulkString:
		if v.IsNull {
			return "(nil)"
		}
		s := string(v.Bulk)
		if strings.Contains(s, "\n") {
			return strings.TrimRight(s, "\r\n")
		}
		return fmt.Sprintf("%q", s)
	case protocol.TypeArray:
		if v.IsNull {
			return "(nil)"
		}
		if len(v.Array) == 0 {
			return "(empty array)"
		}
		var b strings.Builder
		prefix := strings.Repeat(" ", indent)
		for i, item := range v.Array {
			if i > 0 {
				b.WriteByte('\n')
				b.WriteString(prefix)
			}
			fmt.Fprintf(&b, "%d) %s", i+1, formatValue(item, indent+3))
		}
		return b.String()
	default:
		return fmt.Sprintf("%v", v)
	}
}

// splitArgs tokenizes a CLI input line, supporting single quotes, double quotes, and backslash escapes.
func splitArgs(line string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inToken := false
	var quote rune

	runes := []rune(line)
	for i := 0; i < len(runes); i++ {
		r := runes[i]

		if quote != 0 {
			if r == '\\' && quote == '"' {
				if i+1 >= len(runes) {
					return nil, errors.New("unterminated escape sequence")
				}
				i++
				cur.WriteRune(unescapeRune(runes[i]))
				continue
			}
			if r == quote {
				quote = 0
				continue
			}
			cur.WriteRune(r)
			continue
		}

		if unicode.IsSpace(r) {
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
			continue
		}

		if r == '"' || r == '\'' {
			quote = r
			inToken = true
			continue
		}

		if r == '\\' {
			if i+1 >= len(runes) {
				return nil, errors.New("unterminated escape sequence")
			}
			i++
			cur.WriteRune(unescapeRune(runes[i]))
			inToken = true
			continue
		}

		cur.WriteRune(r)
		inToken = true
	}

	if quote != 0 {
		return nil, errors.New("unterminated quoted argument")
	}
	if inToken {
		args = append(args, cur.String())
	}
	return args, nil
}

func unescapeRune(r rune) rune {
	switch r {
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	case 't':
		return '\t'
	default:
		return r
	}
}
