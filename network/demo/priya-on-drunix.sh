#!/usr/bin/env bash
# Priya's demo on the DRUNIX test network, using the peer CLI.
#
#   pledge ₹4,00,000 of fund units -> double pledge refused -> ₹2,00,000 line on UPI
#   -> spend ₹1,80,000 -> fund falls 9% -> ₹30,000 payment refused with NO revaluation
#   transaction -> falls further -> margin call, every payment refused -> repay -> healthy
#
# Before running:
#   1. In the DRUNIX test network:  ./network.sh up createChannel -s yugabyte
#   2. Deploy:  ./network.sh deployCC -ccn pledgerail -ccp <repo>/chaincode -ccl go -cccg <repo>/chaincode/collections_config.json
#   3. From anywhere:  DRUNIX_TN=<path to drunix/drunix-network/test-network> ./priya-on-drunix.sh
#
# Roles on the stock two-organisation network:
#   Org1MSP = custodian, price publisher, network operator
#   Org2MSP = lender and UPI issuer
# Peer index 0 is each org's Lite Peer (localhost:7051 and :9051), which endorses.
set -o pipefail

: "${DRUNIX_TN:?set DRUNIX_TN to the drunix-network/test-network folder}"
CC=${CC_NAME:-pledgerail}
CH=${CHANNEL_NAME:-mychannel}
WAIT=${TX_WAIT:-3}            # seconds to let each block commit before the next step
ASSET=MF-DEMO-EQ
RUN=$(date +%H%M%S)           # fresh IDs on every run, so the script can be re-run

HERE=$(cd "$(dirname "$0")" && pwd)
CHAINCODE=$(cd "$HERE/../../chaincode" && pwd)
STATE="$HERE/.demo"; mkdir -p "$STATE"

command -v jq >/dev/null || { echo "jq is required"; exit 1; }
(cd "$CHAINCODE" && go build -o "$STATE/signprice" ./tools/signprice) || exit 1

cd "$DRUNIX_TN" || exit 1
export PATH="$PWD/../bin:$PATH" FABRIC_CFG_PATH="$PWD/../config"
. scripts/envVar.sh >/dev/null 2>&1     # ORDERER_CA, PEER0_ORG1_CA, PEER0_ORG2_CA, setGlobals

as_org() { setGlobals "$1" 0 >/dev/null 2>&1; }
call()   { jq -cn --arg f "$1" '{function:$f, Args:$ARGS.positional}' --args "${@:2}"; }

invoke() {   # invoke <org> <function> [args...]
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

query() {    # query <org> <function> [args...]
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
show_line() {
  query 2 GetCreditLine "line-$RUN" | jq -r '"   drawn ₹\(.Drawn/100)  available ₹\(.Available/100)  LTV \(.LTVBps/100)%  state \(.Margin)"'
}
price() {    # price <rupees>
  SEQ=$((SEQ + 1))
  ok 1 SubmitPrice "$("$STATE/signprice" sign "$STATE/publisher.key" Org1MSP "$ASSET" "$1" "$SEQ")"
}

SEQ=$(date +%s)   # sequences only need to increase, also across runs

step "Setup: register the two organisations (first run only)"
out=$(invoke 1 InitLedger '[{"id":"Org1MSP","type":"CUSTODIAN,PRICE_PUBLISHER,NETWORK_OPERATOR"},{"id":"Org2MSP","type":"LENDER,UPI_ISSUER"}]') \
  && echo "   committed" || echo "   already set up"
[ -f "$STATE/publisher.key" ] || "$STATE/signprice" keygen "$STATE/publisher.key" > "$STATE/publisher.pub"
ok 1 RegisterPublisher Org1MSP "$(cat "$STATE/publisher.pub")"
ok 1 SetAssetParams "{\"AssetID\":\"$ASSET\",\"HaircutBps\":2000,\"RegCapBps\":5000}"

step "Price publisher posts ₹100.00 for $ASSET"
price 100.00

step "Custodian attests Priya's 4,000 units (₹4,00,000)"
ok 1 AttestHolding "{\"PositionID\":\"pos-$RUN\",\"BorrowerID\":\"priya-$RUN\",\"AssetID\":\"$ASSET\",\"CustodianOrg\":\"Org1MSP\",\"TotalUnits\":4000000000}"

step "Priya pledges all 4,000 units to the lender; custodian approves"
ok 1 CreatePledge "{\"ID\":\"p-$RUN\",\"PositionID\":\"pos-$RUN\",\"BorrowerID\":\"priya-$RUN\",\"LenderOrg\":\"Org2MSP\",\"Units\":4000000000,\"ConsentHash\":\"consent-$RUN\"}"
ok 1 ApprovePledge "p-$RUN"

step "Someone tries to pledge the same units again"
refused 1 CreatePledge "{\"ID\":\"dup-$RUN\",\"PositionID\":\"pos-$RUN\",\"BorrowerID\":\"priya-$RUN\",\"LenderOrg\":\"Org2MSP\",\"Units\":1000000,\"ConsentHash\":\"consent-dup\"}"

step "Lender opens a ₹2,00,000 credit line on UPI"
ok 2 CreateCreditLine "{\"ID\":\"line-$RUN\",\"BorrowerID\":\"priya-$RUN\",\"LenderOrg\":\"Org2MSP\",\"PledgeIDs\":[\"p-$RUN\"],\"Sanctioned\":20000000}"
ok 2 ActivateCreditLine "line-$RUN"
show_line

step "Priya pays ₹1,80,000 over UPI"
ok 2 RecordDrawdown "line-$RUN" "UPI$RUN-1" 18000000
show_line

step "Crash: the fund falls 9% to ₹91.00 (no revaluation transaction is sent)"
price 91.00
step "Priya tries to pay ₹30,000"
refused 2 RecordDrawdown "line-$RUN" "UPI$RUN-2" 3000000
step "A ₹500 payment still fits the new limit"
ok 2 RecordDrawdown "line-$RUN" "UPI$RUN-3" 50000
show_line

step "The fund falls further, to ₹85.00"
price 85.00
step "Any payment is now refused"
refused 2 RecordDrawdown "line-$RUN" "UPI$RUN-4" 10000
step "Lender records the margin call"
ok 2 RevalueCreditLine "line-$RUN"
show_line

step "Priya repays ₹50,000"
ok 1 RecordRepayment "line-$RUN" 5000000
show_line

printf '\nDone. Line ID: line-%s\n' "$RUN"
