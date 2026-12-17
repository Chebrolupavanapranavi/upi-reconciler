package engine

import (
	"strings"
	"testing"
	"time"

	"github.com/Chebrolupavanapranavi/upi-reconciler/internal/domain"
)

func TestNormalizeMerchant(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "known brand in UPI string",
			raw:  "UPI/412345678901/SWIGGY/swiggy@axisbank",
			want: "Swiggy",
		},
		{
			name: "known brand Uber",
			raw:  "UPI/998877665544/UBER INDIA/uber@okicici",
			want: "Uber",
		},
		{
			name: "unknown UPI fallback",
			raw:  "UPI/112233445566/CAFEBLOSSOM@okhdfcbank/Pay",
			want: "Cafeblossom",
		},
		{
			name: "empty description",
			raw:  "   ",
			want: "Unknown",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := NormalizeMerchant(tc.raw)
			if got != tc.want {
				t.Errorf("NormalizeMerchant(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestCategorize(t *testing.T) {
	tests := []struct {
		name     string
		merchant string
		raw      string
		txnType  domain.TxnType
		want     string
	}{
		{"food debit", "Swiggy", "UPI/123/SWIGGY", domain.TypeDebit, "Food & Dining"},
		{"transport debit", "Uber", "UPI/456/UBER", domain.TypeDebit, "Transport & Fuel"},
		{"salary credit", "Deloitte", "NEFT SALARY DEC", domain.TypeCredit, "Salary & Income"},
		{"refund credit", "Amazon", "AMAZON REFUND", domain.TypeCredit, "Refunds & Cashback"},
		{"generic transfer", "Ravi", "UPI/789/RAVI/ravi@ybl", domain.TypeDebit, "Transfers"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Categorize(tc.merchant, tc.raw, tc.txnType)
			if got != tc.want {
				t.Errorf("Categorize(%q, %q, %q) = %q, want %q", tc.merchant, tc.raw, tc.txnType, got, tc.want)
			}
		})
	}
}

func TestFingerprintDeterministic(t *testing.T) {
	date := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

	fp1 := Fingerprint(date, 25000, domain.TypeDebit, "Swiggy")
	fp2 := Fingerprint(date, 25000, domain.TypeDebit, " swiggy ")
	fp3 := Fingerprint(date, 26000, domain.TypeDebit, "Swiggy")

	if fp1 != fp2 {
		t.Errorf("expected same fingerprint for same txn regardless of spacing/case: %q vs %q", fp1, fp2)
	}
	if fp1 == fp3 {
		t.Errorf("expected different fingerprint for different amount")
	}
}

func TestDetectAnomaly(t *testing.T) {
	tests := []struct {
		name           string
		txnType        domain.TxnType
		amountPaise    int64
		thresholdPaise int64
		wantAnomaly    bool
	}{
		{
			name:           "debit below default threshold",
			txnType:        domain.TypeDebit,
			amountPaise:    DefaultHighDebitThresholdPaise - 1,
			thresholdPaise: DefaultHighDebitThresholdPaise,
			wantAnomaly:    false,
		},
		{
			name:           "debit exactly at default threshold",
			txnType:        domain.TypeDebit,
			amountPaise:    DefaultHighDebitThresholdPaise,
			thresholdPaise: DefaultHighDebitThresholdPaise,
			wantAnomaly:    true,
		},
		{
			name:           "debit above default threshold",
			txnType:        domain.TypeDebit,
			amountPaise:    DefaultHighDebitThresholdPaise + 500_000,
			thresholdPaise: DefaultHighDebitThresholdPaise,
			wantAnomaly:    true,
		},
		{
			name:           "debit with zero threshold uses default (at default)",
			txnType:        domain.TypeDebit,
			amountPaise:    DefaultHighDebitThresholdPaise,
			thresholdPaise: 0,
			wantAnomaly:    true,
		},
		{
			name:           "debit with negative threshold uses default (below default)",
			txnType:        domain.TypeDebit,
			amountPaise:    DefaultHighDebitThresholdPaise - 1,
			thresholdPaise: -100,
			wantAnomaly:    false,
		},
		{
			name:           "debit at custom threshold",
			txnType:        domain.TypeDebit,
			amountPaise:    500_000,
			thresholdPaise: 500_000,
			wantAnomaly:    true,
		},
		{
			name:           "debit below custom threshold",
			txnType:        domain.TypeDebit,
			amountPaise:    499_999,
			thresholdPaise: 500_000,
			wantAnomaly:    false,
		},
		{
			name:           "credit at default threshold is never flagged",
			txnType:        domain.TypeCredit,
			amountPaise:    DefaultHighDebitThresholdPaise,
			thresholdPaise: DefaultHighDebitThresholdPaise,
			wantAnomaly:    false,
		},
		{
			name:           "high-value credit above threshold is never flagged",
			txnType:        domain.TypeCredit,
			amountPaise:    50_000_000,
			thresholdPaise: DefaultHighDebitThresholdPaise,
			wantAnomaly:    false,
		},
		{
			name:           "credit above custom threshold is never flagged",
			txnType:        domain.TypeCredit,
			amountPaise:    1_000_000,
			thresholdPaise: 100_000,
			wantAnomaly:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotAnomaly, gotNote := DetectAnomaly(tc.txnType, tc.amountPaise, tc.thresholdPaise)
			if gotAnomaly != tc.wantAnomaly {
				t.Errorf("DetectAnomaly(%q, %d, %d) anomaly = %v, want %v (note=%q)",
					tc.txnType, tc.amountPaise, tc.thresholdPaise, gotAnomaly, tc.wantAnomaly, gotNote)
			}
			if tc.wantAnomaly && gotNote == "" {
				t.Errorf("DetectAnomaly(%q, %d, %d) returned anomaly=true with empty note",
					tc.txnType, tc.amountPaise, tc.thresholdPaise)
			}
			if !tc.wantAnomaly && gotNote != "" {
				t.Errorf("DetectAnomaly(%q, %d, %d) returned anomaly=false with non-empty note %q",
					tc.txnType, tc.amountPaise, tc.thresholdPaise, gotNote)
			}
		})
	}
}

