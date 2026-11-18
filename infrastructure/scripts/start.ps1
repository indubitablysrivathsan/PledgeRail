# Start the full local stack (mock ledger). Run from the repository root in PowerShell.
if (-not (Test-Path .env)) { Copy-Item .env.example .env; Write-Host "Created .env - edit the secrets before sharing this environment." }
docker compose up --build -d
Write-Host "Frontend: http://localhost:5173  Backend: http://localhost:8080/health  Risk engine: http://localhost:8000/docs"
