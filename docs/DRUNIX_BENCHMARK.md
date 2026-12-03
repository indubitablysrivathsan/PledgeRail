# PledgeRail DRUNIX drawdown benchmark

[`bench/drawdown.sh`](../bench/drawdown.sh) runs a fixed workload of 200 sequential `RecordDrawdown` transactions against the existing DRUNIX deployment, channel `mychannel`, chaincode `pledgerail`, and credit line `line-143016`.

## Run

From the PledgeRail repository root:

```bash
./bench/drawdown.sh
```

The script defaults `DRUNIX_ROOT` to the local DRUNIX checkout and derives `DRUNIX_TN` and the built peer binary path from it. These can be overridden with `DRUNIX_ROOT`, `DRUNIX_TN`, and `PEER_BIN`. `GO_126` can override the Go 1.26.1 executable path. The script requires `jq`, Python 3, Docker, and the DRUNIX test-network scripts and peer binary.

Before sending writes it checks that the committed definition is version 1.0, sequence 1; that `pledgerail` is installed on the Org2 Lite Peer; and that the existing line is `ACTIVE` and `HEALTHY` with enough available capacity. It does not reset the network or create a new line. A unique UPI reference is generated per call. If a transaction does not receive a confirmed `VALID` status, the script records the outcome and stops before submitting the next transaction.

The amount is fixed at **1 paise per transaction**, the smallest positive amount accepted by the existing `RecordDrawdown` implementation. The 200 successful calls therefore record ₹2 total. This is a minimum-value sequential workload; it is not a test of 200 ₹500 payments or other larger payment amounts.

## Measurement and output

The Go helper captures the start time immediately before `SubmitWithContext` and the commit time when Gateway `CommitStatus` returns. Per-transaction latency is submit-to-confirmed-commit, in milliseconds. The CSV includes transaction index, transaction ID, block number, validation code and name, start/submit/commit timestamps, latency, result, and error. The script writes timestamped CSV, summary, machine report, and complete log files to `bench/results/`; it refuses to overwrite files with the same timestamped names.

This latency includes endorsement-to-submit preparation boundaries as represented by the submit timestamp, network transport, ordering, orderer batching, peer validation/commit, and Gateway commit-status delivery. It is **not pure chaincode execution time**. Throughput uses valid commits divided by total loop duration, including the sequential helper/submit/confirmation cycle.

## Recorded result: 2026-12-03

| Measure | Result |
|---|---:|
| Attempted | 200 |
| Successful `VALID(0)` commits | 200 |
| Failed or uncommitted | 0 |
| Average latency | 2,069.380 ms |
| Median latency | 2,061.131 ms |
| p95 latency, nearest-rank method | 2,080.197 ms |
| Minimum latency | 2,052.094 ms |
| Maximum latency | 2,468.932 ms |
| Total benchmark duration | 535.629 s |
| Throughput | 0.373393 valid transactions/s |

The recorded run used blocks 21–220. The line remained `ACTIVE` and `HEALTHY`; 200 one-paise draws increased its drawn amount by 200 paise and left ₹39,498 available.

### Machine and orderer configuration

The machine report records an Intel Core i5-5200U CPU, 4 logical CPUs, 15.53 GiB RAM, 85 GB available disk, Docker 26.1.3, and Go 1.26.1. The tested PledgeRail commit was `d2403a9d896d838c4bf46a967326a53c8c257bf6`; the tested DRUNIX commit was `8090e0ce58802c8a0f13d23a6abe5a2d35456cc5`.

The recorded orderer batching settings were `BatchTimeout: 2s`, `MaxMessageCount: 5000`, `AbsoluteMaxBytes: 99 MB`, and `PreferredMaxBytes: 90 MB`. The 2-second batch timeout is a material contributor to the observed sequential latency.

## Interpretation limits

This is a sequential, single-line, single-node-machine run with a minimum-value drawdown. It intentionally sends no concurrent transactions and waits for each commit before starting the next, so its throughput does not represent maximum parallel capacity. The results also include the configured orderer batching delay and Gateway commit-status path; they should be described as end-to-end submit-to-commit measurements for this deployment, not chaincode execution benchmarks.
