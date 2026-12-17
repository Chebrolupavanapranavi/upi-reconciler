-- 001_init.sql: Initial schema for UPI Reconciler transactions.

CREATE SEQUENCE IF NOT EXISTS transactions_id_seq;

CREATE TABLE IF NOT EXISTS transactions (
    seq          BIGSERIAL   NOT NULL,
    id           TEXT        PRIMARY KEY DEFAULT ('txn_' || lpad(nextval('transactions_id_seq')::text, 6, '0')),
    fingerprint  TEXT        NOT NULL,
    date         TIMESTAMPTZ NOT NULL,
    raw_desc     TEXT        NOT NULL,
    merchant     TEXT        NOT NULL,
    amount_paise BIGINT      NOT NULL CHECK (amount_paise > 0),
    type         TEXT        NOT NULL CHECK (type IN ('DEBIT', 'CREDIT')),
    category     TEXT        NOT NULL,
    is_anomaly   BOOLEAN     NOT NULL DEFAULT FALSE,
    anomaly_note TEXT        NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_transactions_fingerprint UNIQUE (fingerprint)
);

CREATE INDEX IF NOT EXISTS idx_transactions_date ON transactions (date);
CREATE INDEX IF NOT EXISTS idx_transactions_date_fingerprint ON transactions (date, fingerprint);
