package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Chebrolupavanapranavi/upi-reconciler/internal/domain"
	"github.com/Chebrolupavanapranavi/upi-reconciler/internal/engine"
)

func TestParseMonthBounds(t *testing.T) {
	tests := []struct {
		name      string
		month     string
		wantStart time.Time
		wantEnd   time.Time
		wantErr   bool
	}{
		{
			name:      "standard month",
			month:     "2026-11",
			wantStart: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
			wantEnd:   time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			name:      "december year rollover",
			month:     "2026-12",
			wantStart: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
			wantEnd:   time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			name:      "leap year february",
			month:     "2024-02",
			wantStart: time.Date(2024, 2, 1, 0, 0, 0, 0, time.UTC),
			wantEnd:   time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			name:    "invalid month number",
			month:   "2026-13",
			wantErr: true,
		},
		{
			name:    "empty month",
			month:   "",
			wantErr: true,
		},
		{
			name:    "malformed format",
			month:   "12-2026",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			start, end, err := parseMonthBounds(tc.month)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseMonthBounds(%q) expected error, got nil", tc.month)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseMonthBounds(%q) unexpected error: %v", tc.month, err)
			}
			if !start.Equal(tc.wantStart) || !end.Equal(tc.wantEnd) {
				t.Errorf("parseMonthBounds(%q) = (%v, %v), want (%v, %v)",
					tc.month, start, end, tc.wantStart, tc.wantEnd)
			}
		})
	}
}

func TestPostgresStore_ValidationBeforeDB(t *testing.T) {
	s := &PostgresStore{}

	if _, _, err := s.Add(context.Background(), domain.Transaction{}); err == nil {
		t.Errorf("expected error when fingerprint is empty")
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, _, err := s.Add(canceledCtx, domain.Transaction{Fingerprint: "fp-1"}); !errors.Is(err, context.Canceled) {
		t.Errorf("Add with canceled ctx = %v, want %v", err, context.Canceled)
	}
	if _, err := s.List(canceledCtx); !errors.Is(err, context.Canceled) {
		t.Errorf("List with canceled ctx = %v, want %v", err, context.Canceled)
	}
	if _, err := s.MonthlySummary(canceledCtx, "2026-12"); !errors.Is(err, context.Canceled) {
		t.Errorf("MonthlySummary with canceled ctx = %v, want %v", err, context.Canceled)
	}
	if _, err := s.MonthlySummary(context.Background(), "not-a-month"); err == nil {
		t.Errorf("expected error for invalid month format")
	}
}

func TestPostgresStore_Integration(t *testing.T) {
	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("skipping PostgreSQL integration test: TEST_DATABASE_URL is not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	s, err := NewPostgresStore(ctx, dbURL)
	if err != nil {
		t.Fatalf("NewPostgresStore: %v", err)
	}
	defer s.Close()

	migrationBytes, err := os.ReadFile(filepath.Join("..", "..", "migrations", "001_init.sql"))
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	if err := s.ApplyMigration(ctx, string(migrationBytes)); err != nil {
		t.Fatalf("ApplyMigration: %v", err)
	}
	if _, err := s.pool.Exec(ctx, "TRUNCATE TABLE transactions RESTART IDENTITY"); err != nil {
		t.Fatalf("truncate transactions: %v", err)
	}

	d1 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	d2 := time.Date(2026, 12, 10, 15, 30, 0, 0, time.UTC)
	d3 := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)

	t1 := domain.Transaction{
		Date:        d1,
		RawDesc:     "UPI/1001/SWIGGY/swiggy@axisbank",
		Merchant:    "Swiggy",
		AmountPaise: 45000,
		Type:        domain.TypeDebit,
		Category:    engine.Categorize("Swiggy", "UPI/1001/SWIGGY/swiggy@axisbank", domain.TypeDebit),
		Fingerprint: engine.Fingerprint(d1, 45000, domain.TypeDebit, "Swiggy"),
	}
	t2 := domain.Transaction{
		Date:        d2,
		RawDesc:     "UPI/1002/AMAZON/amazon@okicici",
		Merchant:    "Amazon",
		AmountPaise: 1500000,
		Type:        domain.TypeDebit,
		Category:    engine.Categorize("Amazon", "UPI/1002/AMAZON/amazon@okicici", domain.TypeDebit),
		Fingerprint: engine.Fingerprint(d2, 1500000, domain.TypeDebit, "Amazon"),
		IsAnomaly:   true,
		AnomalyNote: "high debit of 1500000 paise (>= 1000000 paise threshold)",
	}
	t3 := domain.Transaction{
		Date:        d3,
		RawDesc:     "NEFT SALARY DEC",
		Merchant:    "Deloitte",
		AmountPaise: 8500000,
		Type:        domain.TypeCredit,
		Category:    engine.Categorize("Deloitte", "NEFT SALARY DEC", domain.TypeCredit),
		Fingerprint: engine.Fingerprint(d3, 8500000, domain.TypeCredit, "Deloitte"),
	}

	stored1, inserted1, err := s.Add(ctx, t1)
	if err != nil || !inserted1 {
		t.Fatalf("first Add(t1) = (inserted=%v, err=%v), want (true, nil)", inserted1, err)
	}

	dup1, insertedDup, err := s.Add(ctx, t1)
	if err != nil || insertedDup {
		t.Fatalf("duplicate Add(t1) = (inserted=%v, err=%v), want (false, nil)", insertedDup, err)
	}
	if dup1.ID != stored1.ID {
		t.Errorf("duplicate ID = %q, want %q", dup1.ID, stored1.ID)
	}

	if _, inserted2, err := s.Add(ctx, t2); err != nil || !inserted2 {
		t.Fatalf("Add(t2) = (inserted=%v, err=%v), want (true, nil)", inserted2, err)
	}
	if _, inserted3, err := s.Add(ctx, t3); err != nil || !inserted3 {
		t.Fatalf("Add(t3) = (inserted=%v, err=%v), want (true, nil)", inserted3, err)
	}

	list, err := s.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("len(List) = %d, want 3", len(list))
	}

	summary, err := s.MonthlySummary(ctx, "2026-12")
	if err != nil {
		t.Fatalf("MonthlySummary: %v", err)
	}
	if summary.TotalDebitPaise != 1545000 {
		t.Errorf("TotalDebitPaise = %d, want 1545000", summary.TotalDebitPaise)
	}
	if summary.TotalCreditPaise != 8500000 {
		t.Errorf("TotalCreditPaise = %d, want 8500000", summary.TotalCreditPaise)
	}
	if summary.TransactionCount != 3 {
		t.Errorf("TransactionCount = %d, want 3", summary.TransactionCount)
	}
	if summary.AnomalyCount != 1 {
		t.Errorf("AnomalyCount = %d, want 1", summary.AnomalyCount)
	}
	if summary.ByCategory["Food & Dining"] != 45000 || summary.ByCategory["Shopping"] != 1500000 {
		t.Errorf("unexpected ByCategory: %+v", summary.ByCategory)
	}
}
