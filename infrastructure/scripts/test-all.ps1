# Run every test suite natively (requires Go 1.24+, Python 3.12+, Node 20+).
$ErrorActionPreference = "Stop"
Push-Location backend;    go vet ./...; go test ./...; Pop-Location
Push-Location chaincode;  go vet ./...; go test ./...; Pop-Location
Push-Location risk-engine; python -m pip install -r requirements.txt; python -m pytest -q; Pop-Location
Push-Location frontend;   npm install; npm test; npm run build; Pop-Location