func TestDetectTransactionAnomaly(t *testing.T) {
	day := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	cfg := DefaultAnomalyConfig()

	tests := []struct {
		name               string
		candidate          domain.Transaction
		existing           []domain.Transaction
		cfg                AnomalyConfig
		wantAnomaly        bool
		wantNoteSubstrings []string
	}{
		{
			name: "single high-value debit flagged",
			candidate: domain.Transaction{
				Date:        day,
				Merchant:    "Amazon",
				AmountPaise: DefaultHighDebitThresholdPaise,
				Type:        domain.TypeDebit,
				Fingerprint: "fp-high",
			},
			cfg:                cfg,
			wantAnomaly:        true,
			wantNoteSubstrings: []string{"high debit"},
		},
		{
			name: "rapid repeat debits same day with spend spike flagged",
			candidate: domain.Transaction{
				Date:        day.Add(4 * time.Hour),
				Merchant:    "Swiggy",
				AmountPaise: 200_000,
				Type:        domain.TypeDebit,
				Fingerprint: "fp-3",
			},
			existing: []domain.Transaction{
				{Date: day, Merchant: "Swiggy", AmountPaise: 150_000, Type: domain.TypeDebit, Fingerprint: "fp-1"},
				{Date: day.Add(2 * time.Hour), Merchant: "swiggy", AmountPaise: 150_000, Type: domain.TypeDebit, Fingerprint: "fp-2"},
			},
			cfg:                cfg,
			wantAnomaly:        true,
			wantNoteSubstrings: []string{"rapid repeat debit", "Swiggy", "3 debits", "500000 paise"},
		},
		{
			name: "rapid repeat debits across midnight within short window flagged",
			candidate: domain.Transaction{
				Date:        time.Date(2026, 12, 18, 0, 15, 0, 0, time.UTC),
				Merchant:    "Swiggy",
				AmountPaise: 200_000,
				Type:        domain.TypeDebit,
				Fingerprint: "fp-midnight-3",
			},
			existing: []domain.Transaction{
				{Date: time.Date(2026, 12, 17, 23, 30, 0, 0, time.UTC), Merchant: "Swiggy", AmountPaise: 200_000, Type: domain.TypeDebit, Fingerprint: "fp-midnight-1"},
				{Date: time.Date(2026, 12, 17, 23, 50, 0, 0, time.UTC), Merchant: "Swiggy", AmountPaise: 200_000, Type: domain.TypeDebit, Fingerprint: "fp-midnight-2"},
			},
			cfg:                cfg,
			wantAnomaly:        true,
			wantNoteSubstrings: []string{"rapid repeat debit", "3 debits", "600000 paise"},
		},
		{
			name: "same day repeat debits below total spend spike threshold not flagged",
			candidate: domain.Transaction{
				Date:        day.Add(30 * time.Minute),
				Merchant:    "Swiggy",
				AmountPaise: 50_000,
				Type:        domain.TypeDebit,
				Fingerprint: "fp-small-3",
			},
			existing: []domain.Transaction{
				{Date: day, Merchant: "Swiggy", AmountPaise: 50_000, Type: domain.TypeDebit, Fingerprint: "fp-small-1"},
				{Date: day.Add(15 * time.Minute), Merchant: "Swiggy", AmountPaise: 50_000, Type: domain.TypeDebit, Fingerprint: "fp-small-2"},
			},
			cfg:         cfg,
			wantAnomaly: false,
		},
		{
			name: "same day debits below min repeat count not flagged",
			candidate: domain.Transaction{
				Date:        day.Add(20 * time.Minute),
				Merchant:    "Swiggy",
				AmountPaise: 300_000,
				Type:        domain.TypeDebit,
				Fingerprint: "fp-two-2",
			},
			existing: []domain.Transaction{
				{Date: day, Merchant: "Swiggy", AmountPaise: 300_000, Type: domain.TypeDebit, Fingerprint: "fp-two-1"},
			},
			cfg:         cfg,
			wantAnomaly: false,
		},
		{
			name: "same merchant debits on different days outside window not flagged",
			candidate: domain.Transaction{
				Date:        day,
				Merchant:    "Swiggy",
				AmountPaise: 250_000,
				Type:        domain.TypeDebit,
				Fingerprint: "fp-days-3",
			},
			existing: []domain.Transaction{
				{Date: day.AddDate(0, 0, -2), Merchant: "Swiggy", AmountPaise: 250_000, Type: domain.TypeDebit, Fingerprint: "fp-days-1"},
				{Date: day.AddDate(0, 0, -1), Merchant: "Swiggy", AmountPaise: 250_000, Type: domain.TypeDebit, Fingerprint: "fp-days-2"},
			},
			cfg:         cfg,
			wantAnomaly: false,
		},
		{
			name: "same day debits to different merchants not flagged",
			candidate: domain.Transaction{
				Date:        day.Add(10 * time.Minute),
				Merchant:    "Swiggy",
				AmountPaise: 250_000,
				Type:        domain.TypeDebit,
				Fingerprint: "fp-merch-3",
			},
			existing: []domain.Transaction{
				{Date: day, Merchant: "Zomato", AmountPaise: 250_000, Type: domain.TypeDebit, Fingerprint: "fp-merch-1"},
				{Date: day.Add(5 * time.Minute), Merchant: "Uber", AmountPaise: 250_000, Type: domain.TypeDebit, Fingerprint: "fp-merch-2"},
			},
			cfg:         cfg,
			wantAnomaly: false,
		},
		{
			name: "both high debit and rapid repeat combined in note",
			candidate: domain.Transaction{
				Date:        day.Add(20 * time.Minute),
				Merchant:    "Amazon",
				AmountPaise: 1_200_000,
				Type:        domain.TypeDebit,
				Fingerprint: "fp-both-3",
			},
			existing: []domain.Transaction{
				{Date: day, Merchant: "Amazon", AmountPaise: 100_000, Type: domain.TypeDebit, Fingerprint: "fp-both-1"},
				{Date: day.Add(10 * time.Minute), Merchant: "Amazon", AmountPaise: 100_000, Type: domain.TypeDebit, Fingerprint: "fp-both-2"},
			},
			cfg:                cfg,
			wantAnomaly:        true,
			wantNoteSubstrings: []string{"high debit", "rapid repeat debit"},
		},
		{
			name: "duplicate fingerprint in existing does not inflate repeat count",
			candidate: domain.Transaction{
				Date:        day.Add(10 * time.Minute),
				Merchant:    "Swiggy",
				AmountPaise: 300_000,
				Type:        domain.TypeDebit,
				Fingerprint: "fp-dup",
			},
			existing: []domain.Transaction{
				{Date: day, Merchant: "Swiggy", AmountPaise: 300_000, Type: domain.TypeDebit, Fingerprint: "fp-other"},
				{Date: day.Add(10 * time.Minute), Merchant: "Swiggy", AmountPaise: 300_000, Type: domain.TypeDebit, Fingerprint: "fp-dup"},
			},
			cfg:         cfg,
			wantAnomaly: false,
		},
		{
			name: "repeat high-value credits are never flagged",
			candidate: domain.Transaction{
				Date:        day.Add(20 * time.Minute),
				Merchant:    "Deloitte",
				AmountPaise: 5_000_000,
				Type:        domain.TypeCredit,
				Fingerprint: "fp-cred-3",
			},
			existing: []domain.Transaction{
				{Date: day, Merchant: "Deloitte", AmountPaise: 5_000_000, Type: domain.TypeCredit, Fingerprint: "fp-cred-1"},
				{Date: day.Add(10 * time.Minute), Merchant: "Deloitte", AmountPaise: 5_000_000, Type: domain.TypeCredit, Fingerprint: "fp-cred-2"},
			},
			cfg:         cfg,
			wantAnomaly: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotAnomaly, gotNote := DetectTransactionAnomaly(tc.candidate, tc.existing, tc.cfg)
			if gotAnomaly != tc.wantAnomaly {
				t.Fatalf("DetectTransactionAnomaly() = (%v, %q), want anomaly=%v", gotAnomaly, gotNote, tc.wantAnomaly)
			}
			if !tc.wantAnomaly && gotNote != "" {
				t.Errorf("expected empty note when anomaly=false, got %q", gotNote)
			}
			for _, sub := range tc.wantNoteSubstrings {
				if !strings.Contains(gotNote, sub) {
					t.Errorf("anomaly note %q missing expected substring %q", gotNote, sub)
				}
			}
		})
	}
}
