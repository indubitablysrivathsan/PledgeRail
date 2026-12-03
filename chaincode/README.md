# PledgeRail chaincode

Separate Go module (`github.com/pledgerail/chaincode`), stdlib only. Six contracts, each independently testable:
`contracts/pledge` · `creditline` · `priceoracle` · `margin` · `liquidation` · `portability`. Required operations from the specification are implemented (plus `AttestHolding`, `SetAssetParams`, `RegisterPublisher`, `RecordInstruction`, `RecordRepayment`).

## Design
- Contracts take an `access.Stub` (GetState/PutState/prefix scan/tx time/caller organisation). `access.MemStub` is used in tests.
- **Runs on DRUNIX.** `main.go` exposes every contract as one Fabric contract (`fabric-contract-api-go` v1), and `stub.go` implements `access.Stub` over the transaction context. The caller's organisation is its MSP ID. Deploy from the DRUNIX test network with `./network.sh deployCC -ccn pledgerail -ccp <repo>/chaincode -ccl go -cccg <repo>/chaincode/collections_config.json`, then call `InitLedger` once. `go.mod` targets Go 1.20 so the peer's Go build image can compile it.
- **Roles.** An organisation's `type` may hold several comma-separated roles, for example `CUSTODIAN,PRICE_PUBLISHER,NETWORK_OPERATOR`, so the stock two-organisation network can play every role. `InitLedger` registers the founding organisations once; after that only a `NETWORK_OPERATOR` can register or change one.
- **Payments use live limits.** `RecordDrawdown` recomputes drawing power from the latest prices before checking, so one price transaction re-limits every line. A price older than `models.MaxPriceAge` blocks new spending but does not by itself trigger a margin call.
- **Demo.** `../network/demo/priya-on-drunix.sh` runs the pledge, payment, crash and cure on the test network. `tools/signprice` signs price attestations for it.
- Organisations are registered on-ledger with a type (`access.RegisterOrg`); every method checks the caller's registered type and, where relevant, that it is the specific lender/custodian of the entity.
- Fabric's `GetState` does not see a transaction's own writes; code that revalues after mutating a pledge uses `models.OverlayReader` to avoid that trap.
- Double encumbrance: the holding's `ReservedUnits` is read and written in one transaction, so concurrent pledges conflict through MVCC at commit.
- Price signatures use ed25519 (`priceoracle.CanonicalPrice`). The backend mock uses HMAC; the two are interchangeable behind the ledger interface but not byte-compatible.
- Financial arithmetic mirrors `backend/internal/shared/finance.go`: keep both in sync.

## Endorsement policy assumptions
See `docs/ledger-integration.md`. Intent: price → publisher org; pledge/release → custodian; credit-line create/activate → lender; liquidation → lender and custodian; portability → source lender, destination lender, custodian(s). The policies themselves must be configured at chaincode definition/collection level; they are not defined in code.

## Private data
Not implemented. Intended design is in `docs/ledger-integration.md`. State here is plain; do not treat it as privacy-preserving.

## Tests
`go test ./...` covers: double-pledge prevention, unauthorised callers, invalid/stale/out-of-order/unsigned prices, drawing-power enforcement and idempotent drawdown, margin transitions and cure, invalid state transitions, release blocked with a loan, liquidation endorsement ordering, portability consistency.
