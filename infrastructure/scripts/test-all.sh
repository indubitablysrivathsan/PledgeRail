#!/usr/bin/env bash
set -euo pipefail
(cd backend && go vet ./... && go test ./...)
(cd chaincode && go vet ./... && go test ./...)
(cd risk-engine && python3 -m pip install -r requirements.txt && python3 -m pytest -q)
(cd frontend && npm install && npm test && npm run build)
