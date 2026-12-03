# PledgeRail: technical reference

PledgeRail turns pledged securities (mutual fund units, listed shares, government bonds, fixed
deposits, gold) into a UPI credit line. The custodian, the lender, the UPI issuer and an
authorised price publisher share one permissioned ledger (DRUNIX, NPCI's re-engineered
Hyperledger Fabric). The rules that matter (what may be pledged, how much may be lent, when a line
goes into margin call, who must approve a sale) are smart contracts that every organisation's peer
executes and endorses.

This document describes how the system is built: components, data model, arithmetic, the
contracts and their state layout, the DRUNIX integration, APIs, the risk engine, security,
deployment and testing. The README covers quick start and the demo walkthrough.

**Contents**

1. [System overview](#1-system-overview)
2. [Repository layout](#2-repository-layout)
3. [Domain model and arithmetic](#3-domain-model-and-arithmetic)
4. [End-to-end flows](#4-end-to-end-flows)
5. [The ledger layer in the backend](#5-the-ledger-layer-in-the-backend)
6. [Chaincode](#6-chaincode)
7. [DRUNIX network](#7-drunix-network)
8. [Backend service](#8-backend-service)
9. [HTTP API](#9-http-api)
10. [Risk engine](#10-risk-engine)
11. [Frontend](#11-frontend)
12. [Security model and trust boundaries](#12-security-model-and-trust-boundaries)
13. [Deployment](#13-deployment)
14. [Testing and verification](#14-testing-and-verification)
15. [Performance](#15-performance)
16. [Limitations and roadmap](#16-limitations-and-roadmap)
17. [Glossary](#17-glossary)

---

## 1. System overview

### Participants

| Participant | Owns / does | Ledger role |
|---|---|---|
| Borrower | owns the securities; pledges them; pays with UPI | none (acts through the platform with consent) |
| Custodian | holds the securities; attests holdings; endorses and releases pledges; executes sales | `CUSTODIAN` |
| Lender | sanctions, activates and freezes credit lines; approves liquidations and transfers | `LENDER` |
| UPI issuer | records each UPI debit against a line | `UPI_ISSUER` |
| Price publisher | signs and publishes asset prices | `PRICE_PUBLISHER` |
| Platform operator | runs the network and the app; creates pledges with borrower consent, records repayments, revalues lines, applies liquidation proceeds | `NETWORK_OPERATOR` |

### Components

```mermaid
flowchart LR
  subgraph Browser
    FE[React + TypeScript SPA<br/>one console per role]
  end
  FE -- "REST + JWT (same origin /api)" --> NG[nginx]
  NG --> API
  subgraph API[Go backend: modular monolith]
    H[HTTP handlers<br/>RBAC, request IDs, CORS] --> SVC[services: collateral, creditline,<br/>payments, margin, liquidation, portability, views]
    SVC --> REPO[repository]
    SVC --> LI[ledger.Ledger interface]
    SVC --> RC[riskclient]
  end
  REPO --> PG[(PostgreSQL / YugabyteDB YSQL<br/>projection, audit, idempotency)]
  SVC -. cache only .-> KDB[(KeyDB)]
  LI --> MOCK[MockLedgerAdapter<br/>in-process]
  LI --> DX[DrunixLedger<br/>Fabric Gateway client]
  DX -- "gRPC + TLS: endorse, submit, CommitStatus" --> NET
  subgraph NET[DRUNIX network]
    LP1[Org1 Lite Peer] & LP2[Org2 Lite Peer] --> ORD[Raft orderer]
    ORD --> CP1[Org1 committing peer] & CP2[Org2 committing peer]
    CC[[PledgeRail chaincode<br/>6 contracts + private data]]
  end
  RC -- "POST /api/v1/prices (service key)" --> RE
  subgraph RE[Python FastAPI risk engine]
    PS[price store + SQLite repository] --> MON[monitoring + analytics + haircut]
    REP[replay / stress] --> MON
    MON --> PUB[event publisher + durable outbox]
  end
  PUB -- "POST /api/v1/margin/revalue (service key)" --> H
  MON -- "GET /api/v1/margin/exposures (service key)" --> H
```

Four codebases, deployed separately:

| Codebase | Language / stack | Role |
|---|---|---|
| `frontend/` | React 18, TypeScript, Vite 6, Tailwind 3, React Router 6, TanStack Query 5 | role consoles; never decides anything financial |
| `backend/` | Go 1.24, stdlib `net/http`, `database/sql` + `lib/pq`, `fabric-gateway` v1.10 | authentication, authorisation, orchestration, projection, the ledger boundary |
| `risk-engine/` | Python 3.12+ (3.14 in deployment), FastAPI, NumPy, pandas | price analytics, haircut recommendations, exposure monitoring, replay; requests revaluations, never mutates state |
| `chaincode/` | Go, `fabric-contract-api-go` v1.2 | the six contracts; independently validates every invariant |

### Guarantees the design is built around

1. **The ledger is authoritative** for holdings, reservations, pledges, credit-line balances,
   drawing power, margin state, cure deadlines, prices, asset parameters, liquidations and
   transfers. The database is a projection for fast reads; when they differ, the ledger wins.
2. **Every payment is checked at the moment of payment** against drawing power recomputed from the
   latest attested price (the chaincode revalues inside `RecordDrawdown`).
3. **No floating point for money.** Integers throughout, with big-integer intermediate products.
4. **Every state change is idempotent** (payment keys, drawdown references, deterministic event IDs).
5. **Multi-party actions need every party.** Liquidation needs lender and custodian; portability
   needs both lenders and every custodian; pledge changes need the custodian's organisation to
   endorse (state-based endorsement).
6. **Privacy on a shared ledger.** Borrower identity, sanctioned limits and drawdown history live
   in private data collections; the shared state holds salted hashes.

---

## 2. Repository layout

```
backend/
  cmd/api/main.go                 api [serve|migrate|seed]
  internal/
    auth/                         JWT (HS256), PBKDF2 password hashes, caller → ledger identity
    borrower/ collateral/ creditline/ payments/ margin/ liquidation/ portability/ views/
    ledger/                       Ledger interface, MockLedgerAdapter, DrunixLedger
    middleware/                   request IDs, CORS, RBAC, error envelope, service-key auth
    notifications/                notifications, audit log, ledger-transaction records
    repository/                   Postgres + in-memory backends, KeyDB cache, idempotency claims
    riskclient/                   pushes accepted prices to the risk engine
    server/                       routes, bootstrap (adapter selection), seed, ledger routes
    shared/                       models, errors, fixed-point finance
  migrations/                     001_init.sql, 002_supervisor_indexes.sql (embedded)
  tests/                          API, ledger and seed tests
chaincode/
  main.go stub.go                 Fabric contract wrapper, access.Stub over the Fabric context
  access/                         roles, private-data split, state-based endorsement, MemStub
  contracts/{pledge,creditline,priceoracle,margin,liquidation,portability}/
  models/                         ledger types, fixed-point maths, Valuate
  collections_config.json         private data collections
  tests/                          contract tests on MemStub
  tools/signprice/                ed25519 price signing for the demo script
risk-engine/
  app/{analytics,api,config,event_publisher,models,monitoring,pricing,providers,replay,risk}/
  data/                           real market history + crash windows (CSV)
  scripts/build_price_history.py  builds data/ from source market CSVs
  tests/
frontend/src/{app,components,features,hooks,lib,types}/
network/demo/                     priya-on-drunix.sh, commit-confirm Gateway helper, evidence/
bench/                            drawdown.sh benchmark, results/
deploy/homeserver/                install.sh (two instances), unit + nginx templates, DRUNIX notes
docs/                             this file, architecture, domain model, API, ledger integration, DRUNIX docs
```

---

## 3. Domain model and arithmetic

### 3.1 Units

| Quantity | Representation | Example |
|---|---|---|
| Money | integer **paise** | ₹1,81,000 = `18100000` |
| Holdings | integer **micro-units** (1 unit = 1,000,000) | 4,000 units = `4000000000` |
| Price | integer **1/10,000 INR per unit** | ₹100 = `1000000` |
| Rates (haircut, LTV, thresholds) | integer **basis points** | 52% = `5200` |
| Time | UTC, RFC 3339; prices truncated to microseconds so they round-trip exactly across Go, Python and JSON |

`market_value (paise) = units × price / 10^8`, computed with `math/big` (Go) and kept identical in
`backend/internal/shared/finance.go` and `chaincode/models/models.go`. Division floors; the minimum
liquidation value and the units for a value use ceiling division so a sale is never short.

### 3.2 Entities

```mermaid
erDiagram
  ORGANISATION ||--o{ USER : employs
  BORROWER ||--o{ COLLATERAL_POSITION : holds
  COLLATERAL_POSITION ||--o{ PLEDGE : "is pledged by"
  CREDIT_LINE ||--o{ PLEDGE : "is backed by"
  CREDIT_LINE ||--o{ PAYMENT : "is drawn by"
  CREDIT_LINE ||--o{ MARGIN_EVENT : records
  CREDIT_LINE ||--o{ LIQUIDATION : "may need"
  CREDIT_LINE ||--o{ PORTABILITY_REQUEST : "may move by"
  ASSET ||--o{ COLLATERAL_POSITION : "is held as"
  ASSET ||--o{ PRICE_ATTESTATION : "is priced by"
```

Projection tables (PostgreSQL, JSONB `data` keyed by UUID with created/updated timestamps):
`users, organisations, assets, price_history, collateral_positions, pledges, credit_lines,
payments, margin_events, liquidations, portability_requests, notifications, ledger_transactions,
audit_logs, idempotency_keys, mock_ledger_state`.

### 3.3 Valuation

For a credit line with pledges *i* (only `ENDORSED` pledges count):

```
MV_i      = units_i × price_i / 10^8                       market value
ADJ_i     = MV_i × (10000 − haircut_i) / 10000            haircut value
REG_i     = MV_i × regcap_i / 10000                        regulatory cap

total_mv        = Σ MV_i
drawing_power   = min( Σ ADJ_i , sanctioned_limit , Σ REG_i )
available       = max(0, drawing_power − drawn)
LTV (bps)       = drawn × 10000 / total_mv                 (0 if nothing drawn; capped at 1,000,000 bps if no collateral)
```

LTV is measured on **market** value and drives the margin rules; the haircut value is used **only**
for drawing power. In `MARGIN_CALL` and `LIQUIDATION`, drawing power is capped at `drawn`, so
available credit is 0. A drawdown is also refused if it would take LTV to the margin-call
threshold.

**Fail closed on stale prices** (chaincode): if any pledged asset's price is missing or older than
24 hours, drawing power is capped at `drawn` (no new spending), but staleness alone never moves a
line into margin call or liquidation.

Seeded asset parameters and the prototype regulatory caps:

| Asset | Class | Haircut | Regulatory cap (of market value) |
|---|---|---|---|
| MF-DEMO-EQ | mutual fund | 20% | 50% |
| EQ-ACME | equity | 25% | 50% |
| BD-GSEC-34 | bond | 10% | 70% |
| FD-BANKA-01 | fixed deposit | 5% | 90% |
| GOLD-1G | gold | 15% | 75% |

Unknown assets default to a 20% haircut and a 50% cap in the chaincode.

### 3.4 Margin state machine

```mermaid
stateDiagram-v2
  [*] --> HEALTHY
  HEALTHY --> WATCH: LTV ≥ 46%
  WATCH --> HEALTHY: LTV < 46%
  HEALTHY --> MARGIN_CALL: LTV ≥ 52%
  WATCH --> MARGIN_CALL: LTV ≥ 52%
  MARGIN_CALL --> LIQUIDATION: LTV ≥ 60%, or cure deadline passed
  HEALTHY --> LIQUIDATION: LTV ≥ 60%
  WATCH --> LIQUIDATION: LTV ≥ 60%
  MARGIN_CALL --> HEALTHY: LTV ≤ 40% (safe)
  LIQUIDATION --> HEALTHY: LTV ≤ 40% (after proceeds)
```

| Parameter | Default | Env |
|---|---|---|
| Watch | 4600 bps | `MARGIN_WATCH_BPS` |
| Margin call | 5200 bps | `MARGIN_CALL_BPS` |
| Liquidation | 6000 bps | `MARGIN_LIQUIDATION_BPS` |
| Safe (recovery) | 4000 bps | `MARGIN_SAFE_BPS` |
| Cure window | 48 h | `CURE_WINDOW_HOURS` |

Hysteresis: once in `MARGIN_CALL` or `LIQUIDATION`, a line recovers only when LTV ≤ safe, so it
does not flap on small moves. The cure deadline is set on entry to `MARGIN_CALL` and an expired,
uncured call escalates to `LIQUIDATION` at the next revaluation.

**Cure amount** (smallest repayment restoring the safe LTV): `max(0, D − S·M)`.
**Minimum liquidation value** (sale at market, fully applied to the loan): `p ≥ (D·10000 − S·M) / (10000 − S)`;
the units to sell are `ceil(p × 10^8 / price)`, capped at the pledged units. The contract refuses
any liquidation proposal larger than that.

### 3.5 Worked example (the seeded borrower, Asha)

| Step | Collateral (4,000 units) | Drawing power | Drawn | Available | LTV | State |
|---|---|---|---|---|---|---|
| Fund at ₹100 | ₹4,00,000 | min(₹3,20,000, ₹2,00,000, ₹2,00,000) = ₹2,00,000 | ₹1,81,000 | ₹19,000 | 45.25% | HEALTHY |
| Fund at ₹91 | ₹3,64,000 | min(₹2,91,200, ₹2,00,000, **₹1,82,000**) = ₹1,82,000 | ₹1,81,000 | ₹1,000 | 49.73% | WATCH |
| ₹30,000 payment | | | | | | refused: exceeds drawing power |
| ₹500 payment | | | ₹1,81,500 | ₹500 | 49.86% | WATCH |
| Fund at ₹80 | ₹3,20,000 | capped at drawn | ₹1,81,500 | ₹0 | 56.72% | MARGIN_CALL |
| Cure | | | repay ₹53,500 = 1,81,500 − 0.40 × 3,20,000 | | 40.00% | HEALTHY |

---

## 4. End-to-end flows

### 4.1 Pledge to credit line

```mermaid
sequenceDiagram
  actor B as Borrower
  participant API as Backend
  participant L as Ledger (chaincode)
  actor C as Custodian
  actor LN as Lender
  Note over L: AttestHolding (custodian) at onboarding
  B->>API: POST /pledges/preview, POST /pledges (consent)
  API->>L: CreatePledge (as NETWORK_OPERATOR, consent hash)
  L-->>L: reserve units in the holding (MVCC); set SBE: custodian must endorse the pledge key
  C->>API: POST /pledges/{id}/custodian-approve
  API->>L: ApprovePledge (as the holding custodian) → ENDORSED
  LN->>API: POST /credit-lines {borrower, pledge_ids, sanctioned_limit}
  API->>L: CreateCreditLine (as LENDER) → PENDING, pledges linked, valued
  LN->>API: POST /credit-lines/{id}/activate
  API->>L: ActivateCreditLine → ACTIVE (requires positive collateral value and drawing power)
```

### 4.2 UPI payment

```mermaid
sequenceDiagram
  actor B as Borrower
  participant API as Backend (payments)
  participant L as Ledger
  B->>API: POST /payments {line, recipient, amount, idempotency_key}
  API->>API: claim (scope, key) in idempotency_keys; a replay returns the original payment
  API->>L: RecordDrawdown(line, key, amount) as UPI_ISSUER
  L-->>L: revalue at latest prices → refuse if in MARGIN_CALL+, amount > available,<br/>or post-draw LTV ≥ margin-call threshold; replayed key = no-op
  alt committed
    L-->>API: updated line (+ tx id, block, VALID on DRUNIX)
    API-->>B: SETTLED, ledger_tx_id
  else refused at endorsement
    L-->>API: chaincode error
    API-->>B: REJECTED, reason from the ledger
  end
```

### 4.3 Price update and revaluation

1. The publisher posts a price (`POST /api/v1/prices`). The backend fills sequence and timestamp,
   signs it (prototype: the server signs for the publisher) and submits `SubmitPrice` to the
   ledger, which checks publisher role, signature, positivity, freshness (≤ 24 h old, ≤ 5 min in the
   future), strictly increasing sequence and non-decreasing timestamp.
2. On commit the backend pushes the price to the risk engine. If the risk engine is not configured
   or unreachable and `AUTO_REVALUE_ON_PRICE=true`, the backend revalues affected lines itself.
3. The risk engine validates the tick again, stores it, computes volatility, drawdown and a
   recommended haircut, finds the affected lines (`GET /api/v1/margin/exposures`) and posts a
   revalue request with a deterministic `event_id`.
4. The backend authenticates the service key, deduplicates by `event_id`, checks the event matches
   the latest **attested** price, clamps the recommended haircut to the per-class maximum, writes
   asset parameters (`SetAssetParams`), then `RevalueCreditLine` for each affected line.
5. Each result is projected; a change of margin state or drawing power writes a margin event and
   notifications; entering `LIQUIDATION` creates a liquidation proposal. The HTTP acknowledgement
   lists per-line transaction status: an HTTP 200 alone is not proof of commit.

Independently of step 2–5, every `RecordDrawdown` revalues the line inside the transaction, so a
single price transaction effectively re-limits every line that holds the asset.

### 4.4 Cure

Two methods (`POST /api/v1/margin/{line}/cure`): `REPAY` (→ `RecordRepayment`, as operator) or
`ADD_COLLATERAL` (→ `LinkPledge` of an endorsed, unlinked pledge for the same borrower and lender,
then revaluation in the same transaction). The open margin event closes as `CURED` when the state
drops below `MARGIN_CALL`.

### 4.5 Partial liquidation

`InitiateLiquidation` (lender or operator; line must be ≥ `MARGIN_CALL`; units ≤ the minimum sale)
→ `ApproveLiquidation` by the line's lender **and** by the holding custodian (separate
transactions; the record carries an SBE policy requiring both organisations) → `RecordInstruction`
(lender) → `ConfirmCustodianExecution(proceeds)` (custodian; the sale happens off-ledger) →
`ApplyLiquidationProceeds` (operator): reduce `drawn` by min(proceeds, drawn), reduce pledged and
held units, release the pledge if fully sold, revalue. The chaincode never sells anything; it
records an attested outcome.

### 4.6 Portability

`InitiateTransfer` (operator; line `ACTIVE`, not in margin call, destination lender different)
builds the approval set {source lender, destination lender, every custodian of the line's
pledges} and sets an SBE policy over the transfer record for all of them → each party
`ApproveTransfer` → `CompleteTransfer(newLineID)` creates the destination line with the same
pledges and the outstanding balance, repoints the pledges, and closes the source line, all in one
transaction, failing if the destination's drawing power cannot cover the balance.

---

## 5. The ledger layer in the backend

### 5.1 Interface

`backend/internal/ledger/types.go` defines `Ledger` as the union of:

| Group | Methods |
|---|---|
| Pledge | `AttestHolding`, `CreatePledge`, `ApprovePledge`, `ReleasePledge`, `CheckAvailableUnits` |
| Credit line | `CreateCreditLine`, `ActivateCreditLine`, `RecordDrawdown`, `RecordRepayment`, `FreezeCreditLine`, `LinkPledge` |
| Price | `SubmitPrice`, `SetAssetParams`, `GetLatestPrice`, `GetPriceHistory` |
| Margin | `RevalueCreditLine` |
| Liquidation | `InitiateLiquidation`, `ApproveLiquidation`, `RecordInstruction`, `ConfirmCustodianExecution`, `ApplyLiquidationProceeds` |
| Portability | `InitiateTransfer`, `ApproveTransfer`, `CompleteTransfer`, `CancelTransfer` |
| Query | `GetPledge`, `GetCreditLine` |

Every mutation takes a `Caller{OrgID, OrgType}` and returns a `TxResult{tx_id, status, operation,
message, timestamp, network, block_number, validation_code}`. `status` ∈ `SUBMITTED`, `ENDORSED`,
`COMMITTED`, `FAILED`. Every result, including failures, is written to `ledger_transactions`.

The adapter is chosen by `LEDGER_ADAPTER_MODE` in `server.Build`.

### 5.2 `MockLedgerAdapter` (`mock`)

In-process, deterministic (`mocktx-00000001…`), enforcing the same invariants as the chaincode.
State is a JSON snapshot persisted to `mock_ledger_state` after every change, so restarts keep it.
No consensus, no endorsement, no privacy; HMAC price signatures. Used by the
`pledgerail-drunix.abhijith-sriram.in` deployment and by the test suites.

### 5.3 `DrunixLedger` (`drunix`)

`backend/internal/ledger/drunix.go`. Each write is a chaincode transaction on DRUNIX.

**Connections.** One Fabric Gateway client per organisation, connected to that organisation's Lite
Peer (`DRUNIX_ORG1_PEER`, `DRUNIX_ORG2_PEER`; default `localhost:7051`, `localhost:9051`) with TLS
(server-name override `peer0.orgN.example.com`) and the `User1@orgN` identity from
`DRUNIX_TEST_NETWORK/organizations`. A second plain gRPC connection per organisation goes to its
committing peer (`localhost:7061`, `localhost:9061`) for chain-height queries.

**Identity mapping.** The chaincode identifies the caller by MSP ID. Application organisation types
map to the two founding organisations:

| Application organisation type | DRUNIX identity |
|---|---|
| CUSTODIAN, PRICE_PUBLISHER, NETWORK_OPERATOR | Org1MSP |
| LENDER, UPI_ISSUER | Org2MSP |

Organisation IDs inside chaincode records (`CustodianOrg`, `LenderOrg`, price `Source`) are the
MSP IDs; the read model keeps the application's UUIDs.

**Transaction lifecycle** (`submit`):

1. `NewProposal(fn, args, WithEndorsingOrganizations(Org1MSP, Org2MSP))`: both organisations
   execute and sign; this satisfies the chaincode-level policy and every state-based policy the
   contracts set.
2. `Endorse()`. A chaincode error here is a **business rejection**: the transaction is never
   submitted and has no block.
3. `Submit()` to the orderer.
4. `commit.Status()`: Gateway **CommitStatus** on the submitting organisation's Lite Peer, which
   forwards to its committing peer (`CORE_PEER_COMMITTINGPEER_FORWARDCOMMITSTATUSREQUESTS_ENABLED`).
   DRUNIX Lite Peers do not deliver `DeliverFiltered` commit events, so event-based waiting cannot
   be used.
5. **Cross-organisation wait.** CommitStatus proves the commit on one organisation's committing
   peer. The next transaction is endorsed by both organisations, so the adapter also waits for
   CommitStatus on the other organisation's gateway. Without this, an endorsement immediately after
   a commit can read the old state (observed as `not found: pledge_pub:…` when a custodian approved
   a pledge created one transaction earlier).
6. Success only if the validation code is `VALID`. `MVCC_READ_CONFLICT` and
   `PHANTOM_READ_CONFLICT` map to HTTP 409; any other code to 502.

**Error mapping.** Chaincode errors arrive in Gateway error details as
`chaincode response 500, <kind>: <message>`:

| Chaincode error | HTTP | Code |
|---|---|---|
| `unauthorized: …` | 403 | `FORBIDDEN` |
| `not found: …` | 404 | `NOT_FOUND` |
| `conflict: …` | 409 | `CONFLICT` |
| `invalid: …` and others | 422 | `UNPROCESSABLE` |
| connection, timeout, submit failure | 503 | `LEDGER_UNAVAILABLE` |
| committed but not VALID | 502 / 409 | `LEDGER_INVALID` / `CONFLICT` |

**Read model.** A `MockLedgerAdapter` (snapshot under its own ID, so a mock-mode database is never
mistaken for chain state) is kept in step. After a commit, the same operation is applied to it; if
it disagrees with the chain it is logged, because the chain has already decided. Functions that
return the updated credit line (`ActivateCreditLine`, `RecordDrawdown`, `RecordRepayment`,
`FreezeCreditLine`, `LinkPledge`, `RevalueCreditLine`, `ApplyLiquidationProceeds`,
`CompleteTransfer`) have the chain's valuation (sanctioned, drawn, drawing power, available, total
MV, LTV, margin, status, cure deadline, pledges, drawdowns) copied into the read model
(`SyncLine`); `CreateCreditLine` reads the line back with `GetCreditLine`. Reads
(`GetCreditLine`, `GetPledge`, `CheckAvailableUnits`, prices) are served from the read model.

**Prices.** The application's attestation is converted to the chaincode's form
(`Source = Org1MSP`) and signed with ed25519 over
`AssetID|Price|Timestamp(RFC3339Nano, UTC)|Sequence|Source` using `DRUNIX_PUBLISHER_SEED`.
`Bootstrap` (on `serve` and `seed`) submits `InitLedger` with the founding organisations
(accepting "already bootstrapped") and `RegisterPublisher(Org1MSP, publicKey)`.

**Price heartbeat.** `PRICE_HEARTBEAT_MINUTES` re-attests, as the publisher, any asset price older
than the interval (checked at start and every 10 minutes), because the chaincode fails closed on
prices older than 24 hours.

**Proof endpoints** (section 9): network status with chain height, the transaction list, a live
CommitStatus proof for any transaction ID, and the chaincode's own view of a credit line.

**Limitation.** With two organisations every lender is Org2MSP, so `InitiateTransfer` between two
lenders is refused with a clear 409 rather than sent (the chaincode would reject it as "destination
lender different"). A third organisation on the channel removes this.

---

## 6. Chaincode

### 6.1 Structure

`main.go` exposes every contract function on one Fabric contract (`PledgeRail`), so clients call
plain names (`RecordDrawdown`, not `creditline:RecordDrawdown`). Arguments are JSON strings or
scalars; results are JSON. The contracts are written against `access.Stub` (get/put state and
private data, range scans, state-validation parameters, transaction time, caller MSP), implemented
by `fabricStub` over the Fabric context and by `MemStub` in tests. Transaction time
(`GetTxTimestamp`) is the only clock, so every endorser computes identical results.

### 6.2 Functions

| Function | Caller (role and identity checks) | Effect |
|---|---|---|
| `InitLedger(orgsJSON)` | anyone, once; one founding org must be `NETWORK_OPERATOR` | registers founding organisations |
| `RegisterOrg(orgJSON)` | `NETWORK_OPERATOR` | adds or changes an organisation |
| `RegisterPublisher(org, pubKeyB64)` | `NETWORK_OPERATOR` | stores a 32-byte ed25519 key |
| `SetAssetParams(json)` | `NETWORK_OPERATOR` | haircut (0–9999 bps) and regulatory cap (1–10000 bps) |
| `SubmitPrice(json)` | `PRICE_PUBLISHER`, `Source` = caller | signature, positivity, freshness, sequence and timestamp order; writes latest and history |
| `GetLatestPrice(asset)` | any member | latest attestation |
| `AttestHolding(json)` | `CUSTODIAN` = holding's custodian | creates or updates a holding; total ≥ reserved |
| `CreatePledge(json)` | `NETWORK_OPERATOR` | requires attested holding of that borrower, units ≤ free units, consent hash, a `LENDER` organisation; reserves units; SBE on the pledge key for the custodian |
| `ApprovePledge(id)` | `CUSTODIAN` = holding's custodian | `PENDING` → `ENDORSED` |
| `ReleasePledge(id)` | `CUSTODIAN` = holding's custodian | refused while the linked line has a balance; frees units; unlinks |
| `GetPledge(id)` | operator, UPI issuer, the pledge's lender or custodian | hydrated pledge (public + private) |
| `CheckAvailableUnits(position)` | collection members | total − reserved |
| `CreateCreditLine(json)` | `LENDER` = the line's lender | pledges must be the borrower's, `ENDORSED`, unlinked, in favour of this lender; links them; `PENDING` |
| `ActivateCreditLine(id)` | the line's lender | `PENDING` → `ACTIVE` if collateral value and drawing power are positive |
| `FreezeCreditLine(id)` | the line's lender | `ACTIVE` → `FROZEN` |
| `GetCreditLine(id)` | operator, UPI issuer, the line's lender | hydrated line, valued at current prices |
| `RecordDrawdown(line, upiRef, amount)` | `UPI_ISSUER` | idempotent by reference; revalue; refuse in margin call, above available, or reaching the margin-call LTV |
| `RecordRepayment(line, amount)` | `NETWORK_OPERATOR` | 0 < amount ≤ drawn; revalue |
| `LinkPledge(line, pledge)` | `NETWORK_OPERATOR` | add-collateral cure: endorsed, unlinked, same borrower and lender; revalue |
| `RevalueCreditLine(line)` | operator or lender | revalue and advance the margin state machine |
| `TriggerMarginCall(line)` / `CureMarginCall(line)` | operator or lender | revalue; succeed only if the state warrants it |
| `GetMarginState(line)` | readers of the line | current state, valued now |
| `InitiateLiquidation(json)` | the line's lender or operator | line ≥ `MARGIN_CALL`; units ≤ minimum sale; SBE for lender and custodian |
| `ApproveLiquidation(id)` | the line's lender or the holding custodian | sets that party's approval; both → `APPROVED` |
| `RecordInstruction(id)` | the line's lender | `APPROVED` → `INSTRUCTED` |
| `ConfirmCustodianExecution(id, proceeds)` | the holding custodian | `INSTRUCTED` → `CONFIRMED` with proceeds |
| `ApplyLiquidationProceeds(id)` | `NETWORK_OPERATOR` | apply proceeds, reduce units, release if fully sold, revalue → `SETTLED` |
| `InitiateTransfer(json)` | `NETWORK_OPERATOR` | approval set and SBE over the transfer record |
| `ApproveTransfer(id)` | a required approver | all approved → `APPROVED` |
| `CompleteTransfer(id, newLine)` | `NETWORK_OPERATOR` | atomic move of pledges and balance; source `CLOSED` |
| `CancelTransfer(id)` | a required approver | `CANCELLED` |
| `GetLedgerInfo()` | any member | registered organisations, bootstrap flag, caller (health check) |

Errors are wrapped sentinels (`unauthorized`, `not found`, `invalid`, `conflict`), which is what the
backend's error mapping keys on.

### 6.3 World-state layout

| Key | Where | Value |
|---|---|---|
| `org:<msp>` | public | `{id, type}`; type is a comma-separated role list |
| `meta:bootstrapped` | public | bootstrap flag |
| `pubkey:<org>` | public | publisher ed25519 public key |
| `params:<asset>` | public | haircut and regulatory cap |
| `price:<asset>` | public | latest price attestation |
| `pricehist:<asset>:<seq, 20 digits>` | public | price history (range-scannable) |
| `holding_pub:<position>` | public | asset, custodian, total and reserved units, `owner_hash` |
| `holding_priv:<position>` | `pdc_holdings` | borrower ID, salt |
| `pledge_pub:<id>` | public | position, asset, custodian, lender, units, priority, status, consent hash, line, `details_hash` |
| `pledge_priv:<id>` | `pdc_loans` | borrower ID, salt |
| `pledgeb:<borrower>:<pledge>` | `pdc_loans` | per-borrower pledge index |
| `line_pub:<id>` | public | lender, pledges, drawn, drawing power, available, total MV, LTV, margin, status, cure deadline, `terms_hash` |
| `line_priv:<id>` | `pdc_loans` | borrower ID, sanctioned limit, drawdowns by UPI reference, salt |
| `liq:<id>` | public | liquidation record (SBE: lender + custodian) |
| `transfer:<id>` | public | transfer record (SBE: every approver) |

### 6.4 Private data

`collections_config.json` defines `pdc_holdings` and `pdc_loans`, both with policy
`OR('Org1MSP.member','Org2MSP.member')`, `requiredPeerCount 1`, `maxPeerCount 2`,
`memberOnlyRead` and `memberOnlyWrite`, `blockToLive 0` (kept). Every holding, pledge and line is
split by `access/state.go`:

- the public record carries no borrower identity, no sanctioned limit and no drawdown history;
- the private record carries them plus a salt;
- the public record carries `owner_hash = SHA-256(borrower | salt)` (pledges and holdings) or
  `terms_hash = SHA-256(borrower | sanctioned | salt)` (lines); every read re-hydrates both halves
  and fails with `conflict` if the hash does not match;
- the salt is `SHA-256(id | tx timestamp)`, so every endorsing peer derives the same salt and writes
  identical state (a random salt would make endorsements differ), and it is kept across updates
  for the same borrower.

### 6.5 State-based endorsement

`access/sbe.go` sets key-level policies with `statebased.NewStateEP` (`RoleTypePeer`):

| Key | Required endorsers |
|---|---|
| `pledge_pub:<id>` | the holding custodian's organisation |
| `liq:<id>` | the line's lender and the holding custodian |
| `transfer:<id>` | source lender, destination lender, every custodian |

So "the custodian must agree" is enforced by validation on every peer, not only by contract code.

### 6.6 Concurrency

Double encumbrance is prevented by reading and writing the holding inside `CreatePledge`: two
concurrent pledges against the same position read the same version, and the second fails MVCC
validation at commit (or is refused at endorsement if the first has committed). The seed's
concurrent-pledge scenario (eight simultaneous pledges of 60% of one FD) yields exactly one
accepted. Because Fabric's `GetState` does not return a transaction's own writes,
`ApplyLiquidationProceeds` and `LinkPledge` value the line through `models.OverlayReader`, which
serves the in-flight pledge.

---

## 7. DRUNIX network

### 7.1 Topology (test network, npci/drunix `8090e0ce`)

| Container | Role | Published port (127.0.0.1) |
|---|---|---|
| `orderer.example.com` | Raft orderer (`BLOCKCUTTIME=2s`, `MAXBATCHSIZE=5000`) | 7050, admin 7053, ops 9443 |
| `lp1.org1` / `lp1.org2` | Lite Peers: endorsement and Gateway; no block storage | 7051 / 9051 |
| `cp.org1` / `cp.org2` | committing peers: validation and block storage | 7061 / 9061 |
| `vs1.org1` / `vs1.org2` | VSCC validation servers | 7071 / 9071 |
| `yugabyte-org1` / `yugabyte-org2` | state database (`CORE_LEDGER_STATE_STATEDATABASE=sqldb`) | 5433 / 5123 |
| `hlf_keydb_org1msp` / `hlf_keydb_org2msp` | KeyDB transient store for private data | 6479 / 6389 |
| `dev-peer0.orgN-<cc>` | chaincode containers built on `npcioss/drunix-ccenv:1.0`, run on `drunix-baseos:1.0` | none |

Channel `mychannel`. Organisations Org1MSP and Org2MSP (cryptogen material). Chaincode lifecycle
through `./network.sh deployCC` with `-cccg` for the collections.

| Chaincode | Source | Purpose |
|---|---|---|
| `pledgerail2` | `main` at `90b7095` | Priya evidence run with private data |
| `pledgerail-live` | `feat/drunix-live-ledger` (adds `LinkPledge`, `GetLedgerInfo`) | the DRUNIX-backed website |
| `pledgerail-test`, `pledgerail-t2` | same branch | throwaway integration tests |

### 7.2 Findings

- **Commit tracking.** Lite Peers do not deliver `DeliverFiltered` commit events (`peer ... --waitForEvent`
  times out), even when the committing peers have committed. Gateway `CommitStatus`, forwarded by
  the Lite Peer to its committing peer, works and is what both the demo helper
  (`network/demo/commit-confirm`) and the backend adapter use.
- **Cross-organisation visibility.** A commit confirmed on one organisation's committing peer is
  not yet visible to the other organisation's endorsements; wait for both (section 5.3).
- **Chain height.** Lite Peers report height 1 for `qscc GetChainInfo`. A Gateway evaluate sent to
  a committing peer is also answered at height 1. A signed proposal sent straight to the committing
  peer's endorser service (what `peer channel getinfo` does) returns the real height; the adapter
  does that.
- **Chaincode images.** Go chaincode is built by the peers with `npcioss/drunix-ccenv:1.0` and runs
  on `npcioss/drunix-baseos:1.0`; both must be present (they are on Docker Hub).

### 7.3 Evidence: the Priya demo on `pledgerail2`

`network/demo/priya-on-drunix.sh` (Gateway submit + CommitStatus for every write; expected
business rejections distinguished from infrastructure failures). Run on 2026-12-03 against the
latest chaincode with private data: exit status 0, 15 transactions `VALID(0)` in blocks 6–20,
submit-to-commit ≈ 2.07–2.11 s each; the double pledge, the ₹30,000 over-limit payment and the
payment in `MARGIN_CALL` refused at endorsement by both organisations' peers. Final state: drawn
₹1,30,500, available ₹39,500, LTV 38.38%, `HEALTHY`. Log:
`network/demo/evidence/priya-pledgerail2-20261203-163941+0000.log` (records PledgeRail and DRUNIX
commits).

### 7.4 Benchmark

`bench/drawdown.sh`: 200 sequential `RecordDrawdown` transactions of 1 paise each on one active line,
each confirmed `VALID` by CommitStatus before the next. Recorded on an i5-5200U, 4 threads, 15.5
GiB, Docker 26.1.3:

| Measure | Result |
|---|---:|
| Successful VALID commits | 200 / 200 |
| Mean submit → commit | 2,069.380 ms |
| Median | 2,061.131 ms |
| p95 | 2,080.197 ms |
| Min / max | 2,052.094 / 2,468.932 ms |
| Duration | 535.629 s |
| Throughput (sequential) | 0.373 tx/s |

The 2-second orderer block cut dominates the latency. The workload is deliberately sequential and
single-line; it measures end-to-end confirmed commits, not chaincode execution time or parallel
capacity. Details and raw CSV: `docs/DRUNIX_BENCHMARK.md`, `bench/results/`.

---

## 8. Backend service

### 8.1 Process

`api serve | migrate | seed`. `migrate` applies the embedded SQL files in order, recording them in
`schema_migrations`. `seed` loads deterministic demo data (organisations, users, assets, holdings,
pledges, lines, payments, prices and seven scenarios) only into an empty database; it uses the
`Ledger` interface, so on DRUNIX each step is a real transaction (about 100, ~2 minutes).
`serve` handles `SIGTERM` with a 15-second graceful shutdown.

### 8.2 Request pipeline

`middleware.Chain`: request ID (accepts `X-Request-ID` or generates one; echoed), CORS allow-list
(`CORS_ORIGINS`; `GET, POST, OPTIONS`), JSON error envelope `{"error": {code, message}, request_id}`,
and per-route RBAC (`route(pattern, roles, handler)`) that resolves the JWT to an actor
(user, role, organisation). Request bodies are limited to 1 MiB and decoded strictly (unknown
fields are rejected). Responses use
`{"data": …, "meta": …, "request_id": …}`; list endpoints paginate by creation time.

### 8.3 Authentication and authorisation

- Passwords: PBKDF2-HMAC-SHA256, 210,000 iterations, 16-byte salt, stored as
  `pbkdf2-sha256$<iter>$<salt>$<key>`.
- Sessions: JWT HS256 (stdlib implementation), 8-hour lifetime, secret ≥ 16 characters required at
  start-up.
- Roles: `BORROWER, LENDER, CUSTODIAN, PRICE_PUBLISHER, UPI_ISSUER, ADMIN`. Institutional users map to
  their organisation's ledger identity (`auth.CallerFor`); borrower actions that touch the ledger
  are performed as the platform (`NETWORK_OPERATOR`) with the borrower's consent hash.
- Service-to-service: one shared secret (`RISK_ENGINE_SECRET`), compared in constant time on both
  sides. The backend calls the risk engine with `X-Service-Key`; the risk engine calls the backend
  with `X-Risk-Engine-Key`.

### 8.4 Consistency and idempotency

- A process-local mutex (`Store.Mu`) serialises read-modify-write sequences in one API instance.
  Cross-instance safety (double pledge) relies on the ledger.
- `idempotency_keys(scope, key)` is claimed atomically before a payment; a replay with the same
  request returns the original payment, a replay with a different request is a 409.
- Revalue events are deduplicated by `event_id`.
- Every significant action writes `audit_logs` (actor, action, entity, ledger tx, before/after) and
  `ledger_transactions` (tx ID, operation, status, network, block, validation code).

### 8.5 Storage

`STORE_MODE=postgres` (YugabyteDB YSQL or PostgreSQL; the homeserver uses PostgreSQL 18) or
`memory` (tests, quick local runs). KeyDB (`KEYDB_URL`) is an optional cache for price history
behind a tiny RESP client that degrades to a cache miss on any error.

### 8.6 Configuration

| Variable | Default | Purpose |
|---|---|---|
| `BACKEND_PORT` | 8080 | listen port |
| `STORE_MODE`, `DATABASE_URL` | memory, — | projection store |
| `JWT_SECRET` | required | token signing |
| `CORS_ORIGINS` | `http://localhost:5173` | allowed origins |
| `LEDGER_ADAPTER_MODE` | mock | `mock` or `drunix` |
| `SEED_ON_START` | false | seed an empty store at start-up |
| `AUTO_REVALUE_ON_PRICE` | true | revalue locally when the risk engine is absent |
| `RISK_ENGINE_URL`, `RISK_ENGINE_SECRET` | —, — | risk engine endpoint and shared key |
| `DEMO_PRICE_SIGNING_KEY` | — | prototype: server signs prices for the publisher |
| `MAX_PRICE_AGE_HOURS` | 24 | price freshness |
| `MARGIN_*_BPS`, `CURE_WINDOW_HOURS` | see 3.4 | risk parameters |
| `REG_CAP_BPS_<CLASS>` | see 3.3 | regulatory cap overrides |
| `DRUNIX_TEST_NETWORK` | — | test-network directory (crypto material) |
| `DRUNIX_CHANNEL`, `DRUNIX_CHAINCODE` | mychannel, pledgerail | target |
| `DRUNIX_ORG1_PEER`, `DRUNIX_ORG2_PEER` | localhost:7051, :9051 | Lite Peer Gateways |
| `DRUNIX_ORG1_COMMITTER`, `DRUNIX_ORG2_COMMITTER` | localhost:7061, :9061 | committing peers (height) |
| `DRUNIX_PUBLISHER_SEED` | — | base64 ed25519 seed for price signatures |
| `PRICE_HEARTBEAT_MINUTES` | 0 (off) | re-attest stale prices |

---

## 9. HTTP API

All under `/api/v1` unless noted; JSON; amounts in paise. Roles: B borrower, L lender, C custodian,
P publisher, U UPI issuer, A admin, S risk-engine service key, — public.

| Method and path | Roles | Purpose |
|---|---|---|
| `GET /health`, `GET /ready` | — | liveness; readiness (database ping) |
| `POST /auth/login`, `POST /auth/register` | — | sign in, register a borrower |
| `GET /auth/me` | any | current user |
| `GET /lenders` | any | lender organisations |
| `GET /borrower/dashboard, /assets, /collateral, /credit-lines, /transactions, /notifications` | B | borrower views |
| `POST /pledges/preview`, `POST /pledges` | B | preview, create a pledge with consent |
| `GET /pledges`, `GET /pledges/{id}` | B L C A | pledges visible to the caller |
| `POST /pledges/{id}/custodian-approve` | C | endorse |
| `POST /pledges/{id}/release` | B C | request / perform release |
| `GET /custodian/positions` | C | positions held |
| `POST /credit-lines`, `POST /credit-lines/{id}/activate`, `/freeze` | L | sanction, activate, freeze |
| `GET /credit-lines`, `GET /credit-lines/{id}` | B L A | lines visible to the caller |
| `POST /credit-lines/{id}/repay` | B | repay |
| `POST /payments`, `GET /payments`, `GET /payments/{id}` | B (A reads) | UPI drawdown (idempotent) |
| `GET /prices`, `GET /prices/{assetId}/history` | any | latest prices, history |
| `POST /prices` | P | publish a price |
| `GET /margin/events`, `GET /margin/events/{id}` | B L A | margin events |
| `POST /margin/{line}/cure` | B | cure: `REPAY` or `ADD_COLLATERAL` |
| `POST /margin/{line}/add-collateral` | B | link an endorsed pledge |
| `POST /margin/revalue` | S, or L A with `{credit_line_id}` | risk-engine revalue event, or manual revaluation |
| `GET /margin/exposures` | S | exposures for the risk engine |
| `GET /liquidations` | B L C A | liquidation cases |
| `POST /liquidations/{id}/approve` | L C | approve (each party separately) |
| `POST /liquidations/{id}/execute` | L | record the instruction |
| `POST /liquidations/{id}/custodian-confirm` | C | confirm redemption with proceeds |
| `GET /portability`, `POST /portability` | B L C A / B | list, request a transfer |
| `POST /portability/{id}/approve` | L C | approve |
| `POST /portability/{id}/complete` | B L A | complete the atomic transfer |
| `GET /lender/dashboard, /credit-lines, /exposures, /margin-events, /risk-summary` | L | lender book and Storm watch data |
| `GET /admin/supervisor/{kind}` | A | supervisor tables |
| `GET /ledger/status` | — | network, channel, chaincode, chain height, peers, organisations, last commit latency |
| `GET /ledger/transactions?limit=` | any | recent ledger transactions (metadata only) |
| `GET /ledger/tx/{txid}` | any | live CommitStatus proof: block, validation code, peer |
| `GET /ledger/credit-lines/{id}` | B L A (line access rules) | the chaincode's own view of the line next to the platform's |

A rejected payment returns HTTP 422 with the payment body (status `REJECTED`, `reject_reason`), so
the client can show the ledger's reason. OpenAPI: `docs/openapi/`.

---

## 10. Risk engine

### 10.1 Modules

| Module | Responsibility |
|---|---|
| `providers/` | price history sources: `CSVPriceProvider` (real market history, default) or `MockPriceProvider` |
| `pricing/store.py` | in-memory per-asset tick store; validation (positive, fresh ≤ `MAX_PRICE_AGE_HOURS`, not future-dated, sequence and time order) |
| `pricing/repository.py` | SQLite persistence of accepted ticks (`PRICE_STORE_PATH`); duplicate events refused |
| `analytics/metrics.py` | simple and log returns, rolling and historical volatility, max and current drawdown, liquidity score from volumes |
| `risk/haircut.py` | haircut recommendation |
| `monitoring/` | exposure source (backend `GET /margin/exposures`, or a static file), affected and potentially-breached lines, indicative LTV |
| `event_publisher/` | revalue requests with deterministic IDs, retries with backoff, durable SQLite outbox (`RISK_OUTBOX_PATH`) retried every `OUTBOX_RETRY_INTERVAL_SECONDS` |
| `replay/` | replay a CSV window through the live pathway with an isolated store (`dry_run` by default); stress reports |

`MonitoringService.handle_price` is the single pathway for live and replayed prices: dedupe by
`event_id`, validate, persist, compute metrics, find affected lines, publish a `RevalueRequest`
(`event_id, asset_id, price, price_timestamp, affected_credit_line_ids, risk_metrics, source`).

### 10.2 Haircut methodology (prototype)

```
haircut = floor[class] + Z × σ_daily × √(horizon_days[class]) + liquidity_addon
          clamped to [floor[class], max[class]],   Z = 2.33 (one-sided 99%)
σ_daily = sample standard deviation of daily log returns (window VOL_WINDOW=20, gaps ≤ VOL_MAX_GAP_DAYS=5)
liquidity_addon = max_addon[class] × (1 − liquidity_score)   (full add-on when volume is unknown)
```

| Class | Floor | Horizon | Max add-on | Max haircut |
|---|---|---|---|---|
| Mutual fund | 15% | 3 days | 5% | 40% |
| Equity | 20% | 2 days | 8% | 50% |
| Bond | 8% | 3 days | 4% | 30% |
| Fixed deposit | 3% | 5 days | 2% | 10% |
| Gold | 10% | 2 days | 3% | 35% |

The backend clamps again to its configured per-class maximum before writing asset parameters to
the ledger. This is explicitly not a calibrated regulatory model.

### 10.3 Real market data

`scripts/build_price_history.py` builds `data/historical_prices.csv` (21,788 rows) by mapping each
demo asset to a real Indian series and rescaling it so its last value equals the seeded demo price:

| Demo asset | Real series |
|---|---|
| MF-DEMO-EQ | Nifty 50 index close |
| EQ-ACME | BSE Sensex close |
| BD-GSEC-34 | AMFI NAV, gilt fund 138472 |
| FD-BANKA-01 | AMFI NAV, liquid fund 138299 |
| GOLD-1G | GOLDBEES.NS close, with volume |

Crash windows for replay and stress: `crash_2020_03.csv` (March 2020) and `crash_2024_06_04.csv`
(4 June 2024; the Nifty index fell 5.93% that day, which is why the index, not the NIFTYBEES ETF, is
used). `PRICE_PROVIDER=mock` restores the synthetic walk.

### 10.4 Endpoints

`GET /health`, `GET /ready`, `GET /metrics` (HTTP counters, outbox), `POST /api/v1/prices`,
`GET /api/v1/prices/{asset}`, `GET /api/v1/risk/assets/{asset}`, `POST /api/v1/risk/recalculate`,
`GET /api/v1/risk/exposures`, `POST /api/v1/replay/start`, `POST /api/v1/replay/stress`,
`GET /api/v1/replay/{job}`, `POST /api/v1/replay/{job}/stop`, `GET /api/v1/operations/outbox`. All
but health and readiness need the service key. Requests are size-limited (`MAX_REQUEST_BYTES`);
replays are bounded (`MAX_REPLAY_TICKS`, `MAX_ACTIVE_REPLAYS`).

---

## 11. Frontend

React 18 + TypeScript (strict), built by Vite; Tailwind; React Router; TanStack Query (polling for
live views). The API base URL is build-time (`VITE_API_URL`); deployments build it empty so the
browser calls `/api` on the same origin and nginx proxies it.

| Role | Pages |
|---|---|
| Borrower | dashboard (with price buffer to margin call), collateral (pledge with preview and consent, release), credit lines (repay, portability), Pay (UPI), margin (cure by repayment or collateral), liquidations |
| Lender | lender console (book, asset-class exposure, endorsed pledges awaiting a line, activation, portability approvals), Storm watch (lines ranked by price buffer), liquidations |
| Custodian | pending pledge approvals, release requests, liquidation approval and redemption confirmation, position lookup |
| Price publisher | price submission, tracked assets |
| Admin | supervisor tables across the platform |
| Everyone | DRUNIX ledger page |

DRUNIX proof components (`components/ledger.tsx`), active when `/ledger/status` reports `DRUNIX`:

- **Live banner**: channel, chaincode, chain height, Lite Peers up.
- **Payment receipt proof**: asks `/ledger/tx/{id}` and shows block and `VALID`, or that a refused
  payment never reached a block.
- **Verify on DRUNIX**: the chaincode's own valuation of a credit line beside the platform's, field
  by field.
- **Ledger page**: peers and organisations, recent transactions with blocks; click a row for a live
  proof.

The UI never approves a payment or computes a limit; tests check that a rejection from the backend
is displayed as such.

---

## 12. Security model and trust boundaries

| Boundary | Enforcement |
|---|---|
| Who may do what on the ledger | chaincode role checks on the caller's MSP ID; state-based endorsement for pledges, liquidations, transfers; endorsement by both organisations |
| Who may see borrower identity and loan terms | private data collections (member-only read and write); salted hashes on the shared ledger |
| Price integrity | registered publisher, ed25519 signature, freshness, sequence and time order |
| Double encumbrance | reservation inside the pledge transaction + MVCC |
| Over-lending | drawing power computed by the chaincode at payment time |
| Replay of payments | idempotency keys (backend) and UPI references (chaincode) |
| API access | JWT + RBAC per route; PBKDF2 passwords; CORS allow-list; size-limited bodies |
| Service calls | shared service key, constant-time comparison; risk engine cannot mutate state |
| Network exposure | DRUNIX ports, API and risk engine bound to 127.0.0.1; the API service additionally restricted to localhost traffic by systemd (`IPAddressDeny=any`, `IPAddressAllow=localhost`); public traffic only through the Cloudflare tunnel to nginx |
| HTTPS | Cloudflare terminates TLS; nginx redirects plain-http visitors (via `CF-Visitor`) and sends HSTS and a strict CSP; login and register are rate-limited per visitor (`CF-Connecting-IP`) |

What is simulated or simplified: UPI (the issuer is a ledger role; no NPCI switch), custodian and
registrar systems (roles; holdings are attested by the demo custodian), the price feed (the server
signs for the publisher in the prototype), identities (cryptogen material on disk, no HSM), and one
organisation per ledger role group rather than per institution.

---

## 13. Deployment

### 13.1 Homeserver topology

```mermaid
flowchart LR
  U[Browser] -- HTTPS --> CF[Cloudflare edge]
  CF -- tunnel --> CFD[cloudflared]
  subgraph Server[homeserver: Ubuntu 26.04, 14 GB]
    CFD --> N1[nginx :8130] & N2[nginx :8133]
    N1 --> A1[pledgerail-api :8131<br/>mock ledger]
    N2 --> A2[pledgerail2-api :8134<br/>DRUNIX ledger]
    A1 --> R1[pledgerail-risk :8132]
    A2 --> R2[pledgerail2-risk :8135]
    A1 & A2 --> PG[(PostgreSQL 18:<br/>pledgerail, pledgerail2)]
    A2 -- Gateway gRPC/TLS --> D[(DRUNIX in Docker:<br/>orderer, 2 Lite Peers, 2 committing peers,<br/>2 VSCC, 2 YugabyteDB, 2 KeyDB)]
  end
```

| Instance | URL | Code | Ledger | Ports |
|---|---|---|---|---|
| `pledgerail` | https://pledgerail-drunix.abhijith-sriram.in | `~/pledgerail` (main) | mock | 8130 / 8131 / 8132 |
| `pledgerail2` | https://pledgerail2.abhijith-sriram.in | `~/pledgerail2` (feat/drunix-live-ledger) | DRUNIX, chaincode `pledgerail-live` | 8133 / 8134 / 8135 |

### 13.2 `deploy/homeserver/install.sh --instance <name> [--reset-demo-data [--chaincode <name>]]`

Idempotent; re-running is the update path. Steps: pre-flight (ports, toolchains, DRUNIX containers
for the DRUNIX instance) → secrets and settings in `/etc/<instance>.env` (root, 0600; secrets
generated once) → PostgreSQL role and database (optional reset with a `pg_dump` first) → build the
API as the app user (`go build`, atomic rename) → migrate → seed (empty database only) → risk-engine
venv (wheels only; Python 3.14 pins in `risk-engine-requirements.txt`) → website build with an empty
API URL, copied to `/var/www/<instance>` → systemd units rendered from templates, start, readiness
check (and, on DRUNIX, a check that the API reaches every peer) → nginx site rendered, `nginx -t`,
reload, local checks → one cloudflared ingress rule before the catch-all, validated, with rollback.

Code reaches the server by `git push` to `~/<instance>` (a plain repository with
`receive.denyCurrentBranch=updateInstead`); the server holds no GitHub credentials. The DNS record
is `cloudflared tunnel route dns <tunnel> <host>`.

systemd hardening: `NoNewPrivileges`, `PrivateTmp`, `ProtectSystem=strict` (risk engine:
`ReadWritePaths` = its data directory), `ProtectKernelTunables`, `RestrictSUIDSGID`, and the
localhost-only IP policy.

### 13.3 DRUNIX host

`deploy/homeserver/drunix-host-setup.sh` installs Docker (Ubuntu packages, data root `/srv/docker`)
and a `docker-compose` shim. DRUNIX's binaries are built from source (`make peer orderer configtxgen
configtxlator osnadmin cryptogen discover ledgerutil`); the network containers have
`--restart unless-stopped`. Operations: `deploy/homeserver/DRUNIX.md`.

### 13.4 Docker Compose (local)

`docker-compose.yml` runs YugabyteDB, KeyDB, migrate, backend, risk engine and the frontend (nginx)
with the mock ledger; see the README.

---

## 14. Testing and verification

| Suite | Count | Covers |
|---|---|---|
| Backend (`go test ./...`) | 24 test functions | API flows end to end on the in-memory store and mock ledger, ledger invariants, seed scenarios, fixed-point finance, supervisor views |
| Chaincode (`go test ./...`) | 25 test functions | every contract rule on `MemStub` with collection membership, edge cases, `LinkPledge`, the full Priya story |
| Risk engine (`pytest`) | 61 tests | validation, metrics, haircut, monitoring, publisher and outbox, replay and stress, the bundled real price history |
| Frontend (`vitest`) | 8 tests | UI primitives, payments (integer paise, idempotency key, backend-decided outcome, client-side validation) |
| DRUNIX demo | 15 committed transactions + 3 expected refusals | the Priya story on `pledgerail2` (section 7.3) |
| DRUNIX integration | full seed (~100 transactions) | the backend on `pledgerail-t2`: every seed scenario matched the mock ledger's numbers; a ₹500 payment `VALID` in block 136; a ₹1,00,000 payment refused by the chaincode; the chain's view of the line equal to the platform's on every field |
| Benchmark | 200 transactions | section 7.4 |

Seed scenarios (identical on the mock and on DRUNIX): duplicate payment replay recognised; stale
price rejected; margin call at LTV 53.33%; cure back to `HEALTHY`; uncured line to liquidation with
one proposal; concurrent pledges 1 accepted / 7 rejected; a five-asset line (collateral
₹5,40,000, drawing power ₹2,50,000, drawn ₹75,000, LTV 13.88%).

---

## 15. Performance

- **On DRUNIX**, a write costs one endorsement round (both organisations), ordering, a block cut
  (≤ 2 s with the default `BlockCutTime`) and commit-status confirmation on both organisations:
  about 2.1 s end to end. Refusals return at endorsement, in milliseconds.
- A price change triggers one revaluation transaction per affected line; independently, every
  drawdown revalues inside its own transaction, so a stale limit can never be spent against.
- Reads are served from the projection and do not touch the ledger, except the explicit proof
  endpoints.
- The benchmark is sequential by design. Parallel throughput (concurrent writes on different
  lines do not conflict) and a shorter batch timeout are the obvious next measurements.

---

## 16. Limitations and roadmap

**Limitations**

- UPI, custodian, registrar and depository integrations are simulated as ledger roles.
- Two organisations: lenders share Org2MSP; portability between lenders needs a third organisation.
- The prototype server signs prices for the publisher (mock mode: HMAC; DRUNIX mode: ed25519 key
  held by the backend).
- Keys are files (cryptogen); no HSM or production CA.
- The haircut model is a reasoned prototype, not calibrated.
- One API process per instance; the in-process mutex is not a distributed lock.
- No claim of regulatory compliance or production-grade security.

**Roadmap**

- One organisation per institution on the channel (each lender, custodian and the UPI issuer
  endorsing as itself); portability across lenders.
- Real lien-marking and holdings feeds from custodians and registrars; a real UPI credit-line flow.
- Publisher-held signing keys; HSM-backed identities; Fabric CA.
- Parallel benchmarks and orderer tuning; event-driven commit tracking if DRUNIX exposes it.
- The risk engine on live market feeds, driving revaluations in real time.

---

## 17. Glossary

| Term | Meaning |
|---|---|
| LTV | drawn ÷ market value of pledged collateral |
| Haircut | discount on market value before lending |
| Drawing power | maximum drawable: min(haircut value, sanctioned limit, regulatory cap) |
| Regulatory cap | maximum LTV allowed per asset class (prototype values) |
| Margin call | LTV ≥ 52%; no new spending; 48 h to cure |
| Cure | repay or add collateral until LTV ≤ 40% |
| Partial liquidation | sell only what restores LTV to 40%, with lender and custodian approval |
| Portability | atomic move of a line and its collateral to another lender |
| Endorsement | a peer executing a transaction proposal and signing the result |
| Lite Peer | DRUNIX endorsing peer; no block storage |
| Committing peer | DRUNIX peer that validates and stores blocks |
| CommitStatus | Gateway call reporting a transaction's block and validation code |
| SBE | state-based endorsement: a key-level endorsement policy |
| Private data collection | data disseminated only to member organisations, hashed on the shared ledger |
| MVCC conflict | two transactions read the same key version; the later one is invalidated at commit |
| Paise / micro-units / bps | integer units for money, holdings and rates |
