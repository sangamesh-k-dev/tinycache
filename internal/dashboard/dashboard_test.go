package dashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tinycache/internal/config"
	"tinycache/internal/metrics"
	"tinycache/internal/server"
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

func TestDashboardStressOTPAndClearEndToEnd(t *testing.T) {
	cfg := config.Default()
	cfg.Port = 0
	m := metrics.New()
	s := store.New(cfg.MaxMemory, store.RealClock{}, m)
	srv := server.New(cfg, s, m, nil)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	tcpAddr := ln.Addr().(*net.TCPAddr)
	cfg.Port = tcpAddr.Port

	go func() {
		_ = srv.Serve(ln)
	}()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	d := New(cfg, s, m)
	h := d.Handler()

	// Blast 2,000 concurrent OTP writes across 10 real TCP clients via /api/stress/otp
	reqStress := httptest.NewRequest(http.MethodPost, "/api/stress/otp", bytes.NewBufferString(`{"count":2000,"clients":10,"ttl_seconds":120}`))
	recStress := httptest.NewRecorder()
	h.ServeHTTP(recStress, reqStress)
	if recStress.Code != http.StatusOK {
		t.Fatalf("stress status=%d body=%s", recStress.Code, recStress.Body.String())
	}

	var stressResp stressOTPResponse
	if err := json.Unmarshal(recStress.Body.Bytes(), &stressResp); err != nil {
		t.Fatalf("decode stressResp failed: %v", err)
	}
	if !stressResp.OK || stressResp.Succeeded != 2000 || stressResp.Failed != 0 || stressResp.LiveKeys != 2000 {
		t.Fatalf("unexpected stressResp: %+v", stressResp)
	}

	// Verify /api/state pagination and query filtering across all 2,000 keys
	reqState := httptest.NewRequest(http.MethodGet, "/api/state?page=2&limit=100", nil)
	recState := httptest.NewRecorder()
	h.ServeHTTP(recState, reqState)
	var st stateResponse
	if err := json.Unmarshal(recState.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode state failed: %v", err)
	}
	if st.Keys != 2000 || st.Page != 2 || st.TotalPages != 20 || len(st.Entries) != maxInspectEntries {
		t.Fatalf("expected Keys=2000 Page=2 TotalPages=20 len=%d, got %+v", maxInspectEntries, st)
	}

	reqSearch := httptest.NewRequest(http.MethodGet, "/api/state?q=otp:user:1999", nil)
	recSearch := httptest.NewRecorder()
	h.ServeHTTP(recSearch, reqSearch)
	var stSearch stateResponse
	if err := json.Unmarshal(recSearch.Body.Bytes(), &stSearch); err != nil {
		t.Fatalf("decode search failed: %v", err)
	}
	if stSearch.FilteredKeys != 1 || len(stSearch.Entries) != 1 || stSearch.Entries[0].Key != "otp:user:1999" {
		t.Fatalf("unexpected search response: %+v", stSearch)
	}

	// Verify /api/clear removes all 2,000 keys
	reqClear := httptest.NewRequest(http.MethodPost, "/api/clear", nil)
	recClear := httptest.NewRecorder()
	h.ServeHTTP(recClear, reqClear)
	if recClear.Code != http.StatusOK || s.Size() != 0 {
		t.Fatalf("clear failed: code=%d size=%d", recClear.Code, s.Size())
	}
}
