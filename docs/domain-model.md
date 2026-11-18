# Domain model and invariants

## Units and arithmetic (no floats for money)
| Quantity | Representation |
|---|---|
| Money | integer **paise** (INR minor units) |
| Units held | integer **micro-units** (1 unit = 1,000,000) |
| Price | integer **1/10,000 INR per unit** (₹100 = 1,000,000) |
| Haircut / LTV | integer **basis points** |
`value = units × price / 10^8` (math/big to avoid overflow, floor rounding). IDs are UUIDs; currency is INR.

## Entities
Fields follow the specification; names in JSON are snake_case (see `backend/internal/shared/models.go`). Key relationships: Organisation 1—* User; Borrower 1—* CollateralPosition 1—* Pledge; Pledge *—1 CreditLine; CreditLine 1—* MarginEvent / Payment / Liquidation; PortabilityRequest → source CreditLine, creates a destination CreditLine.

Extra fields beyond the spec: `Pledge.consent_hash`, `CreditLine.pledge_ids/total_market_value/cure_deadline`, `Payment.idempotency_key/reject_reason/ledger_tx_id`, `MarginEvent.required_cure_amount`, `Asset.haircut_bps`.

## Formulas
- `adjusted_value = units × price × (1 − haircut)`
- `drawing_power = min(Σ adjusted_value, sanctioned_limit, regulatory_limit)`, `regulatory_limit = Σ market_value × reg_cap(asset class)`
- `available_credit = max(0, drawing_power − drawn)`
- **LTV = drawn ÷ total *market* value** of pledged collateral (basis for margin thresholds and cure maths). **Adjusted value is used only for drawing power.** Zero collateral with debt reports a capped LTV (1,000,000 bps); zero debt reports 0.
- Minimum liquidation value: `p ≥ (D − S·M)/(1 − S)` with D = drawn, M = market value, S = safe LTV (sale assumed at market and fully applied to the loan).

## Margin state machine
`HEALTHY → WATCH → MARGIN_CALL → LIQUIDATION`, thresholds (bps of LTV) configurable: watch 4600, call 5200, liquidation 6000, safe 4000, cure window 48 h. Hysteresis: from MARGIN_CALL/LIQUIDATION a line recovers only when LTV ≤ safe. An unexpired MARGIN_CALL escalates to LIQUIDATION when the cure deadline passes (evaluated on the next revaluation). In MARGIN_CALL/LIQUIDATION drawing power is capped at the drawn amount, so available credit is 0. A drawdown that would take LTV to the margin-call threshold is rejected.

## Invariants (enforced by ledger/chaincode; mock ledger mirrors them)
Pledge: attested holding required; units ≤ available (reserved by non-released pledges); consent hash required; custodian endorsement. Credit line: only the pledge's lender creates/activates; pledges must be endorsed, unlinked, same borrower/lender; needs positive collateral value. Drawdown: only the UPI issuer; ACTIVE line only; amount ≤ available; idempotent by key. Price: registered publisher, valid signature, positive, fresh, strictly increasing sequence, non-decreasing timestamp. Liquidation: needs MARGIN_CALL+, lender **and** custodian approval, instruction, custodian confirmation, then proceeds. Release: custodian only, no outstanding loan. Portability: source lender + destination lender + all custodians approve; completion is one atomic ledger transaction.

## Authoritative vs projection
| Authoritative on ledger | Projection in database |
|---|---|
| holdings, reserved units, pledge status/priority/consent hash, credit-line drawn/drawing power/margin state/cure deadline/status, price attestations, asset params, liquidation and transfer states | users, organisations, assets (latest price cache), positions (derived view), all entity copies for queries, payments (incl. UPI references), margin events, notifications, `ledger_transactions`, `audit_logs`, `idempotency_keys` |
The projection is updated from ledger results and may lag or be rebuilt; on conflict the ledger wins.
