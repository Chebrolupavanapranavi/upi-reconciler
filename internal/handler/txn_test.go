package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Chebrolupavanapranavi/upi-reconciler/internal/domain"
	"github.com/Chebrolupavanapranavi/upi-reconciler/internal/store"
)

func TestIngestAndDeduplicateHandler(t *testing.T) {
	s := store.NewMemoryStore()
	h := NewTxnHandler(s)

	payload := []byte(`{
		"date": "2026-12-17",
		"raw_description": "UPI/412345678901/SWIGGY/swiggy@axisbank",
		"amount_paise": 45000,
		"type": "DEBIT"
	}`)

	// First POST should create (201 Created, inserted: true)
	req1 := httptest.NewRequest(http.MethodPost, "/transactions", bytes.NewReader(payload))
	rec1 := httptest.NewRecorder()
	h.IngestTransaction(rec1, req1)

	if rec1.Code != http.StatusCreated {
		t.Fatalf("expected status 201, got %d: %s", rec1.Code, rec1.Body.String())
	}

	var resp1 ingestResponse
	if err := json.Unmarshal(rec1.Body.Bytes(), &resp1); err != nil {
		t.Fatalf("failed to decode response 1: %v", err)
	}
	if !resp1.Inserted {
		t.Fatalf("expected inserted=true on first request")
	}

	// Second identical POST should be deduplicated (200 OK, inserted: false, same ID)
	req2 := httptest.NewRequest(http.MethodPost, "/transactions", bytes.NewReader(payload))
	rec2 := httptest.NewRecorder()
	h.IngestTransaction(rec2, req2)

	if rec2.Code != http.StatusOK {
		t.Fatalf("expected status 200 on duplicate, got %d: %s", rec2.Code, rec2.Body.String())
	}

	var resp2 ingestResponse
	if err := json.Unmarshal(rec2.Body.Bytes(), &resp2); err != nil {
		t.Fatalf("failed to decode response 2: %v", err)
	}
	if resp2.Inserted {
		t.Fatalf("expected inserted=false on duplicate request")
	}
	if resp2.Transaction.ID != resp1.Transaction.ID {
		t.Errorf("expected same transaction ID %q, got %q", resp1.Transaction.ID, resp2.Transaction.ID)
	}
}

func TestIngestCSV_ValidWithDuplicates(t *testing.T) {
	s := store.NewMemoryStore()
	h := NewTxnHandler(s)

	csvBody := strings.Join([]string{
		"date,raw_description,amount_paise,type",
		"2026-11-05,UPI/1001/SWIGGY/swiggy@axisbank,45000,DEBIT",
		"2026-11-05T10:15:00Z,UPI/1002/SWIGGY/swiggy@axisbank,45000,debit",
		"2026-11-10,UPI/1003/AMAZON/amazon@okicici,1500000,DEBIT",
		"2026-11-15,NEFT SALARY NOV,8500000,CREDIT",
	}, "\n")

	req := httptest.NewRequest(http.MethodPost, "/transactions/csv", strings.NewReader(csvBody))
	rec := httptest.NewRecorder()
	h.IngestCSV(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp csvImportResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode CSV import response: %v", err)
	}

	if resp.TotalRows != 4 {
		t.Errorf("TotalRows = %d, want 4", resp.TotalRows)
	}
	if resp.InsertedCount != 3 {
		t.Errorf("InsertedCount = %d, want 3", resp.InsertedCount)
	}
	if resp.DuplicateCount != 1 {
		t.Errorf("DuplicateCount = %d, want 1", resp.DuplicateCount)
	}
	if len(resp.Transactions) != 4 {
		t.Fatalf("len(Transactions) = %d, want 4", len(resp.Transactions))
	}
	if resp.Transactions[0].ID != resp.Transactions[1].ID {
		t.Errorf("duplicate row should return original ID %q, got %q", resp.Transactions[0].ID, resp.Transactions[1].ID)
	}
	if !resp.Transactions[2].IsAnomaly || resp.Transactions[2].AnomalyNote == "" {
		t.Errorf("expected high-value debit row to be flagged as anomaly, got %+v", resp.Transactions[2])
	}
	if resp.Transactions[3].IsAnomaly {
		t.Errorf("expected high-value credit row not to be flagged as anomaly, got %+v", resp.Transactions[3])
	}

	// Re-importing the same CSV should treat all rows as duplicates.
	req2 := httptest.NewRequest(http.MethodPost, "/transactions/csv", strings.NewReader(csvBody))
	rec2 := httptest.NewRecorder()
	h.IngestCSV(rec2, req2)

	if rec2.Code != http.StatusOK {
		t.Fatalf("expected status 200 on re-import, got %d: %s", rec2.Code, rec2.Body.String())
	}
	var resp2 csvImportResponse
	if err := json.Unmarshal(rec2.Body.Bytes(), &resp2); err != nil {
		t.Fatalf("failed to decode second CSV import response: %v", err)
	}
	if resp2.InsertedCount != 0 || resp2.DuplicateCount != 4 {
		t.Errorf("re-import counts = (inserted=%d, dup=%d), want (0, 4)", resp2.InsertedCount, resp2.DuplicateCount)
	}
}

