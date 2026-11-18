# Ledger integration

## Abstraction
`backend/internal/ledger/types.go` defines `Ledger` = Pledge + CreditLine + Price + Margin + Liquidation + Portability + Query interfaces. Every mutating call returns a `TxResult{tx_id, status, operation, message}`; `status` is one of `SUBMITTED`, `ENDORSED`, `COMMITTED`, `FAILED`. Callers pass a `Caller{org_id, org_type}` which the mock enforces like chaincode access control. Application code depends only on the interface; the result of every call (including failures) is recorded in `ledger_transactions`.

## MockLedgerAdapter (default)
In-process and deterministic (tx ids `mocktx-00000001…`). It enforces the same invariants as `chaincode/` (see `docs/domain-model.md`) and reports `COMMITTED` immediately. State is snapshotted as JSON into the `mock_ledger_state` table so restarts keep state. Differences from a real network: no consensus, no endorsement, **no privacy** (all data is in one process/DB), HMAC-SHA256 price signatures (chaincode uses ed25519), and all organisation identities are asserted by the backend. **It provides no production-grade privacy or security.** `GET` of other organisations' data is prevented only by the application's RBAC.

## FabricLedgerAdapter (integration boundary only)
`backend/internal/ledger/fabric.go.example` is an **uncompiled, unverified** reference using the documented Hyperledger Fabric Gateway client pattern (Evaluate; Endorse → Submit → Status). Default builds ignore it and `NewFabric` returns an explanatory error, so the application never depends on a running network. `LEDGER_ADAPTER_MODE=fabric` selects it once completed.

### Replacing the mock with a real gateway
1. Deploy `chaincode/` (after adding the Fabric contract-API shim, see `chaincode/README.md`) and register organisations (`access.RegisterOrg`), publisher keys, risk parameters.
2. Rename `fabric.go.example` → `fabric.go`; add `github.com/hyperledger/fabric-gateway` and `google.golang.org/grpc` to `go.mod`; remove the stub `NewFabric`.
3. Implement each interface method as one chaincode invocation (the two examples show the pattern). Map chaincode errors to `shared.AppError` (403/404/409/422).
4. Provide one gateway connection per acting organisation (lender, custodian, publisher, UPI issuer, platform) because the Gateway identity is fixed per connection; set `FABRIC_*` variables.
5. Treat `SUBMITTED/ENDORSED` as pending and reconcile to `COMMITTED/FAILED`; do not mark projections final before commit.
6. Remove `SEED_ON_START`/the seed command (they require the mock) and onboard data through the real flows; replace the price signing demo key with publisher-held keys.

## Endorsement policy intent (assumptions, to be encoded in the real deployment)
| Operation | Intended endorsers |
|---|---|
| SubmitPrice | Price Publisher org |
| CreatePledge | Platform (borrower consent) |
| ApprovePledge / ReleasePledge | Custodian org (holding custodian) |
| CreateCredit/ActivateCreditLine | Lender org (the line's lender) |
| RecordDrawdown | UPI Issuer org (+ lender as policy decides) |
| Liquidation | Lender **and** Custodian (separate approvals recorded on-ledger) |
| Portability | Source lender, destination lender and each custodian |
Different operations deliberately use different policies; no single global policy is assumed. Chaincode checks the caller's registered organisation type independently of the policy.

## Private data (intent, not implemented)
Intended: borrower identity, holdings and loan terms in private data collections shared between the relevant custodian and lender; common ledger holds only identifiers, encumbrance flags and salted hashes. The chaincode in this repository stores plain state; collection definitions and the salted-hash split are **not** implemented. The KeyDB integration cannot be reproduced locally; KeyDB is used only as a cache.

## Must be verified against the actual DRUNIX environment
- Whether DRUNIX exposes the standard Fabric Gateway API and which client library/version is supported.
- Identity issuance, MSP IDs, TLS, channel and chaincode names; contract-name prefixing.
- Endorsement policy and collection configuration syntax, and how private data uses KeyDB.
- Chaincode packaging/lifecycle commands (none are provided here).
- Block/commit event and error-code semantics for mapping to `TxStatus`.
