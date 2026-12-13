package dashboard

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode"

	"tinycache/internal/commands"
	"tinycache/internal/config"
	"tinycache/internal/metrics"
	"tinycache/internal/protocol"
	"tinycache/internal/store"
)

//go:embed static/index.html
var staticFS embed.FS

// Dashboard serves the embedded local engine visualizer and JSON inspection API.
type Dashboard struct {
	cfg      config.Config
	store    *store.Store
	metrics  *metrics.Metrics
	registry *commands.Registry
	mux      *http.ServeMux
}

type stateResponse struct {
	Version          string                `json:"version"`
	TCPAddress       string                `json:"tcp_address"`
	UptimeSeconds    int64                 `json:"uptime_seconds"`
	ConnectedClients int64                 `json:"connected_clients"`
	TotalCommands    int64                 `json:"total_commands"`
	CacheHits        int64                 `json:"cache_hits"`
	CacheMisses      int64                 `json:"cache_misses"`
	ExpiredKeys      int64                 `json:"expired_keys"`
	EvictedKeys      int64                 `json:"evicted_keys"`
	LogicalUsedBytes int64                 `json:"logical_used_bytes"`
	LogicalMaxBytes  int64                 `json:"logical_max_bytes"`
	Keys             int                   `json:"keys"`
	EvictionPolicy   string                `json:"eviction_policy"`
	Entries          []store.EntrySnapshot `json:"entries"`
}

type commandRequest struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

type commandResponse struct {
	OK    bool   `json:"ok"`
	Type  string `json:"type"`
	Reply string `json:"reply"`
}

// New constructs a Dashboard backed by cfg, s, and m.
func New(cfg config.Config, s *store.Store, m *metrics.Metrics) *Dashboard {
	d := &Dashboard{
		cfg:      cfg,
		store:    s,
		metrics:  m,
		registry: commands.NewRegistry(s, cfg, m),
		mux:      http.NewServeMux(),
	}
	d.mux.HandleFunc("GET /", d.handleIndex)
	d.mux.HandleFunc("GET /api/state", d.handleState)
	d.mux.HandleFunc("POST /api/command", d.handleCommand)
	return d
}

// Handler returns the HTTP handler for the dashboard server.
func (d *Dashboard) Handler() http.Handler {
	return d.mux
}

func (d *Dashboard) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	data, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, "dashboard asset unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (d *Dashboard) handleState(w http.ResponseWriter, r *http.Request) {
	entries := d.store.Inspect()
	var snap metrics.Snapshot
	if d.metrics != nil {
		snap = d.metrics.Snapshot(d.cfg.Port, d.store.UsedBytes(), d.store.MaxBytes(), len(entries))
	} else {
		snap = metrics.Snapshot{
			Version:          metrics.Version,
			TCPPort:          d.cfg.Port,
			LogicalUsedBytes: d.store.UsedBytes(),
			LogicalMaxBytes:  d.store.MaxBytes(),
			Keys:             len(entries),
		}
	}

	resp := stateResponse{
		Version:          snap.Version,
		TCPAddress:       d.cfg.Address(),
		UptimeSeconds:    snap.UptimeSeconds,
		ConnectedClients: snap.ConnectedClients,
		TotalCommands:    snap.TotalCommands,
		CacheHits:        snap.CacheHits,
		CacheMisses:      snap.CacheMisses,
		ExpiredKeys:      snap.ExpiredKeys,
		EvictedKeys:      snap.EvictedKeys,
		LogicalUsedBytes: snap.LogicalUsedBytes,
		LogicalMaxBytes:  snap.LogicalMaxBytes,
		Keys:             snap.Keys,
		EvictionPolicy:   d.cfg.EvictionPolicy,
		Entries:          entries,
	}

	writeJSON(w, http.StatusOK, resp)
}

func (d *Dashboard) handleCommand(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, commandResponse{OK: false, Type: "error", Reply: "request body too large or unreadable"})
		return
	}

	var req commandRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, commandResponse{OK: false, Type: "error", Reply: "invalid JSON payload"})
		return
	}

	args := req.Args
	if len(args) == 0 && strings.TrimSpace(req.Command) != "" {
		parsed, err := splitArgs(req.Command)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, commandResponse{OK: false, Type: "error", Reply: err.Error()})
			return
		}
		args = parsed
	}
	if len(args) == 0 {
		writeJSON(w, http.StatusBadRequest, commandResponse{OK: false, Type: "error", Reply: "empty command"})
		return
	}

	if strings.EqualFold(args[0], "QUIT") {
		writeJSON(w, http.StatusOK, commandResponse{OK: false, Type: "error", Reply: "QUIT applies only to TCP client connections"})
		return
	}

	rawArgs := make([][]byte, len(args))
	for i, a := range args {
		rawArgs[i] = []byte(a)
	}
	res := d.registry.Execute(rawArgs)

	ok := res.Value.Type != protocol.TypeError
	typeName, formatted := formatValue(res.Value)
	writeJSON(w, http.StatusOK, commandResponse{OK: ok, Type: typeName, Reply: formatted})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func formatValue(v protocol.Value) (string, string) {
	switch v.Type {
	case protocol.TypeSimpleString:
		return "simple_string", v.Str
	case protocol.TypeError:
		return "error", "(error) " + v.Str
	case protocol.TypeInteger:
		return "integer", fmt.Sprintf("(integer) %d", v.Int)
	case protocol.TypeBulkString:
		if v.IsNull {
			return "null", "(nil)"
		}
		s := string(v.Bulk)
		if strings.Contains(s, "\n") {
			return "bulk_string", strings.TrimRight(s, "\r\n")
		}
		return "bulk_string", fmt.Sprintf("%q", s)
	case protocol.TypeArray:
		if v.IsNull {
			return "null", "(nil)"
		}
		if len(v.Array) == 0 {
			return "array", "(empty array)"
		}
		var b strings.Builder
		for i, item := range v.Array {
			if i > 0 {
				b.WriteByte('\n')
			}
			_, rep := formatValue(item)
			fmt.Fprintf(&b, "%d) %s", i+1, rep)
		}
		return "array", b.String()
	default:
		return "unknown", fmt.Sprintf("%v", v)
	}
}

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
