# Architecture

```mermaid
flowchart LR
  FE[React + TypeScript frontend] -->|REST + JWT| BE
  subgraph BE[Go modular monolith]
    H[HTTP handlers + middleware] --> S[Services: collateral, creditline, payments, margin, liquidation, portability]
    S --> R[Repository]
    S --> L[Ledger interface]
    S --> RC[riskclient]
  end
  R --> DB[(YugabyteDB<br/>projections, audit)]
  S -.cache only.-> KDB[(KeyDB)]
  L --> M[MockLedgerAdapter]
  L -.-> F[FabricLedgerAdapter<br/>reference skeleton]
  F --> N[(DRUNIX network<br/>chaincode: 6 contracts)]
  RC -->|price events| RE
  subgraph RE[Python FastAPI risk engine]
    P[pricing + analytics + haircut] --> MON[monitoring] --> PUB[event publisher]
    REP[replay] --> MON
  end
  PUB -->|POST /margin/revalue + service key| H
  MON -->|GET /margin/exposures + service key| H
```

## Components
- **Frontend** – role-based navigation; all financial decisions (payment approval, drawing power) come from the backend. Amounts are integers (paise).
- **Go backend** – one deployable. Handlers (`internal/server`) only decode/authorise/encode; services hold logic; `repository` persists projections; `ledger` isolates the ledger. Constructor injection throughout. JWT (HS256, stdlib) + PBKDF2-SHA256 password hashes; RBAC middleware; request IDs; structured `slog` logs; CORS allow-list; graceful shutdown; audit log and ledger-transaction table on every significant operation.
- **Risk engine** – FastAPI. Keeps price history, computes volatility/drawdown/liquidity, recommends haircuts (prototype methodology in `app/risk/haircut.py`), identifies exposed credit lines, and **requests** revaluation. Event ids are deterministic hashes so retries are idempotent; failed submissions go to an outbox and are retried with backoff. Replay shares the live pathway (`MonitoringService.handle_price`) with an isolated price store and `dry_run` by default.
- **Chaincode** – separate Go module, six contracts, stdlib-only behind an `access.Stub` interface (see `chaincode/README.md`). It independently validates every invariant.
- **DRUNIX** – not provided; see `docs/ledger-integration.md`.
- **Database** – YugabyteDB YSQL. Entities are JSONB documents keyed by UUID plus created/updated timestamps and a few unique/expression indexes; `idempotency_keys` gives atomic idempotency claims. It is a projection, never the source of truth for collateral/financial state.
- **KeyDB** – optional cache (price history). A tiny RESP client degrades to cache-miss on any error; correctness never depends on it.

## Communication
Frontend→backend REST. Backend→risk engine: `POST /api/v1/prices` (service key). Risk engine→backend: `POST /api/v1/margin/revalue` and `GET /api/v1/margin/exposures` (`X-Risk-Engine-Key`). If the risk engine is unconfigured or unreachable the backend revalues locally (`AUTO_REVALUE_ON_PRICE`).

## Revaluation flow
1. Publisher submits a price → backend asks the **ledger** to validate publisher, signature, sequence and freshness → commit.
2. Backend notifies the risk engine; it computes metrics and POSTs a revalue event.
3. Backend authenticates the key, de-duplicates by `event_id`, checks the event matches the latest **attested** price (provenance + freshness), clamps the recommended haircut to the regulatory maximum, writes asset params to the ledger, then asks the ledger to revalue each affected line.
4. Ledger returns the new state; the backend projects it, records margin events/notifications and, if state is LIQUIDATION, creates a liquidation proposal.
5. The HTTP ack lists per-line `tx_status`; an HTTP 200 alone is **not** proof of commit.

## Concurrency model
A process-local mutex serialises read-modify-write sequences in one API instance. Cross-instance safety (e.g. double pledge) relies on the ledger. The mock ledger is single-process.
