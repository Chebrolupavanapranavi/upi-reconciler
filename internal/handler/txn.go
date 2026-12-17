package handler

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Chebrolupavanapranavi/upi-reconciler/internal/domain"
	"github.com/Chebrolupavanapranavi/upi-reconciler/internal/engine"
	"github.com/Chebrolupavanapranavi/upi-reconciler/internal/store"
)

type TxnHandler struct {
	store store.Store
}

func NewTxnHandler(s store.Store) *TxnHandler {
	return &TxnHandler{store: s}
}

type ingestRequest struct {
	Date        string         `json:"date"`            // RFC3339 or "YYYY-MM-DD"
	RawDesc     string         `json:"raw_description"` // Raw statement/UPI line item
	AmountPaise int64          `json:"amount_paise"`    // Positive integer in paise (e.g., 45000 = ₹450)
	Type        domain.TxnType `json:"type"`            // "DEBIT" or "CREDIT"
}

type ingestResponse struct {
	Inserted    bool               `json:"inserted"`
	Transaction domain.Transaction `json:"transaction"`
}

type csvImportResponse struct {
	TotalRows      int                  `json:"total_rows"`
	InsertedCount  int                  `json:"inserted_count"`
	DuplicateCount int                  `json:"duplicate_count"`
	Transactions   []domain.Transaction `json:"transactions"`
}

func (h *TxnHandler) Health(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *TxnHandler) IngestTransaction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	defer r.Body.Close()

	var req ingestRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid JSON body", http.StatusBadRequest)
		return
	}

	if req.AmountPaise <= 0 {
		http.Error(w, "amount_paise must be greater than 0", http.StatusBadRequest)
		return
	}
	if req.Type != domain.TypeDebit && req.Type != domain.TypeCredit {
		http.Error(w, "type must be DEBIT or CREDIT", http.StatusBadRequest)
		return
	}

	parsedDate, err := parseTxnDate(req.Date)
	if err != nil {
		http.Error(w, "invalid date; use YYYY-MM-DD or RFC3339", http.StatusBadRequest)
		return
	}

	existing, err := h.store.List(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	rawDesc := strings.TrimSpace(req.RawDesc)
	merchant := engine.NormalizeMerchant(rawDesc)
	category := engine.Categorize(merchant, rawDesc, req.Type)
	fp := engine.Fingerprint(parsedDate, req.AmountPaise, req.Type, merchant)

	txn := domain.Transaction{
		Date:        parsedDate,
		RawDesc:     rawDesc,
		Merchant:    merchant,
		AmountPaise: req.AmountPaise,
		Type:        req.Type,
		Category:    category,
		Fingerprint: fp,
	}
	txn.IsAnomaly, txn.AnomalyNote = engine.DetectTransactionAnomaly(txn, existing, engine.DefaultAnomalyConfig())

	stored, inserted, err := h.store.Add(r.Context(), txn)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	status := http.StatusCreated
	if !inserted {
		status = http.StatusOK
	}

	writeJSON(w, status, ingestResponse{
		Inserted:    inserted,
		Transaction: stored,
	})
}

func (h *TxnHandler) IngestCSV(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	defer r.Body.Close()

	reader := csv.NewReader(r.Body)
	reader.FieldsPerRecord = 4
	reader.TrimLeadingSpace = true

	records, err := reader.ReadAll()
	if err != nil {
		http.Error(w, "invalid CSV format: "+err.Error(), http.StatusBadRequest)
		return
	}
	if len(records) <= 1 {
		http.Error(w, "CSV must include a header and at least one transaction row", http.StatusBadRequest)
		return
	}

	existing, err := h.store.List(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	var (
		insertedCount  int
		duplicateCount int
		results        []domain.Transaction
	)

	// Skip header row at index 0
	for i, row := range records[1:] {
		rowNum := i + 2
		parsedDate, err := parseTxnDate(row[0])
		if err != nil {
			http.Error(w, "invalid date at row "+strconv.Itoa(rowNum), http.StatusBadRequest)
			return
		}

		amountPaise, err := strconv.ParseInt(strings.TrimSpace(row[2]), 10, 64)
		if err != nil || amountPaise <= 0 {
			http.Error(w, "invalid amount_paise at row "+strconv.Itoa(rowNum), http.StatusBadRequest)
			return
		}

		txnType := domain.TxnType(strings.ToUpper(strings.TrimSpace(row[3])))
		if txnType != domain.TypeDebit && txnType != domain.TypeCredit {
			http.Error(w, "invalid type at row "+strconv.Itoa(rowNum), http.StatusBadRequest)
			return
		}

		rawDesc := strings.TrimSpace(row[1])
		merchant := engine.NormalizeMerchant(rawDesc)
		category := engine.Categorize(merchant, rawDesc, txnType)
		fp := engine.Fingerprint(parsedDate, amountPaise, txnType, merchant)

		txn := domain.Transaction{
			Date:        parsedDate,
			RawDesc:     rawDesc,
			Merchant:    merchant,
			AmountPaise: amountPaise,
			Type:        txnType,
			Category:    category,
			Fingerprint: fp,
		}
		txn.IsAnomaly, txn.AnomalyNote = engine.DetectTransactionAnomaly(txn, existing, engine.DefaultAnomalyConfig())

		stored, inserted, err := h.store.Add(r.Context(), txn)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		if inserted {
			insertedCount++
			existing = append(existing, stored)
		} else {
			duplicateCount++
		}
		results = append(results, stored)
	}

	writeJSON(w, http.StatusOK, csvImportResponse{
		TotalRows:      len(records) - 1,
		InsertedCount:  insertedCount,
		DuplicateCount: duplicateCount,
		Transactions:   results,
	})
}

func (h *TxnHandler) ListTransactions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	txns, err := h.store.List(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"count":        len(txns),
		"transactions": txns,
	})
}

func (h *TxnHandler) MonthlySummary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	month := strings.TrimSpace(r.URL.Query().Get("month"))
	if month == "" {
		month = time.Now().UTC().Format("2006-01")
	}

	summary, err := h.store.MonthlySummary(r.Context(), month)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func parseTxnDate(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC(), nil
	}
	return time.Parse("2006-01-02", raw)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
