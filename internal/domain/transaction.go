package domain

import "time"

// TxnType distinguishes money flowing out (DEBIT) from money coming in (CREDIT).
type TxnType string

const (
	TypeDebit  TxnType = "DEBIT"
	TypeCredit TxnType = "CREDIT"
)

// Transaction represents a single cleaned and reconciled bank or UPI entry.
type Transaction struct {
	ID          string    `json:"id"`                     // Unique identifier for this record
	Fingerprint string    `json:"fingerprint"`            // Hash used to detect duplicate statement rows
	Date        time.Time `json:"date"`                   // Timestamp/date when the transaction occurred
	RawDesc     string    `json:"raw_description"`        // Original unprocessed description from the statement
	Merchant    string    `json:"merchant"`               // Normalized merchant or counterparty name
	AmountPaise int64     `json:"amount_paise"`           // Amount in paise (int64) to avoid float rounding bugs
	Type        TxnType   `json:"type"`                   // DEBIT or CREDIT
	Category    string    `json:"category"`               // Assigned spending/income category (e.g., Food, Travel)
	IsAnomaly   bool      `json:"is_anomaly"`             // True if flagged by anomaly rules (e.g., spike/duplicate)
	AnomalyNote string    `json:"anomaly_note,omitempty"` // Human-readable reason; omitted from JSON if empty
}

// MonthlySummary holds aggregated totals and category breakdowns for a single YYYY-MM month.
type MonthlySummary struct {
	Month            string           `json:"month"`              // Format: "YYYY-MM"
	TotalDebitPaise  int64            `json:"total_debit_paise"`  // Sum of all debits in paise
	TotalCreditPaise int64            `json:"total_credit_paise"` // Sum of all credits in paise
	TransactionCount int              `json:"transaction_count"`  // Total number of transactions in the month
	AnomalyCount     int              `json:"anomaly_count"`      // Number of transactions flagged as anomalies
	ByCategory       map[string]int64 `json:"by_category"`        // Debit spend (in paise) grouped by category
}
