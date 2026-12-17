package store

import (
	"context"
	"fmt"
	"sync"

	"github.com/Chebrolupavanapranavi/upi-reconciler/internal/domain"
)

// Ensure MemoryStore implements Store at compile time.
var _ Store = (*MemoryStore)(nil)

// MemoryStore holds transactions in memory and deduplicates by Fingerprint.
type MemoryStore struct {
	mu      sync.RWMutex
	byID    map[string]domain.Transaction
	seenFP  map[string]string // fingerprint -> existing transaction ID
	order   []string          // transaction IDs in insertion order
	nextSeq int
}

// NewMemoryStore creates an empty, thread-safe in-memory transaction store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		byID:   make(map[string]domain.Transaction),
		seenFP: make(map[string]string),
	}
}

// Add inserts a transaction if its Fingerprint hasn't been seen yet.
// Returns (storedTxn, inserted, nil). If already present, inserted is false.
func (s *MemoryStore) Add(ctx context.Context, txn domain.Transaction) (domain.Transaction, bool, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return domain.Transaction{}, false, err
		}
	}
	if txn.Fingerprint == "" {
		return domain.Transaction{}, false, fmt.Errorf("transaction fingerprint is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if existingID, exists := s.seenFP[txn.Fingerprint]; exists {
		return s.byID[existingID], false, nil
	}

	if txn.ID == "" {
		s.nextSeq++
		txn.ID = fmt.Sprintf("txn_%06d", s.nextSeq)
	}

	s.byID[txn.ID] = txn
	s.seenFP[txn.Fingerprint] = txn.ID
	s.order = append(s.order, txn.ID)
	return txn, true, nil
}

// List returns all stored transactions in insertion order.
func (s *MemoryStore) List(ctx context.Context) ([]domain.Transaction, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]domain.Transaction, 0, len(s.order))
	for _, id := range s.order {
		if t, ok := s.byID[id]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}

// MonthlySummary calculates totals and debit spend by category for a given "YYYY-MM" month.
func (s *MemoryStore) MonthlySummary(ctx context.Context, month string) (domain.MonthlySummary, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return domain.MonthlySummary{}, err
		}
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	summary := domain.MonthlySummary{
		Month:      month,
		ByCategory: make(map[string]int64),
	}

	for _, t := range s.byID {
		if t.Date.UTC().Format("2006-01") != month {
			continue
		}
		summary.TransactionCount++
		if t.IsAnomaly {
			summary.AnomalyCount++
		}
		switch t.Type {
		case domain.TypeDebit:
			summary.TotalDebitPaise += t.AmountPaise
			summary.ByCategory[t.Category] += t.AmountPaise
		case domain.TypeCredit:
			summary.TotalCreditPaise += t.AmountPaise
		}
	}

	return summary, nil
}
