package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Chebrolupavanapranavi/upi-reconciler/internal/domain"
	"github.com/Chebrolupavanapranavi/upi-reconciler/internal/engine"
)

func TestMemoryStore_DeduplicationAndSummary(t *testing.T) {
	ctx := context.Background()
	var s Store = NewMemoryStore()

	d1 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	d2 := time.Date(2026, 12, 10, 15, 30, 0, 0, time.UTC)

	t1 := domain.Transaction{
		Date:        d1,
		RawDesc:     "UPI/1001/SWIGGY/swiggy@axisbank",
		Merchant:    "Swiggy",
		AmountPaise: 45000, // ₹450.00
		Type:        domain.TypeDebit,
		Category:    engine.Categorize("Swiggy", "UPI/1001/SWIGGY/swiggy@axisbank", domain.TypeDebit),
		Fingerprint: engine.Fingerprint(d1, 45000, domain.TypeDebit, "Swiggy"),
	}

	// Duplicate of t1 (same date, amount, type, merchant)
	t1Dup := domain.Transaction{
		Date:        d1,
		RawDesc:     "UPI/1001/SWIGGY/swiggy@axisbank",
		Merchant:    "Swiggy",
		AmountPaise: 45000,
		Type:        domain.TypeDebit,
		Category:    t1.Category,
		Fingerprint: engine.Fingerprint(d1, 45000, domain.TypeDebit, "Swiggy"),
	}

	// Credit in same month
	t2 := domain.Transaction{
		Date:        d2,
		RawDesc:     "NEFT SALARY DEC",
		Merchant:    "Deloitte",
		AmountPaise: 8500000, // ₹85,000.00
		Type:        domain.TypeCredit,
		Category:    engine.Categorize("Deloitte", "NEFT SALARY DEC", domain.TypeCredit),
		Fingerprint: engine.Fingerprint(d2, 8500000, domain.TypeCredit, "Deloitte"),
	}

	stored1, inserted1, err := s.Add(ctx, t1)
	if err != nil || !inserted1 {
		t.Fatalf("expected t1 to insert cleanly, got inserted=%v err=%v", inserted1, err)
	}

	storedDup, insertedDup, err := s.Add(ctx, t1Dup)
	if err != nil {
		t.Fatalf("unexpected error on duplicate add: %v", err)
	}
	if insertedDup {
		t.Fatalf("expected duplicate to be skipped, but inserted=true")
	}
	if storedDup.ID != stored1.ID {
		t.Errorf("expected duplicate to return existing ID %q, got %q", stored1.ID, storedDup.ID)
	}

	if _, inserted2, err := s.Add(ctx, t2); err != nil || !inserted2 {
		t.Fatalf("expected t2 to insert cleanly, got inserted=%v err=%v", inserted2, err)
	}

	txns, err := s.List(ctx)
	if err != nil {
		t.Fatalf("unexpected error from List: %v", err)
	}
	if got := len(txns); got != 2 {
		t.Fatalf("expected 2 stored transactions, got %d", got)
	}

	sum, err := s.MonthlySummary(ctx, "2026-12")
	if err != nil {
		t.Fatalf("unexpected error from MonthlySummary: %v", err)
	}
	if sum.TotalDebitPaise != 45000 {
		t.Errorf("TotalDebitPaise = %d, want 45000", sum.TotalDebitPaise)
	}
	if sum.TotalCreditPaise != 8500000 {
		t.Errorf("TotalCreditPaise = %d, want 8500000", sum.TotalCreditPaise)
	}
	if sum.ByCategory["Food & Dining"] != 45000 {
		t.Errorf("ByCategory[Food & Dining] = %d, want 45000", sum.ByCategory["Food & Dining"])
	}
}

func TestMemoryStore_ContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	s := NewMemoryStore()

	if _, _, err := s.Add(ctx, domain.Transaction{Fingerprint: "fp-1"}); !errors.Is(err, context.Canceled) {
		t.Errorf("Add with canceled ctx = %v, want %v", err, context.Canceled)
	}
	if _, err := s.List(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("List with canceled ctx = %v, want %v", err, context.Canceled)
	}
	if _, err := s.MonthlySummary(ctx, "2026-12"); !errors.Is(err, context.Canceled) {
		t.Errorf("MonthlySummary with canceled ctx = %v, want %v", err, context.Canceled)
	}
}
