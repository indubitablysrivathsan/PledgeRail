# PledgeRail on DRUNIX: deployment notes

This document describes the PledgeRail-specific pieces used with the DRUNIX test network. DRUNIX supplies the network, peers, orderer, peer CLI, Gateway endpoint, organization identities, certificates, and database services. PledgeRail supplies the chaincode, the Priya demo, the Gateway commit-confirm helper, and the benchmark.

## Prerequisites

The verified development environment was Ubuntu 20.04 on x86_64, Docker 26.1.3 with Compose v2.29.7, Go 1.26.1, and jq 1.6. The benchmark also uses Python 3, `lscpu`, `nproc`, and `df` to prepare its summary and machine report. The local test network used YugabyteDB as its database.

The chaincode module targets Go 1.20 in its `go.mod`. The demo builds `chaincode/tools/signprice` with the `go` found on `PATH`; it separately builds the Gateway helper with Go 1.26.1. The helper module has a Go 1.24 directive and pins these direct dependencies:

- `github.com/hyperledger/fabric-gateway` v1.10.0
- `github.com/hyperledger/fabric-protos-go-apiv2` v0.3.7
- `google.golang.org/grpc` v1.76.0

Indirect Go dependencies are recorded in [`network/demo/commit-confirm/go.mod`](../network/demo/commit-confirm/go.mod) and `go.sum`.

## DRUNIX network and chaincode setup

Set `DRUNIX_TN` to the DRUNIX repository's `drunix-network/test-network` directory. From that directory, the PledgeRail demo documents the DRUNIX network and channel setup command:

```bash
./network.sh up createChannel -s yugabyte
```

DRUNIX's `network.sh` provides this command and the `deployCC` lifecycle. The PledgeRail chaincode README documents deploying the chaincode from this repository's `chaincode` directory:

```bash
./network.sh deployCC -ccn pledgerail -ccp <PledgeRail-repository>/chaincode -ccl go
```

The deployment used channel `mychannel`, chaincode `pledgerail`, version `1.0`, and sequence `1`. The default organizations are `Org1MSP` and `Org2MSP`. The DRUNIX `scripts/envVar.sh` supplies peer identity and TLS environment variables; the demo selects each organization's peer index 0 (Lite Peer) for its Gateway connection. Ensure the DRUNIX-built `peer` CLI is available on `PATH`; the demo also prepends the `bin` directory beside the test-network directory. DRUNIX provisions the identities and certificates; PledgeRail does not generate or alter them.

The chaincode's roles in the stock two-organization demo are configured by `InitLedger`: Org1 is custodian, price publisher, and network operator; Org2 is lender and UPI issuer. `InitLedger` is a one-time bootstrap. The helper recognizes only the specific already-bootstrapped conflict and stops on other errors.

## PledgeRail Gateway commit-confirm helper

[`network/demo/commit-confirm/main.go`](../network/demo/commit-confirm/main.go) is PledgeRail-specific. It reads the selected identity and TLS root from the DRUNIX environment, restricts its Gateway connection to the Org1 or Org2 Lite Peer endpoint, and asks the Gateway to endorse for `Org1MSP` and `Org2MSP`. Its invocation flags are:

```text
-channel <channel> -chaincode <name> -call-json <JSON payload>
```

For an existing transaction, `-status-txid <transaction-id>` makes a read-only CommitStatus request. The benchmark also uses `-json-result` to emit transaction timing and commit details for its CSV.

For a submitted invocation, the helper gets the transaction ID from the proposal, endorses, submits, then waits up to 60 seconds for Gateway `CommitStatus`. It reports the block and validation code and returns success only for `VALID`. The Go client and protocol dependencies are in the helper's Go module files. No identities, private keys, or TLS certificates are stored in this source directory; the helper reads them from the DRUNIX-configured MSP paths at runtime.

## Source revisions recorded for the benchmark

The benchmark machine report records PledgeRail commit `d2403a9d896d838c4bf46a967326a53c8c257bf6` and DRUNIX commit `8090e0ce58802c8a0f13d23a6abe5a2d35456cc5`. The Phase 5 demo evidence does not record source commit hashes, so its tested revisions are not documented here.

## Ownership boundary

DRUNIX network scripts, Docker services, peer/orderer binaries, certificates, and database configuration remain DRUNIX-managed. PledgeRail-specific additions are the Go Gateway helper, `network/demo/priya-on-drunix.sh`, `bench/drawdown.sh`, and their Go module dependencies. The PledgeRail chaincode remains under `chaincode/`; this deployment work did not change its business logic or private-data implementation.
