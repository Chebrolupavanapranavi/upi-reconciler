package store

import (
	"context"

	"github.com/Chebrolupavanapranavi/upi-reconciler/internal/domain"
)

// Store defines the persistence contract for reconciled transactions.
type Store interface {
	Add(ctx context.Context, txn domain.Transaction) (domain.Transaction, bool, error)
	List(ctx context.Context) ([]domain.Transaction, error)
	MonthlySummary(ctx context.Context, month string) (domain.MonthlySummary, error)
}
