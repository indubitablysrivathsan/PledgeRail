// Money = paise (integer). Units = micro-units. Rates = basis points. Mirrors backend/internal/shared/models.go.
export type Role = "BORROWER" | "LENDER" | "CUSTODIAN" | "PRICE_PUBLISHER" | "UPI_ISSUER" | "ADMIN";
export type MarginState = "HEALTHY" | "WATCH" | "MARGIN_CALL" | "LIQUIDATION";
export interface User { id: string; name: string; email: string; role: Role; organisation_id: string }
export interface Asset { id: string; asset_id: string; asset_name: string; asset_class: string; latest_price: number; price_timestamp: string; haircut_bps: number }
export interface Position { id: string; asset_id: string; custodian_id: string; total_units: number; pledged_units: number; available_units: number; market_value: number; haircut: number; adjusted_value: number; encumbrance_status: string; lender_priority: number }
export interface Pledge { id: string; borrower_id: string; position_id: string; asset_id: string; lender_id: string; units: number; status: string; credit_line_id?: string; created_at: string }
export interface CreditLine { id: string; borrower_id: string; lender_id: string; pledge_ids: string[]; sanctioned_limit: number; drawn_amount: number; drawing_power: number; available_credit: number; total_market_value: number; current_ltv: number; margin_state: MarginState; cure_deadline?: string; status: string; created_at: string }
export interface Payment { id: string; credit_line_id: string; amount: number; recipient: string; note: string; upi_reference: string; status: string; reject_reason?: string; ledger_tx_id?: string; timestamp: string }
export interface MarginEvent { id: string; credit_line_id: string; previous_ltv: number; current_ltv: number; previous_drawing_power: number; current_drawing_power: number; previous_state: MarginState; margin_state: MarginState; required_cure_amount: number; cure_deadline?: string; event_timestamp: string; status: string }
export interface Liquidation { id: string; credit_line_id: string; units_to_sell: number; estimated_value: number; proceeds_amount: number; reason: string; lender_approval: boolean; custodian_approval: boolean; execution_status: string; created_at: string }
export interface Portability { id: string; source_credit_line_id: string; destination_lender_id: string; outstanding_amount: number; status: string; approvals: Record<string, boolean>; created_at: string }
export interface Org { id: string; name: string }
export interface Dashboard { total_collateral_value: number; total_pledged_value: number; active_credit_limit: number; drawn_amount: number; available_credit: number; current_ltv: number; margin_call_ltv_bps: number; margin_state: MarginState; recent_transactions: Payment[]; active_positions: Position[] }
export interface LenderDashboard { total_outstanding_exposure: number; total_collateral_value: number; aggregate_ltv: number; healthy_lines: number; watch_lines: number; margin_call_lines: number; liquidation_cases: number; asset_class_exposure: Record<string, number>; recent_events: MarginEvent[] }
export interface LenderExposure { borrower_id: string; borrower_name: string; outstanding: number; collateral_value: number; ltv: number; lines: number }
export interface LenderRiskRow { credit_line_id: string; current_ltv: number; margin_state: MarginState; price_drop_to_margin_call_bps: number }
export interface LenderRiskSummary { thresholds: { WatchBps: number; MarginCallBps: number; LiquidationBps: number; SafeBps: number; CureWindow: number }; rows: LenderRiskRow[]; lines_within_10pct_of_margin_call: number }
export type SupervisorKind = "credit-lines" | "margin-events" | "liquidations" | "portability-requests" | "payments" | "ledger-transactions";
export type SupervisorRecord = Record<string, unknown>;
