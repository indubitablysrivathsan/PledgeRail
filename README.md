# PledgeRail

Real-time collateral management and secured UPI credit-line platform on a shared, permissioned DRUNIX ledger. This repository is a **runnable prototype / boilerplate**: it runs locally with a **mock ledger** and **mock UPI**, no banking, custodian, exchange, NPCI or DRUNIX connection required.

> Not production software. No claim of regulatory compliance, production-grade security or privacy is made. Read `GENERATION_REPORT.md` for what was and was not verified.

## Demo and links

| | |
|---|---|
| Demo video | [Google Drive folder](https://drive.google.com/drive/folders/1y4mW4nCs4YHmDpW6Ehft8LvFd8yz3GPi?usp=sharing) |
| Live demo (mock ledger) | https://pledgerail-drunix.abhijith-sriram.in |
| Live on DRUNIX (every write is a chaincode transaction) | https://pledgerail2.abhijith-sriram.in |
| Presentation | [`docs/ASTRAS_Drunix_Hackathon.pptx`](docs/ASTRAS_Drunix_Hackathon.pptx) |
| Repository | https://github.com/indubitablysrivathsan/PledgeRail |
| Architecture diagram | [`docs/diagrams/pledgerail-architecture-1920x1080.png`](docs/diagrams/pledgerail-architecture-1920x1080.png) (source: [`architecture.html`](docs/diagrams/architecture.html)) |
| Technical reference | [`docs/TECHNICAL.md`](docs/TECHNICAL.md) |
| DRUNIX evidence | [`network/demo/evidence/`](network/demo/evidence/) and [`docs/DRUNIX_BENCHMARK.md`](docs/DRUNIX_BENCHMARK.md) |

Sign in to either live site with any account under [Demo credentials](#demo-credentials) (password `Demo#Pass123`). The DRUNIX site shows a live network banner, block numbers on payment receipts, **Verify on DRUNIX** on credit lines and a **DRUNIX ledger** page.

## What it demonstrates
Pledge → custodian endorsement → lender activates credit line → UPI drawdown (backend + ledger enforce drawing power) → price change → revaluation → margin call → cure (repay / add collateral) or partial liquidation → repayment releases collateral → portability to another lender.

## Architecture

![PledgeRail system architecture](docs/diagrams/pledgerail-architecture-1920x1080.png)

In short:
```
 React/TS ──HTTP──> Go modular monolith ──ledger interface──> MockLedgerAdapter | DrunixLedger (DRUNIX via Fabric Gateway)
                      │   │  ▲                                          │
                      │   │  └── POST /margin/revalue (service key) ──┐ │ chaincode/ (6 contracts, separate module)
                      │   └── YugabyteDB (projection)  KeyDB (cache)  │
                      └──────── price events ─────────────> Python FastAPI risk engine
```
Four independent codebases: `frontend/`, `backend/` (Go), `risk-engine/` (Python), `chaincode/` (Go). The risk engine never mutates financial state; it submits revaluation requests that the backend sends to the ledger, and the ledger/chaincode validates independently. See `docs/architecture.md`.

## Repository layout
`frontend/` · `backend/{cmd,internal,migrations,tests}` · `risk-engine/{app,tests,data}` · `chaincode/{contracts,models,access,tests}` · `infrastructure/` · `docs/` · `docker-compose.yml` · `.env.example`

## Stack
React 18, TypeScript, Vite, Tailwind, React Router, TanStack Query · Go 1.24 (stdlib `net/http`, `database/sql` + `lib/pq`) · Python 3.12, FastAPI, Pandas, NumPy · YugabyteDB (YSQL) · KeyDB · Go chaincode · Docker Compose · OpenAPI (`docs/openapi/`).

## Prerequisites
Docker Desktop (for the full stack) or native Go 1.24+, Python 3.12+, Node 20+. Windows 10/11 + PowerShell supported.

## Quick start (Windows PowerShell)
```powershell
Copy-Item .env.example .env        # then edit the secrets (JWT_SECRET, RISK_ENGINE_SECRET, DEMO_PRICE_SIGNING_KEY)
docker compose up --build -d
docker compose run --rm backend seed     # single seed command (idempotent)
Start-Process http://localhost:5173
```
Migrations run automatically via the `migrate` service (`docker compose run --rm migrate` to re-run). Or: `./infrastructure/scripts/start.ps1`.

### Without Docker (memory store, no database)
```powershell
cd backend
$env:JWT_SECRET="dev-secret-0123456789"; $env:DEMO_PRICE_SIGNING_KEY="dev-key"; $env:SEED_ON_START="true"
go run ./cmd/api
# new terminal
cd risk-engine; pip install -r requirements.txt
$env:BACKEND_URL="http://localhost:8080"; $env:RISK_ENGINE_SECRET="dev-engine-secret"; uvicorn app.main:app --port 8000
# backend needs the same secret + URL to talk to it: $env:RISK_ENGINE_SECRET="dev-engine-secret"; $env:RISK_ENGINE_URL="http://localhost:8000"
# new terminal
cd frontend; npm install; npm run dev
```
In memory mode everything resets on restart. If `RISK_ENGINE_URL` is unset the backend revalues locally on every price update.

The risk engine loads real market history from `risk-engine/data/historical_prices.csv` by default, in Docker and in a venv: Nifty 50, Sensex and AMFI fund prices, rescaled to the demo assets' prices. Set `PRICE_PROVIDER=mock` for the old synthetic walk. To rebuild the file from the source CSVs, see `risk-engine/scripts/build_price_history.py`.

## Demo credentials
Password for **all** demo users: `Demo#Pass123`

| Role | Email |
|---|---|
| Borrower (default scenario) | borrower1@demo.pledgerail |
| Borrower (healthy line) | borrower2@demo.pledgerail |
| Borrower (margin call → cured) | borrower3@demo.pledgerail |
| Borrower (uncured → liquidation) | borrower4@demo.pledgerail |
| Borrower (unpledged holdings) | borrower5@demo.pledgerail |
| Borrower (whole portfolio: fund, shares, G-Sec, FD and gold in one line) | borrower6@demo.pledgerail |
| Lender A / Lender B | lender@demo.pledgerail / lender-b@demo.pledgerail |
| Custodian A | custodian@demo.pledgerail |
| Price publisher | publisher@demo.pledgerail |
| UPI issuer / Admin | upi@demo.pledgerail / admin@demo.pledgerail |

## Demo walkthrough
1. **Default scenario** – sign in as `borrower1`: ₹4,00,000 mutual-fund collateral pledged to Lender A, ₹2,00,000 line, ~₹1.81 lakh drawn.
2. Sign in as `publisher` → publish `MF-DEMO-EQ` at ₹91 (−9%). Collateral becomes ₹3,64,000; drawing power drops to ₹1,82,000 (regulatory 50% cap binds); state WATCH.
3. As `borrower1` → **Pay (UPI)**: available credit is now only about ₹1,000: a ₹30,000 payment is **rejected** by the backend (above the revised drawing power) while ₹500 is approved.
4. Publish ₹80 → MARGIN_CALL: available credit becomes 0, a cure amount and deadline appear on **Margin**. Cure with **Repay** or **Add collateral** (pledge more units first, custodian endorses).
5. `borrower4` is already in LIQUIDATION with a proposal. As `lender` → **Liquidations** → Approve; as `custodian` → Approve; `lender` → Record instruction; `custodian` → enter proceeds → Confirm redemption. Proceeds repay the loan and safe LTV is restored.
6. `borrower2` → **Credit lines** → repay in full, request release on the pledge; `custodian` releases. Or request **portability** to Lender B; Lender A, Lender B and the custodian approve; borrower completes the transfer (collateral and debt move atomically).
7. Scenario traces from the seed (printed by `seed`): duplicate payment replay, stale price rejection, concurrent pledge rejection (1 accepted / 7 rejected), margin call + cure, uncured liquidation, multi-asset line.
8. **Whole portfolio** – sign in as `borrower6`: one line backed by all five asset types, ₹5,40,000 in total (fund ₹1,50,000, Acme shares ₹90,000, G-Sec ₹1,00,000, FD ₹1,00,000, gold ₹1,00,000), ₹2,50,000 limit, ₹75,000 drawn. Each asset carries its own haircut and regulatory cap. The fund price drops in steps 2 and 4 move his LTV only from 13.9% to 14.7%, because the fund is less than a third of his collateral.

## Testing
```powershell
cd backend;     go test ./...
cd chaincode;   go test ./...
cd risk-engine; python -m pytest -q
cd frontend;    npm test; npm run build
```
or `./infrastructure/scripts/test-all.ps1`.

## Documentation
`docs/TECHNICAL.md` (full technical reference) · `docs/architecture.md` · `docs/domain-model.md` · `docs/api.md` · `docs/ledger-integration.md` · `docs/risk-engine-integration.md` · `docs/backend-roadmap.md` · `docs/local-development.md` · `docs/openapi/` · `chaincode/README.md`
