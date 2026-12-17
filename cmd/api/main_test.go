package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Chebrolupavanapranavi/upi-reconciler/internal/handler"
	"github.com/Chebrolupavanapranavi/upi-reconciler/internal/store"
)

func TestRouterRoutes_IncludingCSV(t *testing.T) {
	router := newRouter(handler.NewTxnHandler(store.NewMemoryStore()))

	// 1. GET /health
	healthRec := httptest.NewRecorder()
	router.ServeHTTP(healthRec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if healthRec.Code != http.StatusOK {
		t.Fatalf("GET /health status = %d, want 200", healthRec.Code)
	}

	// 2. GET /transactions/csv -> 405 Method Not Allowed
	badCSVRec := httptest.NewRecorder()
	router.ServeHTTP(badCSVRec, httptest.NewRequest(http.MethodGet, "/transactions/csv", nil))
	if badCSVRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /transactions/csv status = %d, want 405", badCSVRec.Code)
	}

	// 3. POST /transactions/csv -> 200 OK
	csvPayload := strings.Join([]string{
		"date,raw_description,amount_paise,type",
		"2026-12-05,UPI/1001/SWIGGY/swiggy@axisbank,45000,DEBIT",
		"2026-12-06,UPI/1002/UBER/uber@okicici,25000,DEBIT",
	}, "\n")
	csvRec := httptest.NewRecorder()
	router.ServeHTTP(csvRec, httptest.NewRequest(http.MethodPost, "/transactions/csv", strings.NewReader(csvPayload)))
	if csvRec.Code != http.StatusOK {
		t.Fatalf("POST /transactions/csv status = %d, want 200: %s", csvRec.Code, csvRec.Body.String())
	}

	var csvResp struct {
		TotalRows     int `json:"total_rows"`
		InsertedCount int `json:"inserted_count"`
	}
	if err := json.Unmarshal(csvRec.Body.Bytes(), &csvResp); err != nil {
		t.Fatalf("decode CSV response: %v", err)
	}
	if csvResp.TotalRows != 2 || csvResp.InsertedCount != 2 {
		t.Errorf("CSV import counts = %+v, want total=2 inserted=2", csvResp)
	}

	// 4. GET /transactions -> 200 OK with 2 items
	listRec := httptest.NewRecorder()
	router.ServeHTTP(listRec, httptest.NewRequest(http.MethodGet, "/transactions", nil))
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /transactions status = %d, want 200", listRec.Code)
	}
	var listResp struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if listResp.Count != 2 {
		t.Errorf("GET /transactions count = %d, want 2", listResp.Count)
	}

	// 5. GET /summary?month=2026-12 -> 200 OK
	sumRec := httptest.NewRecorder()
	router.ServeHTTP(sumRec, httptest.NewRequest(http.MethodGet, "/summary?month=2026-12", nil))
	if sumRec.Code != http.StatusOK {
		t.Fatalf("GET /summary status = %d, want 200", sumRec.Code)
	}
}

func TestServeWithGracefulShutdown(t *testing.T) {
	router := newRouter(handler.NewTxnHandler(store.NewMemoryStore()))
	srv := &http.Server{
		Addr:              "127.0.0.1:0",
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	if err := serveWithGracefulShutdown(ctx, cancel, srv, 2*time.Second); err != nil {
		t.Fatalf("serveWithGracefulShutdown returned unexpected error: %v", err)
	}
}
