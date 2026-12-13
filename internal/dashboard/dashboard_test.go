package dashboard

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tinycache/internal/config"
	"tinycache/internal/metrics"
	"tinycache/internal/store"
)

func TestDashboardIndexStateAndCommand(t *testing.T) {
	clk := store.NewMockClock(time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC))
	cfg := config.Default()
	m := metrics.NewWithClock(clk.Now)
	s := store.New(cfg.MaxMemory, clk, m)
	d := New(cfg, s, m)
	h := d.Handler()

	// 1. Index HTML renders
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "TinyCache Live Visualizer") {
		t.Fatalf("unexpected index response: code=%d", rec.Code)
	}

	// 2. Run SET command via /api/command
	cmdBody := `{"command":"SET \"otp:user:42\" \"482910\" EX 30"}`
	reqCmd := httptest.NewRequest(http.MethodPost, "/api/command", bytes.NewBufferString(cmdBody))
	recCmd := httptest.NewRecorder()
	h.ServeHTTP(recCmd, reqCmd)
	if recCmd.Code != http.StatusOK {
		t.Fatalf("command status=%d body=%s", recCmd.Code, recCmd.Body.String())
	}
	var cmdResp commandResponse
	if err := json.Unmarshal(recCmd.Body.Bytes(), &cmdResp); err != nil {
		t.Fatalf("decode cmdResp failed: %v", err)
	}
	if !cmdResp.OK || cmdResp.Reply != "OK" {
		t.Fatalf("unexpected command response: %+v", cmdResp)
	}

	// 3. Inspect /api/state
	reqState := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	recState := httptest.NewRecorder()
	h.ServeHTTP(recState, reqState)
	if recState.Code != http.StatusOK {
		t.Fatalf("state status=%d", recState.Code)
	}
	var st stateResponse
	if err := json.Unmarshal(recState.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode state failed: %v", err)
	}
	if st.Keys != 1 || len(st.Entries) != 1 || st.Entries[0].Key != "otp:user:42" || st.Entries[0].TTLMillis != 30000 {
		t.Fatalf("unexpected state: %+v", st)
	}
}
