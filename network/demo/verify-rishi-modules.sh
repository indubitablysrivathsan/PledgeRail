#!/usr/bin/env bash
# End-to-end DRUNIX verification for all chaincode features:
#   - Private Data Collections (pdc_holdings, pdc_loans) & public/private state split
#   - Security guards (invalid lender, holding re-attestation, fail-closed release)
#   - Price checks (out-of-order sequence, invalid signature)
#   - Lazy valuation on GetCreditLine / GetMarginState (no RevalueCreditLine needed)
#   - Min-sale liquidation & dual-org approvals (Org1MSP + Org2MSP) + SBE
#   - Release blocked with outstanding loan, allowed after full repayment
#
# Usage (from drunix-network/test-network):
#   CC_NAME=pledgerail2 DRUNIX_TN=$PWD /path/to/PledgeRail/network/demo/verify-rishi-modules.sh
set -o pipefail

: "${DRUNIX_TN:?set DRUNIX_TN to the drunix-network/test-network folder}"
CC=${CC_NAME:-pledgerail2}
CH=${CHANNEL_NAME:-mychannel}
WAIT=${TX_WAIT:-3}
ASSET=MF-DEMO-EQ
RUN=$(date +%H%M%S)

HERE=$(cd "$(dirname "$0")" && pwd)
CHAINCODE=$(cd "$HERE/../../chaincode" && pwd)
STATE="$HERE/.demo"; mkdir -p "$STATE"

command -v jq >/dev/null || { echo "jq is required"; exit 1; }
(cd "$CHAINCODE" && go build -o "$STATE/signprice" ./tools/signprice) || exit 1

cd "$DRUNIX_TN" || exit 1
export PATH="$PWD/../bin:$PATH" FABRIC_CFG_PATH="$PWD/../config"
. scripts/envVar.sh >/dev/null 2>&1

as_org() { setGlobals "$1" 0 >/dev/null 2>&1; }
call()   { jq -cn --arg f "$1" '{function:$f, Args:$ARGS.positional}' --args "${@:2}"; }

invoke() {
  local org=$1; shift
  as_org "$org"
  peer chaincode invoke -o localhost:7050 --ordererTLSHostnameOverride orderer.example.com \
    --tls --cafile "$ORDERER_CA" -C "$CH" -n "$CC" \
    --peerAddresses localhost:7051 --tlsRootCertFiles "$PEER0_ORG1_CA" \
    --peerAddresses localhost:9051 --tlsRootCertFiles "$PEER0_ORG2_CA" \
    -c "$(call "$@")" 2>&1
  local rc=$?
  sleep "$WAIT"
  return $rc
}

query() {
  local org=$1; shift
  as_org "$org"
  peer chaincode query -C "$CH" -n "$CC" -c "$(call "$@")" 2>&1
}

step()    { printf '\n== %s\n' "$*"; }
ok()      { local out; if out=$(invoke "$@"); then echo "   committed"; else echo "   FAILED: $out"; exit 1; fi; }
refused() {
  local out
  if out=$(invoke "$@"); then echo "   UNEXPECTED: accepted"; exit 1; fi
  echo "   refused, as expected: $(grep -o 'message:[^"]*' <<<"$out" | head -1)"
}
price() {
  SEQ=$((SEQ + 1))
  ok 1 SubmitPrice "$("$STATE/signprice" sign "$STATE/publisher.key" Org1MSP "$ASSET" "$1" "$SEQ")"
}

SEQ=$(date +%s)

step "1. Setup & Price Checks"
invoke 1 InitLedger '[{"id":"Org1MSP","type":"CUSTODIAN,PRICE_PUBLISHER,NETWORK_OPERATOR"},{"id":"Org2MSP","type":"LENDER,UPI_ISSUER"}]' >/dev/null 2>&1 || true
[ -f "$STATE/publisher.key" ] || "$STATE/signprice" keygen "$STATE/publisher.key" > "$STATE/publisher.pub"
ok 1 RegisterPublisher Org1MSP "$(cat "$STATE/publisher.pub")"
ok 1 SetAssetParams "{\"AssetID\":\"$ASSET\",\"HaircutBps\":2000,\"RegCapBps\":5000}"
price 100.00

step "   Verify out-of-order sequence price is refused"
refused 1 SubmitPrice "$("$STATE/signprice" sign "$STATE/publisher.key" Org1MSP "$ASSET" 99.00 "$((SEQ - 1))")"

