-- PledgeRail schema. Each entity table stores the application projection as JSONB
-- (`data`) keyed by UUID. The ledger is authoritative for collateral/financial state;
-- see docs/domain-model.md for authoritative-vs-projection fields.
-- Financial values inside `data` are integers (paise / micro-units / bps), never floats.
-- Targets YugabyteDB YSQL (PostgreSQL-compatible).

CREATE TABLE IF NOT EXISTS idempotency_keys (
    scope      TEXT NOT NULL,
    key        TEXT NOT NULL,
    ref        TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (scope, key)
);

CREATE TABLE IF NOT EXISTS users (
    id         UUID PRIMARY KEY,
    data       JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_users_created ON users (created_at);
CREATE TABLE IF NOT EXISTS organisations (
    id         UUID PRIMARY KEY,
    data       JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_organisations_created ON organisations (created_at);
CREATE TABLE IF NOT EXISTS assets (
    id         UUID PRIMARY KEY,
    data       JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_assets_created ON assets (created_at);
CREATE TABLE IF NOT EXISTS price_history (
    id         UUID PRIMARY KEY,
    data       JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_price_history_created ON price_history (created_at);
CREATE TABLE IF NOT EXISTS collateral_positions (
    id         UUID PRIMARY KEY,
    data       JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_collateral_positions_created ON collateral_positions (created_at);
CREATE TABLE IF NOT EXISTS pledges (
    id         UUID PRIMARY KEY,
    data       JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_pledges_created ON pledges (created_at);
CREATE TABLE IF NOT EXISTS credit_lines (
    id         UUID PRIMARY KEY,
    data       JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_credit_lines_created ON credit_lines (created_at);
CREATE TABLE IF NOT EXISTS payments (
    id         UUID PRIMARY KEY,
    data       JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_payments_created ON payments (created_at);
CREATE TABLE IF NOT EXISTS margin_events (
    id         UUID PRIMARY KEY,
    data       JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_margin_events_created ON margin_events (created_at);
CREATE TABLE IF NOT EXISTS liquidations (
    id         UUID PRIMARY KEY,
    data       JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_liquidations_created ON liquidations (created_at);
CREATE TABLE IF NOT EXISTS portability_requests (
    id         UUID PRIMARY KEY,
    data       JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_portability_requests_created ON portability_requests (created_at);
CREATE TABLE IF NOT EXISTS notifications (
    id         UUID PRIMARY KEY,
    data       JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_notifications_created ON notifications (created_at);
CREATE TABLE IF NOT EXISTS ledger_transactions (
    id         UUID PRIMARY KEY,
    data       JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_ledger_transactions_created ON ledger_transactions (created_at);
CREATE TABLE IF NOT EXISTS audit_logs (
    id         UUID PRIMARY KEY,
    data       JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_audit_logs_created ON audit_logs (created_at);
CREATE TABLE IF NOT EXISTS mock_ledger_state (
    id         UUID PRIMARY KEY,
    data       JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_mock_ledger_state_created ON mock_ledger_state (created_at);

-- Uniqueness and lookup indexes on projected fields (expression indexes over data).
CREATE UNIQUE INDEX IF NOT EXISTS uq_users_email ON users ((lower(data->>'email')));
CREATE UNIQUE INDEX IF NOT EXISTS uq_assets_asset_id ON assets ((data->>'asset_id'));
CREATE UNIQUE INDEX IF NOT EXISTS uq_payments_idem ON payments ((data->>'borrower_id'), (data->>'idempotency_key'));
CREATE UNIQUE INDEX IF NOT EXISTS uq_payments_upi_ref ON payments ((data->>'upi_reference'));
CREATE UNIQUE INDEX IF NOT EXISTS uq_price_asset_seq ON price_history ((data->>'asset_id'), ((data->>'sequence_number')::bigint));
CREATE INDEX IF NOT EXISTS idx_positions_borrower ON collateral_positions ((data->>'borrower_id'));
CREATE INDEX IF NOT EXISTS idx_pledges_position ON pledges ((data->>'position_id'));
CREATE INDEX IF NOT EXISTS idx_pledges_status ON pledges ((data->>'status'));
CREATE INDEX IF NOT EXISTS idx_lines_borrower ON credit_lines ((data->>'borrower_id'));
CREATE INDEX IF NOT EXISTS idx_lines_lender ON credit_lines ((data->>'lender_id'));
CREATE INDEX IF NOT EXISTS idx_margin_line ON margin_events ((data->>'credit_line_id'));
CREATE INDEX IF NOT EXISTS idx_audit_entity ON audit_logs ((data->>'entity_type'), (data->>'entity_id'));
CREATE INDEX IF NOT EXISTS idx_ledger_tx_entity ON ledger_transactions ((data->>'entity_id'));