func TestIngestCSV_ValidationAndErrors(t *testing.T) {
	tests := []struct {
		name           string
		method         string
		body           string
		wantStatus     int
		wantBodySubstr string
	}{
		{
			name:           "method not allowed",
			method:         http.MethodGet,
			body:           "",
			wantStatus:     http.StatusMethodNotAllowed,
			wantBodySubstr: "method not allowed",
		},
		{
			name:           "empty body",
			method:         http.MethodPost,
			body:           "",
			wantStatus:     http.StatusBadRequest,
			wantBodySubstr: "header and at least one transaction row",
		},
		{
			name:           "header only without data rows",
			method:         http.MethodPost,
			body:           "date,raw_description,amount_paise,type\n",
			wantStatus:     http.StatusBadRequest,
			wantBodySubstr: "header and at least one transaction row",
		},
		{
			name:           "malformed CSV wrong column count",
			method:         http.MethodPost,
			body:           "date,raw_description,amount_paise,type\n2026-11-05,SWIGGY,45000\n",
			wantStatus:     http.StatusBadRequest,
			wantBodySubstr: "invalid CSV format",
		},
		{
			name:           "malformed CSV unclosed quote",
			method:         http.MethodPost,
			body:           "date,raw_description,amount_paise,type\n2026-11-05,\"SWIGGY,45000,DEBIT\n",
			wantStatus:     http.StatusBadRequest,
			wantBodySubstr: "invalid CSV format",
		},
		{
			name:           "invalid date row",
			method:         http.MethodPost,
			body:           "date,raw_description,amount_paise,type\n05-11-2026,SWIGGY,45000,DEBIT\n",
			wantStatus:     http.StatusBadRequest,
			wantBodySubstr: "invalid date at row 2",
		},
		{
			name:           "non-numeric amount row",
			method:         http.MethodPost,
			body:           "date,raw_description,amount_paise,type\n2026-11-05,SWIGGY,abc,DEBIT\n",
			wantStatus:     http.StatusBadRequest,
			wantBodySubstr: "invalid amount_paise at row 2",
		},
		{
			name:           "zero amount row",
			method:         http.MethodPost,
			body:           "date,raw_description,amount_paise,type\n2026-11-05,SWIGGY,0,DEBIT\n",
			wantStatus:     http.StatusBadRequest,
			wantBodySubstr: "invalid amount_paise at row 2",
		},
		{
			name:           "negative amount row",
			method:         http.MethodPost,
			body:           "date,raw_description,amount_paise,type\n2026-11-05,SWIGGY,-100,DEBIT\n",
			wantStatus:     http.StatusBadRequest,
			wantBodySubstr: "invalid amount_paise at row 2",
		},
		{
			name:           "invalid type row",
			method:         http.MethodPost,
			body:           "date,raw_description,amount_paise,type\n2026-11-05,SWIGGY,45000,DEBIT\n2026-11-06,UBER,25000,TRANSFER\n",
			wantStatus:     http.StatusBadRequest,
			wantBodySubstr: "invalid type at row 3",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := NewTxnHandler(store.NewMemoryStore())
			req := httptest.NewRequest(tc.method, "/transactions/csv", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()

			h.IngestCSV(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body=%q", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.wantBodySubstr) {
				t.Errorf("body %q does not contain %q", rec.Body.String(), tc.wantBodySubstr)
			}
		})
	}
}