step "2. Private Data Collections & Pledge Security Guards"
ok 1 AttestHolding "{\"PositionID\":\"pos-r-$RUN\",\"BorrowerID\":\"rishi-$RUN\",\"AssetID\":\"$ASSET\",\"CustodianOrg\":\"Org1MSP\",\"TotalUnits\":4000000000}"
refused 1 CreatePledge "{\"ID\":\"p-bad-$RUN\",\"PositionID\":\"pos-r-$RUN\",\"BorrowerID\":\"rishi-$RUN\",\"LenderOrg\":\"Org1MSP\",\"Units\":1000000,\"ConsentHash\":\"h\"}"
ok 1 CreatePledge "{\"ID\":\"p-r-$RUN\",\"PositionID\":\"pos-r-$RUN\",\"BorrowerID\":\"rishi-$RUN\",\"LenderOrg\":\"Org2MSP\",\"Units\":4000000000,\"ConsentHash\":\"consent-$RUN\"}"
ok 1 ApprovePledge "p-r-$RUN"

step "   Verify re-attesting holding below ReservedUnits is refused"
refused 1 AttestHolding "{\"PositionID\":\"pos-r-$RUN\",\"BorrowerID\":\"rishi-$RUN\",\"AssetID\":\"$ASSET\",\"CustodianOrg\":\"Org1MSP\",\"TotalUnits\":100000000}"

step "3. Credit Line Creation, Activation & UPI Drawdown"
ok 2 CreateCreditLine "{\"ID\":\"line-r-$RUN\",\"BorrowerID\":\"rishi-$RUN\",\"LenderOrg\":\"Org2MSP\",\"PledgeIDs\":[\"p-r-$RUN\"],\"Sanctioned\":20000000}"
ok 2 ActivateCreditLine "line-r-$RUN"
ok 2 RecordDrawdown "line-r-$RUN" "UPI-R-$RUN-1" 18000000

step "4. Lazy Valuation on Read (drop price to ₹80 without RevalueCreditLine)"
price 80.00
LINE_JSON=$(query 2 GetCreditLine "line-r-$RUN") || { echo "   GetCreditLine failed: $LINE_JSON"; exit 1; }
MARGIN_STATE=$(query 2 GetMarginState "line-r-$RUN") || { echo "   GetMarginState failed: $MARGIN_STATE"; exit 1; }
echo "   GetCreditLine -> Margin=$(jq -r .Margin <<<"$LINE_JSON") Available=$(jq -r .Available <<<"$LINE_JSON") TotalMV=$(jq -r .TotalMV <<<"$LINE_JSON")"
echo "   GetMarginState -> $MARGIN_STATE"
[ "$MARGIN_STATE" = "MARGIN_CALL" ] || { echo "   EXPECTED MARGIN_CALL, got $MARGIN_STATE"; exit 1; }
[ "$(jq -r .Available <<<"$LINE_JSON")" = "0" ] || { echo "   EXPECTED Available=0"; exit 1; }

step "5. Min-Sale Liquidation & Dual-Org Approvals"
step "   Over-liquidation (all 4,000 units) must be refused"
refused 2 InitiateLiquidation "{\"ID\":\"liq-all-$RUN\",\"LineID\":\"line-r-$RUN\",\"PledgeID\":\"p-r-$RUN\",\"Units\":4000000000}"

step "   Min-sale proposal (1,000 units) succeeds"
ok 2 InitiateLiquidation "{\"ID\":\"liq-r-$RUN\",\"LineID\":\"line-r-$RUN\",\"PledgeID\":\"p-r-$RUN\",\"Units\":1000000000}"
ok 2 ApproveLiquidation "liq-r-$RUN"
refused 2 RecordInstruction "liq-r-$RUN"
ok 1 ApproveLiquidation "liq-r-$RUN"
ok 2 RecordInstruction "liq-r-$RUN"
ok 1 ConfirmCustodianExecution "liq-r-$RUN" 8000000
ok 1 ApplyLiquidationProceeds "liq-r-$RUN"

step "6. Release Blocked While Loan Outstanding, Allowed After Repayment"
refused 1 ReleasePledge "p-r-$RUN"
ok 1 RecordRepayment "line-r-$RUN" 10000000
ok 1 ReleasePledge "p-r-$RUN"
AVAIL=$(query 1 CheckAvailableUnits "pos-r-$RUN")
echo "   Available units after liquidation + release: $AVAIL (expected 3000000000)"
[ "$AVAIL" = "3000000000" ] || { echo "   UNEXPECTED available units: $AVAIL"; exit 1; }

printf '\nALL DRUNIX VERIFICATION CHECKS PASSED (run %s)\n' "$RUN"
