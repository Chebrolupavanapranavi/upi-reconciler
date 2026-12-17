package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Chebrolupavanapranavi/upi-reconciler/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Ensure PostgresStore implements Store at compile time.
var _ Store = (*PostgresStore)(nil)

// PostgresStore persists transactions in PostgreSQL using pgx/v5.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore creates a pgx connection pool and verifies connectivity with Ping.
func NewPostgresStore(ctx context.Context, databaseURL string) (*PostgresStore, error) {
	if strings.TrimSpace(databaseURL) == "" {
		return nil, fmt.Errorf("database URL is required")
	}

	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("create postgres pool: %w", err)
	}

	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}

	return &PostgresStore{pool: pool}, nil
}

// NewPostgresStoreFromPool wraps an existing pgxpool.Pool as a PostgresStore.
func NewPostgresStoreFromPool(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

// Close releases all pooled PostgreSQL connections.
func (s *PostgresStore) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}

// ApplyMigration executes a SQL schema migration script against the database.
func (s *PostgresStore) ApplyMigration(ctx context.Context, ddl string) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if _, err := s.pool.Exec(ctx, ddl); err != nil {
		return fmt.Errorf("apply migration: %w", err)
	}
	return nil
}

// Add inserts a transaction idempotently using ON CONFLICT (fingerprint) DO NOTHING.
// When a duplicate fingerprint already exists, it selects and returns the original row with inserted=false.
func (s *PostgresStore) Add(ctx context.Context, txn domain.Transaction) (domain.Transaction, bool, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return domain.Transaction{}, false, err
		}
	}
	if txn.Fingerprint == "" {
		return domain.Transaction{}, false, fmt.Errorf("transaction fingerprint is required")
	}

	const insertQuery = `
		INSERT INTO transactions (
			id, fingerprint, date, raw_desc, merchant,
			amount_paise, type, category, is_anomaly, anomaly_note
		) VALUES (
			COALESCE(NULLIF($1, ''), 'txn_' || lpad(nextval('transactions_id_seq')::text, 6, '0')),
			$2, $3, $4, $5, $6, $7, $8, $9, $10
		)
		ON CONFLICT (fingerprint) DO NOTHING
		RETURNING id, fingerprint, date, raw_desc, merchant, amount_paise, type, category, is_anomaly, anomaly_note
	`

	stored, err := scanTransaction(s.pool.QueryRow(
		ctx,
		insertQuery,
		txn.ID,
		txn.Fingerprint,
		txn.Date.UTC(),
		txn.RawDesc,
		txn.Merchant,
		txn.AmountPaise,
		string(txn.Type),
		txn.Category,
		txn.IsAnomaly,
		txn.AnomalyNote,
	))
	if err == nil {
		return stored, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.Transaction{}, false, fmt.Errorf("insert transaction: %w", err)
	}

	const selectExistingQuery = `
		SELECT id, fingerprint, date, raw_desc, merchant, amount_paise, type, category, is_anomaly, anomaly_note
		FROM transactions
		WHERE fingerprint = $1
	`

	existing, err := scanTransaction(s.pool.QueryRow(ctx, selectExistingQuery, txn.Fingerprint))
	if err != nil {
		return domain.Transaction{}, false, fmt.Errorf("select existing transaction by fingerprint: %w", err)
	}
	return existing, false, nil
}

// List returns all stored transactions in insertion order.
func (s *PostgresStore) List(ctx context.Context) ([]domain.Transaction, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	const listQuery = `
		SELECT id, fingerprint, date, raw_desc, merchant, amount_paise, type, category, is_anomaly, anomaly_note
		FROM transactions
		ORDER BY seq ASC
	`

	rows, err := s.pool.Query(ctx, listQuery)
	if err != nil {
		return nil, fmt.Errorf("list transactions: %w", err)
	}
	defer rows.Close()

	out := make([]domain.Transaction, 0)
	for rows.Next() {
		txn, err := scanTransaction(rows)
		if err != nil {
			return nil, fmt.Errorf("scan transaction: %w", err)
		}
		out = append(out, txn)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate transactions: %w", err)
	}
	return out, nil
}

// MonthlySummary calculates debit/credit totals, counts, and category breakdown in int64 paise for a "YYYY-MM" UTC month.
func (s *PostgresStore) MonthlySummary(ctx context.Context, month string) (domain.MonthlySummary, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return domain.MonthlySummary{}, err
		}
	}

	start, end, err := parseMonthBounds(month)
	if err != nil {
		return domain.MonthlySummary{}, err
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return domain.MonthlySummary{}, fmt.Errorf("begin summary tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	summary := domain.MonthlySummary{
		Month:      month,
		ByCategory: make(map[string]int64),
	}

	const totalsQuery = `
		SELECT
			COALESCE(SUM(CASE WHEN type = 'DEBIT' THEN amount_paise ELSE 0 END), 0)::BIGINT,
			COALESCE(SUM(CASE WHEN type = 'CREDIT' THEN amount_paise ELSE 0 END), 0)::BIGINT,
			COUNT(*)::INT,
			COALESCE(SUM(CASE WHEN is_anomaly THEN 1 ELSE 0 END), 0)::INT
		FROM transactions
		WHERE date >= $1 AND date < $2
	`

	if err := tx.QueryRow(ctx, totalsQuery, start, end).Scan(
		&summary.TotalDebitPaise,
		&summary.TotalCreditPaise,
		&summary.TransactionCount,
		&summary.AnomalyCount,
	); err != nil {
		return domain.MonthlySummary{}, fmt.Errorf("query monthly totals: %w", err)
	}

	const byCategoryQuery = `
		SELECT
			category,
			COALESCE(SUM(amount_paise), 0)::BIGINT
		FROM transactions
		WHERE date >= $1 AND date < $2 AND type = 'DEBIT'
		GROUP BY category
	`

	rows, err := tx.Query(ctx, byCategoryQuery, start, end)
	if err != nil {
		return domain.MonthlySummary{}, fmt.Errorf("query monthly category totals: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			category   string
			debitPaise int64
		)
		if err := rows.Scan(&category, &debitPaise); err != nil {
			return domain.MonthlySummary{}, fmt.Errorf("scan category total: %w", err)
		}
		summary.ByCategory[category] = debitPaise
	}
	if err := rows.Err(); err != nil {
		return domain.MonthlySummary{}, fmt.Errorf("iterate category totals: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.MonthlySummary{}, fmt.Errorf("commit summary tx: %w", err)
	}
	return summary, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanTransaction(row rowScanner) (domain.Transaction, error) {
	var (
		txn     domain.Transaction
		txnType string
	)
	if err := row.Scan(
		&txn.ID,
		&txn.Fingerprint,
		&txn.Date,
		&txn.RawDesc,
		&txn.Merchant,
		&txn.AmountPaise,
		&txnType,
		&txn.Category,
		&txn.IsAnomaly,
		&txn.AnomalyNote,
	); err != nil {
		return domain.Transaction{}, err
	}
	txn.Date = txn.Date.UTC()
	txn.Type = domain.TxnType(txnType)
	return txn, nil
}

func parseMonthBounds(month string) (time.Time, time.Time, error) {
	start, err := time.Parse("2006-01", strings.TrimSpace(month))
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("invalid month %q (expected YYYY-MM): %w", month, err)
	}
	start = start.UTC()
	return start, start.AddDate(0, 1, 0), nil
}
