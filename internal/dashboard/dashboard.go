package dashboard

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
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
	FilteredKeys     int                   `json:"filtered_keys"`
	Page             int                   `json:"page"`
	Limit            int                   `json:"limit"`
	TotalPages       int                   `json:"total_pages"`
	Query            string                `json:"query"`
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

const maxInspectEntries = 100

type stressOTPRequest struct {
	Count      int `json:"count"`
	Clients    int `json:"clients"`
	TTLSeconds int `json:"ttl_seconds"`
}

type stressOTPResponse struct {
	OK           bool    `json:"ok"`
	Count        int     `json:"count"`
	Succeeded    int64   `json:"succeeded"`
	Failed       int64   `json:"failed"`
	Clients      int     `json:"clients"`
	TTLSeconds   int     `json:"ttl_seconds"`
	DurationMs   float64 `json:"duration_ms"`
	OpsPerSec    float64 `json:"ops_per_sec"`
	UsedBytes    int64   `json:"used_bytes"`
	LiveKeys     int     `json:"live_keys"`
	EvictedDelta int64   `json:"evicted_delta"`
	Error        string  `json:"error,omitempty"`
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
	d.mux.HandleFunc("POST /api/stress/otp", d.handleStressOTP)
	d.mux.HandleFunc("POST /api/clear", d.handleClear)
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
	q := r.URL.Query()
	page := parsePositiveInt(q.Get("page"), 1)
	limit := parsePositiveInt(q.Get("limit"), maxInspectEntries)
	if limit > 500 {
		limit = 500
	}
	filter := strings.TrimSpace(q.Get("q"))

	offset := (page - 1) * limit
	entries, filteredTotal := d.store.InspectPage(offset, limit, filter)

	totalPages := 1
	if filteredTotal > 0 {
		totalPages = (filteredTotal + limit - 1) / limit
	}
	if page > totalPages {
		page = totalPages
		offset = (page - 1) * limit
		entries, filteredTotal = d.store.InspectPage(offset, limit, filter)
	}

	totalKeys := d.store.Size()
	var snap metrics.Snapshot
	if d.metrics != nil {
		snap = d.metrics.Snapshot(d.cfg.Port, d.store.UsedBytes(), d.store.MaxBytes(), totalKeys)
	} else {
		snap = metrics.Snapshot{
			Version:          metrics.Version,
			TCPPort:          d.cfg.Port,
			LogicalUsedBytes: d.store.UsedBytes(),
			LogicalMaxBytes:  d.store.MaxBytes(),
			Keys:             totalKeys,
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
		FilteredKeys:     filteredTotal,
		Page:             page,
		Limit:            limit,
		TotalPages:       totalPages,
		Query:            filter,
		EvictionPolicy:   d.cfg.EvictionPolicy,
		Entries:          entries,
	}

	writeJSON(w, http.StatusOK, resp)
}

func parsePositiveInt(raw string, fallback int) int {
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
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

func (d *Dashboard) handleClear(w http.ResponseWriter, r *http.Request) {
	keys, err := d.store.Keys("*")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, commandResponse{OK: false, Type: "error", Reply: err.Error()})
		return
	}
	deleted := d.store.DeleteMany(keys)
	writeJSON(w, http.StatusOK, commandResponse{
		OK:    true,
		Type:  "integer",
		Reply: fmt.Sprintf("Cleared %d keys", deleted),
	})
}

func (d *Dashboard) handleStressOTP(w http.ResponseWriter, r *http.Request) {
	req := stressOTPRequest{
		Count:      100000,
		Clients:    50,
		TTLSeconds: 300,
	}
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
		body, err := io.ReadAll(r.Body)
		if err == nil && len(bytes.TrimSpace(body)) > 0 {
			if err := json.Unmarshal(body, &req); err != nil {
				writeJSON(w, http.StatusBadRequest, stressOTPResponse{OK: false, Error: "invalid JSON payload"})
				return
			}
		}
	}

	if req.Count <= 0 {
		req.Count = 100000
	}
	if req.Count > 200000 {
		req.Count = 200000
	}
	if req.Clients <= 0 {
		req.Clients = 50
	}
	maxAllowedClients := d.cfg.MaxClients
	if maxAllowedClients <= 0 {
		maxAllowedClients = 50
	}
	if req.Clients > maxAllowedClients {
		req.Clients = maxAllowedClients
	}
	if req.Clients > req.Count {
		req.Clients = req.Count
	}
	if req.TTLSeconds <= 0 {
		req.TTLSeconds = 300
	}

	var evictedBefore int64
	if d.metrics != nil {
		evictedBefore = d.metrics.EvictedKeys()
	}

	addr := d.cfg.Address()
	ttlStr := strconv.Itoa(req.TTLSeconds)
	const batchSize = 250

	var succeeded atomic.Int64
	var failed atomic.Int64
	var firstErr atomic.Value

	start := time.Now()
	var wg sync.WaitGroup

	base := req.Count / req.Clients
	rem := req.Count % req.Clients

	for wIdx := 0; wIdx < req.Clients; wIdx++ {
		nItems := base
		if wIdx < rem {
			nItems++
		}
		offset := wIdx*base + minInt(wIdx, rem)

		wg.Add(1)
		go func(startID, total int) {
			defer wg.Done()

			conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
			if err != nil {
				failed.Add(int64(total))
				firstErr.CompareAndSwap("", err.Error())
				return
			}
			defer conn.Close()

			parser := protocol.NewParser(conn, d.cfg.MaxRequestSize, d.cfg.MaxArgs)
			var buf bytes.Buffer

			for sent := 0; sent < total; {
				chunk := batchSize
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

				_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if _, err := conn.Write(buf.Bytes()); err != nil {
					failed.Add(int64(total - sent))
					firstErr.CompareAndSwap("", err.Error())
					return
				}

				_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
				for j := 0; j < chunk; j++ {
					val, err := parser.ReadValue()
					if err != nil {
						failed.Add(int64(total - sent - j))
						firstErr.CompareAndSwap("", err.Error())
						return
					}
					if val.Type == protocol.TypeError {
						failed.Add(1)
						firstErr.CompareAndSwap("", val.Str)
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
	ms := float64(elapsed.Nanoseconds()) / 1e6
	if ms <= 0 {
		ms = 0.01
	}
	opsSec := float64(succeeded.Load()) / (ms / 1000.0)

	var evictedAfter int64
	if d.metrics != nil {
		evictedAfter = d.metrics.EvictedKeys()
	}

	errMsg, _ := firstErr.Load().(string)
	writeJSON(w, http.StatusOK, stressOTPResponse{
		OK:           failed.Load() == 0,
		Count:        req.Count,
		Succeeded:    succeeded.Load(),
		Failed:       failed.Load(),
		Clients:      req.Clients,
		TTLSeconds:   req.TTLSeconds,
		DurationMs:   ms,
		OpsPerSec:    opsSec,
		UsedBytes:    d.store.UsedBytes(),
		LiveKeys:     d.store.Size(),
		EvictedDelta: evictedAfter - evictedBefore,
		Error:        errMsg,
	})
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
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