func TestListTransactionsHandler(t *testing.T) {
	s := store.NewMemoryStore()
	h := NewTxnHandler(s)

	// Method check
	badMethodRec := httptest.NewRecorder()
	h.ListTransactions(badMethodRec, httptest.NewRequest(http.MethodPost, "/transactions", nil))
	if badMethodRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /transactions to ListTransactions status = %d, want 405", badMethodRec.Code)
	}

	// Empty list
	emptyRec := httptest.NewRecorder()
	h.ListTransactions(emptyRec, httptest.NewRequest(http.MethodGet, "/transactions", nil))
	if emptyRec.Code != http.StatusOK {
		t.Fatalf("empty ListTransactions status = %d, want 200", emptyRec.Code)
	}
	var emptyResp struct {
		Count        int                  `json:"count"`
		Transactions []domain.Transaction `json:"transactions"`
	}
	if err := json.Unmarshal(emptyRec.Body.Bytes(), &emptyResp); err != nil {
		t.Fatalf("failed to decode empty list response: %v", err)
	}
	if emptyResp.Count != 0 || len(emptyResp.Transactions) != 0 {
		t.Fatalf("expected 0 transactions, got count=%d len=%d", emptyResp.Count, len(emptyResp.Transactions))
	}

	// Ingest two transactions via handler and verify insertion order
	payloads := []string{
		`{"date":"2026-11-01","raw_description":"UPI/1/SWIGGY/swiggy@axisbank","amount_paise":30000,"type":"DEBIT"}`,
		`{"date":"2026-11-02","raw_description":"UPI/2/UBER/uber@okicici","amount_paise":22000,"type":"DEBIT"}`,
	}
	for _, body := range payloads {
		rec := httptest.NewRecorder()
		h.IngestTransaction(rec, httptest.NewRequest(http.MethodPost, "/transactions", strings.NewReader(body)))
		if rec.Code != http.StatusCreated {
			t.Fatalf("ingest failed with %d: %s", rec.Code, rec.Body.String())
		}
	}

	listRec := httptest.NewRecorder()
	h.ListTransactions(listRec, httptest.NewRequest(http.MethodGet, "/transactions", nil))
	if listRec.Code != http.StatusOK {
		t.Fatalf("ListTransactions status = %d, want 200", listRec.Code)
	}

	var listResp struct {
		Count        int                  `json:"count"`
		Transactions []domain.Transaction `json:"transactions"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("failed to decode list response: %v", err)
	}
	if listResp.Count != 2 || len(listResp.Transactions) != 2 {
		t.Fatalf("expected 2 transactions, got count=%d len=%d", listResp.Count, len(listResp.Transactions))
	}
	if listResp.Transactions[0].Merchant != "Swiggy" || listResp.Transactions[1].Merchant != "Uber" {
		t.Errorf("unexpected transaction order/merchants: %q, %q",
			listResp.Transactions[0].Merchant, listResp.Transactions[1].Merchant)
	}
}

func TestMonthlySummaryHandler_FilterAndDefaultCurrentUTCMonth(t *testing.T) {
	s := store.NewMemoryStore()
	h := NewTxnHandler(s)

	// Method check
	badMethodRec := httptest.NewRecorder()
	h.MonthlySummary(badMethodRec, httptest.NewRequest(http.MethodPost, "/summary", nil))
	if badMethodRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /summary status = %d, want 405", badMethodRec.Code)
	}

	nowUTC := time.Now().UTC()
	currentMonth := nowUTC.Format("2006-01")
	currentDate := nowUTC.Format("2006-01-02")

	// Use day 15 of the previous month to avoid end-of-month rollover issues.
	prevMonthDate := time.Date(nowUTC.Year(), nowUTC.Month()-1, 15, 12, 0, 0, 0, time.UTC)
	prevMonth := prevMonthDate.Format("2006-01")
	prevDateStr := prevMonthDate.Format("2006-01-02")

	seedPayloads := []string{
		// Current UTC month: 1 normal debit, 1 high-debit anomaly, 1 credit
		`{"date":"` + currentDate + `","raw_description":"UPI/10/SWIGGY/swiggy@axisbank","amount_paise":40000,"type":"DEBIT"}`,
		`{"date":"` + currentDate + `","raw_description":"UPI/11/AMAZON/amazon@okicici","amount_paise":1200000,"type":"DEBIT"}`,
		`{"date":"` + currentDate + `","raw_description":"NEFT SALARY","amount_paise":9000000,"type":"CREDIT"}`,
		// Previous month: 1 debit in Transport & Fuel
		`{"date":"` + prevDateStr + `","raw_description":"UPI/12/UBER/uber@okicici","amount_paise":55000,"type":"DEBIT"}`,
	}
	for _, body := range seedPayloads {
		rec := httptest.NewRecorder()
		h.IngestTransaction(rec, httptest.NewRequest(http.MethodPost, "/transactions", strings.NewReader(body)))
		if rec.Code != http.StatusCreated {
			t.Fatalf("seed ingest failed with %d: %s", rec.Code, rec.Body.String())
		}
	}

	t.Run("explicit month filter", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.MonthlySummary(rec, httptest.NewRequest(http.MethodGet, "/summary?month="+prevMonth, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
		}

		var got domain.MonthlySummary
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("failed to decode summary: %v", err)
		}
		if got.Month != prevMonth {
			t.Errorf("Month = %q, want %q", got.Month, prevMonth)
		}
		if got.TotalDebitPaise != 55000 {
			t.Errorf("TotalDebitPaise = %d, want 55000", got.TotalDebitPaise)
		}
		if got.TotalCreditPaise != 0 {
			t.Errorf("TotalCreditPaise = %d, want 0", got.TotalCreditPaise)
		}
		if got.TransactionCount != 1 {
			t.Errorf("TransactionCount = %d, want 1", got.TransactionCount)
		}
		if got.AnomalyCount != 0 {
			t.Errorf("AnomalyCount = %d, want 0", got.AnomalyCount)
		}
		if got.ByCategory["Transport & Fuel"] != 55000 {
			t.Errorf("ByCategory[Transport & Fuel] = %d, want 55000", got.ByCategory["Transport & Fuel"])
		}
	})

	t.Run("explicit month with no transactions", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.MonthlySummary(rec, httptest.NewRequest(http.MethodGet, "/summary?month=2020-01", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
		}

		var got domain.MonthlySummary
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("failed to decode summary: %v", err)
		}
		if got.Month != "2020-01" || got.TransactionCount != 0 || got.TotalDebitPaise != 0 || got.TotalCreditPaise != 0 {
			t.Errorf("unexpected non-empty summary for empty month: %+v", got)
		}
	})

	for _, target := range []string{"/summary", "/summary?month=", "/summary?month=%20%20"} {
		t.Run("defaults to current UTC month for "+target, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.MonthlySummary(rec, httptest.NewRequest(http.MethodGet, target, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
			}

			var got domain.MonthlySummary
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("failed to decode summary: %v", err)
			}
			if got.Month != currentMonth {
				t.Errorf("Month = %q, want current UTC month %q", got.Month, currentMonth)
			}
			if got.TotalDebitPaise != 1240000 {
				t.Errorf("TotalDebitPaise = %d, want 1240000", got.TotalDebitPaise)
			}
			if got.TotalCreditPaise != 9000000 {
				t.Errorf("TotalCreditPaise = %d, want 9000000", got.TotalCreditPaise)
			}
			if got.TransactionCount != 3 {
				t.Errorf("TransactionCount = %d, want 3", got.TransactionCount)
			}
			if got.AnomalyCount != 1 {
				t.Errorf("AnomalyCount = %d, want 1", got.AnomalyCount)
			}
			if got.ByCategory["Food & Dining"] != 40000 || got.ByCategory["Shopping"] != 1200000 {
				t.Errorf("unexpected ByCategory breakdown: %+v", got.ByCategory)
			}
		})
	}
}

type failingStore struct {
	err error
}

func (f failingStore) Add(context.Context, domain.Transaction) (domain.Transaction, bool, error) {
	return domain.Transaction{}, false, f.err
}

func (f failingStore) List(context.Context) ([]domain.Transaction, error) {
	return nil, f.err
}

func (f failingStore) MonthlySummary(context.Context, string) (domain.MonthlySummary, error) {
	return domain.MonthlySummary{}, f.err
}

func TestHandlerStoreErrors(t *testing.T) {
	h := NewTxnHandler(failingStore{err: errors.New("store unavailable")})

	csvRec := httptest.NewRecorder()
	csvBody := "date,raw_description,amount_paise,type\n2026-11-05,SWIGGY,45000,DEBIT\n"
	h.IngestCSV(csvRec, httptest.NewRequest(http.MethodPost, "/transactions/csv", strings.NewReader(csvBody)))
	if csvRec.Code != http.StatusInternalServerError {
		t.Errorf("IngestCSV status = %d, want 500", csvRec.Code)
	}

	listRec := httptest.NewRecorder()
	h.ListTransactions(listRec, httptest.NewRequest(http.MethodGet, "/transactions", nil))
	if listRec.Code != http.StatusInternalServerError {
		t.Errorf("ListTransactions status = %d, want 500", listRec.Code)
	}

	sumRec := httptest.NewRecorder()
	h.MonthlySummary(sumRec, httptest.NewRequest(http.MethodGet, "/summary?month=2026-12", nil))
	if sumRec.Code != http.StatusInternalServerError {
		t.Errorf("MonthlySummary status = %d, want 500", sumRec.Code)
	}
}

func TestIngestRapidRepeatAnomaly(t *testing.T) {
	t.Run("JSON ingest flags third same-day debit spike", func(t *testing.T) {
		h := NewTxnHandler(store.NewMemoryStore())
		payloads := []string{
			`{"date":"2026-12-17T09:00:00Z","raw_description":"UPI/1/SWIGGY/swiggy@axisbank","amount_paise":150000,"type":"DEBIT"}`,
			`{"date":"2026-12-17T09:20:00Z","raw_description":"UPI/2/SWIGGY/swiggy@axisbank","amount_paise":180000,"type":"DEBIT"}`,
			`{"date":"2026-12-17T09:40:00Z","raw_description":"UPI/3/SWIGGY/swiggy@axisbank","amount_paise":200000,"type":"DEBIT"}`,
		}

		for i, body := range payloads {
			rec := httptest.NewRecorder()
			h.IngestTransaction(rec, httptest.NewRequest(http.MethodPost, "/transactions", strings.NewReader(body)))
			if rec.Code != http.StatusCreated {
				t.Fatalf("request %d failed with %d: %s", i+1, rec.Code, rec.Body.String())
			}

			var resp ingestResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode response %d: %v", i+1, err)
			}

			if i < 2 && resp.Transaction.IsAnomaly {
				t.Errorf("request %d should not be flagged as anomaly, got note=%q", i+1, resp.Transaction.AnomalyNote)
			}
			if i == 2 {
				if !resp.Transaction.IsAnomaly {
					t.Fatalf("request 3 should be flagged as rapid repeat anomaly")
				}
				if !strings.Contains(resp.Transaction.AnomalyNote, "rapid repeat debit") {
					t.Errorf("expected rapid repeat debit note, got %q", resp.Transaction.AnomalyNote)
				}
			}
		}
	})

	t.Run("CSV ingest flags rapid repeat debit spike within batch", func(t *testing.T) {
		h := NewTxnHandler(store.NewMemoryStore())
		csvBody := strings.Join([]string{
			"date,raw_description,amount_paise,type",
			"2026-12-17T12:00:00Z,UPI/10/ZOMATO/zomato@okicici,170000,DEBIT",
			"2026-12-17T12:15:00Z,UPI/11/ZOMATO/zomato@okicici,180000,DEBIT",
			"2026-12-17T12:30:00Z,UPI/12/ZOMATO/zomato@okicici,200000,DEBIT",
		}, "\n")

		rec := httptest.NewRecorder()
		h.IngestCSV(rec, httptest.NewRequest(http.MethodPost, "/transactions/csv", strings.NewReader(csvBody)))
		if rec.Code != http.StatusOK {
			t.Fatalf("IngestCSV failed with %d: %s", rec.Code, rec.Body.String())
		}

		var resp csvImportResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode CSV response: %v", err)
		}
		if len(resp.Transactions) != 3 {
			t.Fatalf("len(Transactions) = %d, want 3", len(resp.Transactions))
		}
		if resp.Transactions[0].IsAnomaly || resp.Transactions[1].IsAnomaly {
			t.Errorf("first two rows should not be anomalies: %+v, %+v", resp.Transactions[0], resp.Transactions[1])
		}
		if !resp.Transactions[2].IsAnomaly || !strings.Contains(resp.Transactions[2].AnomalyNote, "rapid repeat debit") {
			t.Errorf("third row should be flagged as rapid repeat debit, got %+v", resp.Transactions[2])
		}
	})
}
