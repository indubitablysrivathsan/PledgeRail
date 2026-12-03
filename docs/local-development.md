# Local development (Windows PowerShell)

## Prerequisites
```powershell
winget install --id Docker.DockerDesktop
winget install --id GoLang.Go
winget install --id Python.Python.3.12
winget install --id OpenJS.NodeJS.LTS
```
(Docker is only needed for the full stack. Everything else can run natively.)

## Full stack
```powershell
Copy-Item .env.example .env
# edit .env: JWT_SECRET, RISK_ENGINE_SECRET, DEMO_PRICE_SIGNING_KEY
docker compose config            # validate
docker compose up --build -d
docker compose ps
docker compose run --rm backend seed
curl http://localhost:8080/health
curl http://localhost:8000/health
```
Open http://localhost:5173. Stop: `docker compose down` (add `-v` to wipe the database).
The YugabyteDB/KeyDB image tags in `.env.example` were not verified; override `YUGABYTE_IMAGE` / `KEYDB_IMAGE` if a tag is unavailable.

## Database
```powershell
docker compose run --rm migrate          # apply backend/migrations (idempotent)
docker compose run --rm backend seed     # deterministic demo data (skips if users exist)
```

## Native, one service at a time
```powershell
# Backend (memory store, mock ledger, seeded)
cd backend
$env:JWT_SECRET="dev-secret-0123456789"; $env:DEMO_PRICE_SIGNING_KEY="dev-key"; $env:SEED_ON_START="true"
$env:RISK_ENGINE_SECRET="dev-engine-secret"; $env:RISK_ENGINE_URL="http://localhost:8000"
go run ./cmd/api
# Risk engine
cd risk-engine
python -m venv .venv; .\.venv\Scripts\Activate.ps1; pip install -r requirements.txt
$env:BACKEND_URL="http://localhost:8080"; $env:RISK_ENGINE_SECRET="dev-engine-secret"
# Loads the real price history in data/historical_prices.csv; $env:PRICE_PROVIDER="mock" for the synthetic walk
uvicorn app.main:app --port 8000
# Frontend
cd frontend; npm install; npm run dev
```
Native Postgres/Yugabyte: `$env:STORE_MODE="postgres"; $env:DATABASE_URL="postgres://yugabyte:yugabyte@localhost:5433/yugabyte?sslmode=disable"; go run ./cmd/api migrate; go run ./cmd/api seed`.

## Tests
```powershell
cd backend; go vet ./...; go test ./...
cd ..\chaincode; go test ./...
cd ..\risk-engine; python -m pytest -q
cd ..\frontend; npm test; npm run build
```

## Risk-engine replay
```powershell
$h=@{"X-Service-Key"="dev-engine-secret"}
Invoke-RestMethod -Method Post -Uri http://localhost:8000/api/v1/replay/start -Headers $h -ContentType application/json -Body '{"dataset":"sample_prices.csv","batch_size":2}'
```
Replay is a dry run unless `"submit": true`; submitted historical prices are rejected by the backend because they do not match ledger attestations (by design).

## DRUNIX
Not part of the local setup. See `docs/ledger-integration.md` and `infrastructure/drunix/README.md`.
