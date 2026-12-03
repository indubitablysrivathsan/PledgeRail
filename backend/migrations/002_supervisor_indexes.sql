-- Support scoped, newest-first pages over JSONB supervisor projections.
CREATE INDEX IF NOT EXISTS idx_supervisor_lines_lender_created
    ON credit_lines ((data->>'lender_id'), created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_supervisor_margin_lender_created
    ON margin_events ((data->>'lender_id'), created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_supervisor_liquidations_lender_created
    ON liquidations ((data->>'lender_id'), created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_supervisor_portability_source_created
    ON portability_requests ((data->>'source_lender_id'), created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_supervisor_portability_dest_created
    ON portability_requests ((data->>'destination_lender_id'), created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_supervisor_payments_line_created
    ON payments ((data->>'credit_line_id'), created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_supervisor_transactions_entity_created
    ON ledger_transactions ((data->>'entity_type'), (data->>'entity_id'), created_at DESC, id DESC);
