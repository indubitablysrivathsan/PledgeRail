# Ledger integration

## Abstraction
`backend/internal/ledger/types.go` defines `Ledger` = Pledge + CreditLine + Price + Margin + Liquidation + Portability + Query interfaces. Every mutating call returns a `TxResult{tx_id, status, operation, message}`; `status` is one of `SUBMITTED`, `ENDORSED`, `COMMITTED`, `FAILED`. Callers pass a `Caller{org_id, org_type}` which the mock enforces like chaincode access control. Application code depends only on the interface; the result of every call (including failures) is recorded in `ledger_transactions`.

## MockLedgerAdapter (default)
In-process and deterministic (tx ids `mocktx-00000001…`). It enforces the same invariants as `chaincode/` (see `docs/domain-model.md`) and reports `COMMITTED` immediately. State is snapshotted as JSON into the `mock_ledger_state` table so restarts keep state. Differences from a real network: no consensus, no endorsement, **no privacy** (all data is in one process/DB), HMAC-SHA256 price signatures (chaincode uses ed25519), and all organisation identities are asserted by the backend. **It provides no production-grade privacy or security.** `GET` of other organisations' data is prevented only by the application's RBAC.

## DrunixLedger (`LEDGER_ADAPTER_MODE=drunix`)
`backend/internal/ledger/drunix.go` runs every write as a PledgeRail chaincode transaction on a DRUNIX
network through the Fabric Gateway (`github.com/hyperledger/fabric-gateway` v1.10). It replaces the
earlier unverified `fabric.go.example` skeleton.

- **Identities.** It connects as `User1` of Org1MSP and Org2MSP (crypto material from
  `DRUNIX_TEST_NETWORK`). Application organisations map onto them by type: custodian, price
  publisher and platform → Org1MSP; lender and UPI issuer → Org2MSP (the role split registered by
  `InitLedger`, the same as `network/demo/priya-on-drunix.sh`).
- **Writes.** Endorsed by both organisations' Lite Peers, submitted, then confirmed with Gateway
  CommitStatus. DeliverFiltered commit events do not arrive from DRUNIX Lite Peers. The adapter
  then waits until the other organisation's committing peer has the block too, because the next
  transaction is endorsed by both. A transaction counts only when it is VALID in a block;
  `TxResult` carries the transaction ID, block number and validation code.
- **Rejections.** A chaincode error (`chaincode response 500, <kind>: …`) becomes the matching HTTP
  error (unauthorized → 403, not found → 404, conflict → 409, invalid → 422) and never reaches the read
  model. MVCC conflicts at commit become 409. A network failure becomes 503.
- **Read model.** A `MockLedgerAdapter` (snapshotted to PostgreSQL under its own ID) is kept in step:
  each committed operation is applied to it, and a credit line's valuation (drawn, drawing power,
  LTV, margin state, cure deadline) is copied from the chaincode's result. Reads are served from it.
- **Prices.** The publisher's attestation is re-signed with an ed25519 key (`DRUNIX_PUBLISHER_SEED`)
  in the chaincode's canonical form; `Bootstrap` registers the key at start-up. Because the
  chaincode stops drawdowns on prices older than 24 hours, `PRICE_HEARTBEAT_MINUTES` re-attests
  stale prices.
- **Proof endpoints.** `GET /api/v1/ledger/status` (public: channel, chaincode, block height read
  from the committing peers, peers up), `GET /api/v1/ledger/transactions`,
  `GET /api/v1/ledger/tx/{txid}` (asks the peers now), `GET /api/v1/ledger/credit-lines/{id}` (the
  chaincode's own view of a line, read as the lender organisation, a member of the private loan
  collection).
- **Limits.** With two organisations every lender is Org2MSP, so portability between two lenders is
  refused until a third organisation joins the channel. The seed works unchanged (about 100 ledger
  transactions); re-seeding needs a freshly deployed chaincode, because ledger state cannot be
  dropped.

The chaincode gained `LinkPledge` (the add-collateral cure the backend already used) and
`GetLedgerInfo` (a read-only health check). The operational setup on the homeserver is in
`deploy/homeserver/DRUNIX.md`.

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

## Private data
Borrower identity, holdings and loan terms are in private data collections (`pdc_holdings`, `pdc_loans`, `chaincode/collections_config.json`); the common ledger holds identifiers, encumbrance state, valuations and salted hashes (`chaincode/access/state.go`). Deploy with `-cccg collections_config.json`. The KeyDB integration cannot be reproduced locally; KeyDB is used only as a cache.

## Must be verified against the actual DRUNIX environment
- Whether DRUNIX exposes the standard Fabric Gateway API and which client library/version is supported.
- Identity issuance, MSP IDs, TLS, channel and chaincode names; contract-name prefixing.
- Endorsement policy and collection configuration syntax, and how private data uses KeyDB.
- Chaincode packaging/lifecycle commands (none are provided here).
- Block/commit event and error-code semantics for mapping to `TxStatus`.
