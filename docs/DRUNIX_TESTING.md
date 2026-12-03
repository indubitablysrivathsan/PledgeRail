# PledgeRail DRUNIX end-to-end test

The PledgeRail demo is [`network/demo/priya-on-drunix.sh`](../network/demo/priya-on-drunix.sh). It exercises the pledge, price, and credit-line flows against an already-running DRUNIX test network. It uses channel `mychannel` and chaincode `pledgerail` by default.

## Run the demo

From the PledgeRail repository root, set `DRUNIX_TN` to the DRUNIX `drunix-network/test-network` directory and run:

```bash
DRUNIX_TN=/path/to/drunix/drunix-network/test-network \
  bash network/demo/priya-on-drunix.sh
```

The script requires `jq`, Go on `PATH` to build `chaincode/tools/signprice`, and Go 1.26.1 for the Gateway helper. `GO_126` can point to that Go executable if it is not at the script's default location. `CC_NAME` and `CHANNEL_NAME` can override the defaults `pledgerail` and `mychannel`.

On an already-bootstrapped ledger where `RegisterPublisher` is already committed, set `REGISTER_PUBLISHER_TXID` to that existing transaction ID and `REGISTER_PUBLISHER_PUBLIC_KEY` to the matching value in `network/demo/.demo/publisher.pub`. The script checks the match and queries the transaction's commit status instead of submitting a duplicate registration. Do not put the publisher's private key in environment variables or documentation.

## Transaction flow

Amounts in chaincode calls are in paise. The successful Phase 5 evidence records this flow:

| Stage | Action and observed result |
|---|---|
| Initialization | `InitLedger` returned the expected already-bootstrapped conflict; that proposal was not submitted. The script continued only for the exact recognized condition. |
| Publisher registration | Existing `RegisterPublisher` transaction was verified at block 7, `VALID(0)`; no duplicate was submitted. |
| Asset parameters | `SetAssetParams` committed at block 8, `VALID(0)`. |
| Initial price | `SubmitPrice` posted ₹100.00 at block 9, `VALID(0)`. |
| Holding and pledge | `AttestHolding` committed at block 10, `CreatePledge` at block 11, and `ApprovePledge` at block 12; all were `VALID(0)`. |
| Duplicate pledge | The second pledge was rejected during endorsement for insufficient available units (double encumbrance). It was not submitted and therefore has no block validation code. |
| Credit line | `CreateCreditLine` committed at block 13 and `ActivateCreditLine` at block 14; both were `VALID(0)`. |
| Drawdown | ₹1,80,000 `RecordDrawdown` committed at block 15, `VALID(0)`. |
| First price drop and smaller draw | The ₹91.00 `SubmitPrice` committed at block 16. A further ₹500 drawdown committed at block 17. Both were `VALID(0)`. |
| Payment refusal | A ₹30,000 drawdown was rejected during endorsement because it exceeded available drawing power. It was not submitted. After the price fell to ₹85.00 (block 18, `VALID(0)`), another drawdown was rejected because the line was in `MARGIN_CALL`; it was not submitted. |
| Margin call | `RevalueCreditLine` committed at block 19, `VALID(0)`. |
| Repayment | `RecordRepayment` committed at block 20, `VALID(0)`. |

Final read-only checks in the evidence reported line `line-143016` as `ACTIVE` and `HEALTHY`, with ₹2,00,000 sanctioned, ₹1,30,500 drawn, ₹1,70,000 drawing power, and ₹39,500 available. The pledged position had zero available units. The final submitted price was ₹85.00.

## Commit confirmation and expected rejections

The helper in [`network/demo/commit-confirm/`](../network/demo/commit-confirm/main.go) confirms each submitted transaction with Gateway `CommitStatus` and checks its validation status. A successful submit response by itself is not considered a commit. The helper logs the transaction ID, block number, and validation code; after a submitted transaction is `VALID`, the script may proceed to the next write. Expected endorsement rejections are not submitted and are handled separately before the script continues.

The demo does not use peer CLI `--waitForEvent`. In this DRUNIX deployment, the Lite Peer `DeliverFiltered` stream used by that option did not return commit events, even though committing peers committed transactions. DRUNIX's Gateway `CommitStatus` path provided the tested confirmation mechanism through the Lite Peer Gateway.

Expected business rejections are distinct from infrastructure failures:

- Duplicate pledge and payment-limit/margin-call rejections occur during endorsement and are not committed transactions. The script expects the helper's chaincode-rejection exit status for these cases.
- Connection, endorsement infrastructure, submission, commit-status timeout, unexpected validation code, and malformed query responses are failures. The script stops rather than labeling them as expected business outcomes.
- `InitLedger` is a special one-time case: only the exact already-bootstrapped response is accepted as a continuation condition.

The successful Phase 5 run record reports exit status 0. Its evidence also notes transient JSON parse errors in intermediate display-only line queries; final read-only ledger checks succeeded. `show_line` was subsequently hardened to stop if a query or JSON parse fails, but that post-run display-only hardening was not rerun as part of the recorded successful demo. Phase 5 evidence does not record source commit hashes.
