#!/usr/bin/env bash
set -Eeuo pipefail

# Sequential minimum-value latency benchmark for the existing DRUNIX line.
# RecordDrawdown's amount is denominated in paise; its smallest valid amount is 1.
COUNT=200
CHANNEL=mychannel
CHAINCODE=pledgerail
LINE_ID=line-143016
AMOUNT_PAISE=1
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/.." && pwd)
DRUNIX_ROOT=${DRUNIX_ROOT:-$HOME/PledgeRail-work/drunix}
DRUNIX_TN=${DRUNIX_TN:-$DRUNIX_ROOT/drunix-network/test-network}
PEER_BIN=${PEER_BIN:-$DRUNIX_ROOT/build/bin/peer}
GO_126=${GO_126:-$(command -v go)}
HELPER_SRC="$ROOT/network/demo/commit-confirm"
STATE="$ROOT/network/demo/.demo"
STAMP=$(date +%Y%m%d-%H%M%S%z)
RESULTS="$HERE/results"
CSV="$RESULTS/drawdown-$STAMP.csv"
SUMMARY="$RESULTS/drawdown-$STAMP-summary.txt"
MACHINE="$RESULTS/drawdown-$STAMP-machine.txt"
LOG="$RESULTS/drawdown-$STAMP.log"
mkdir -p "$RESULTS" "$STATE"
for path in "$CSV" "$SUMMARY" "$MACHINE" "$LOG"; do
  [[ ! -e "$path" ]] || { echo "Refusing to overwrite $path" >&2; exit 1; }
done
exec > >(tee -a "$LOG") 2>&1

fail() { echo "ERROR: $*" >&2; exit 1; }
[[ -d "$DRUNIX_TN" ]] || fail "DRUNIX test-network not found: $DRUNIX_TN"
[[ -x "$PEER_BIN" ]] || fail "DRUNIX peer binary not executable: $PEER_BIN"
[[ -x "$GO_126" ]] || fail "Go executable not found or not executable: $GO_126"
command -v jq >/dev/null || fail "jq is required"
command -v python3 >/dev/null || fail "python3 is required to calculate summary statistics"

echo "Benchmark start: $(date --iso-8601=ns)"
echo "Scope: $COUNT sequential RecordDrawdown calls; amount=$AMOUNT_PAISE paise each; line=$LINE_ID"
echo "Building/testing Gateway helper with $GO_126"
GOCACHE=${GOCACHE:-$STATE/go-cache}
(cd "$HELPER_SRC" && GOCACHE="$GOCACHE" "$GO_126" test ./... && GOCACHE="$GOCACHE" "$GO_126" build -o "$STATE/commit-confirm-bench" .)

export PATH="$(dirname "$PEER_BIN"):$PATH"
export FABRIC_CFG_PATH="$DRUNIX_TN/../config"
cd "$DRUNIX_TN"
OVERRIDE_ORG=${OVERRIDE_ORG:-}
VERBOSE=${VERBOSE:-false}
. scripts/envVar.sh >/dev/null 2>&1 || fail "could not load DRUNIX scripts/envVar.sh"
setGlobals 2 0 >/dev/null

echo "Checking chaincode definition, installed Lite peer and active line before writes."
committed=$("$PEER_BIN" lifecycle chaincode querycommitted --channelID "$CHANNEL" --name "$CHAINCODE") || fail "querycommitted failed"
printf '%s\n' "$committed"
grep -Eq 'Version: 1\.0([,[:space:]]|$)' <<<"$committed" || fail "expected chaincode version 1.0 not found"
grep -Eq 'Sequence: 1([,[:space:]]|$)' <<<"$committed" || fail "expected chaincode sequence 1 not found"
installed=$("$PEER_BIN" lifecycle chaincode queryinstalled) || fail "queryinstalled failed for Org2 Lite Peer"
grep -q 'pledgerail' <<<"$installed" || fail "pledgerail package not shown installed on Org2 Lite Peer"
line_json=$("$PEER_BIN" chaincode query -C "$CHANNEL" -n "$CHAINCODE" -c '{"function":"GetCreditLine","Args":["'"$LINE_ID"'"]}') || fail "GetCreditLine query failed"
echo "Current line state: $line_json"
status=$(jq -er '.Status' <<<"$line_json") || fail "cannot read line Status"
margin=$(jq -er '.Margin' <<<"$line_json") || fail "cannot read line Margin"
available=$(jq -er '.Available' <<<"$line_json") || fail "cannot read line Available"
[[ "$status" == ACTIVE && "$margin" == HEALTHY ]] || fail "benchmark line must be ACTIVE and HEALTHY (got $status/$margin)"
(( available >= COUNT * AMOUNT_PAISE )) || fail "need $((COUNT * AMOUNT_PAISE)) paise, only $available available"
echo "Capacity check: $available paise available; planned draw is $((COUNT * AMOUNT_PAISE)) paise."

PLEDGERAIL_COMMIT=$(git -C "$ROOT" rev-parse HEAD)
DRUNIX_COMMIT=$(git -C "$DRUNIX_ROOT" rev-parse HEAD)
{
  echo "Timestamp: $STAMP"
  echo "PledgeRail commit: $PLEDGERAIL_COMMIT"
  echo "DRUNIX commit: $DRUNIX_COMMIT"
  echo "Kernel: $(uname -a)"
  echo "CPU: $(lscpu | awk -F: '/Model name/ {gsub(/^[ \t]+/,"",$2); print $2; exit}')"
  echo "Logical CPUs: $(nproc)"
  echo "Memory: $(awk '/MemTotal/ {printf "%.2f GiB\n", $2/1048576}' /proc/meminfo)"
  echo "Disk: $(df -h "$ROOT" | awk 'NR==2 {print "size=" $2 ", used=" $3 ", available=" $4}')"
  echo "Go: $("$GO_126" version)"
  echo "Docker: $(docker version --format '{{.Server.Version}}' 2>&1 || true)"
  echo "Orderer batching settings:"
  awk '/BatchTimeout:|MaxMessageCount:|AbsoluteMaxBytes:|PreferredMaxBytes:/ {print FNR ":" $0}' "$DRUNIX_ROOT/drunix-network/config/configtx/configtx.yaml"
} | tee "$MACHINE"

echo 'index,transaction_id,block_number,validation_code,validation_status,start_time_utc,submit_time_utc,commit_time_utc,latency_ms,result,error' > "$CSV"
bench_start_ns=$(date +%s%N)
successes=0
failures=0
for ((i=1; i<=COUNT; i++)); do
  upi_ref="BENCH-$STAMP-$i"
  call_json=$(jq -cn --arg line "$LINE_ID" --arg key "$upi_ref" --argjson amount "$AMOUNT_PAISE" '{function:"RecordDrawdown",Args:[$line,$key,($amount|tostring)]}')
  echo "[$i/$COUNT] submitting $upi_ref"
  if output=$("$STATE/commit-confirm-bench" -channel "$CHANNEL" -chaincode "$CHAINCODE" -call-json "$call_json" -json-result 2>&1); then
    rc=0
  else
    rc=$?
  fi
  printf '%s\n' "$output"
  json=$(sed -n 's/^BENCH_RESULT_JSON=//p' <<<"$output" | tail -n 1)
  if [[ -n "$json" ]]; then
    txid=$(jq -r '.transaction_id // ""' <<<"$json")
    block=$(jq -r '.block_number // ""' <<<"$json")
    code=$(jq -r '.validation_code // ""' <<<"$json")
    validation=$(jq -r '.validation_status // ""' <<<"$json")
    started=$(jq -r '.start_time_utc // ""' <<<"$json")
    submitted=$(jq -r '.submit_time_utc // ""' <<<"$json")
    committed_at=$(jq -r '.commit_time_utc // ""' <<<"$json")
    latency=$(jq -r '.latency_ms // ""' <<<"$json")
    result=$(jq -r '.status // "FAILED"' <<<"$json")
    error=$(jq -r '.error // ""' <<<"$json" | tr ',\r\n' '   ')
  else
    txid= block= code= validation= started= submitted= committed_at= latency=
    result=FAILED
    error='helper returned no machine-readable result'
  fi
  printf '%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s\n' "$i" "$txid" "$block" "$code" "$validation" "$started" "$submitted" "$committed_at" "$latency" "$result" "$error" >> "$CSV"
  if (( rc == 0 )) && [[ "$result" == VALID && "$code" == 0 && -n "$txid" && -n "$block" && -n "$latency" ]]; then
    ((successes+=1))
  else
    ((failures+=1))
    echo "STOP: transaction $i did not receive a confirmed VALID commit; no subsequent transaction will be submitted."
    break
  fi
done
bench_end_ns=$(date +%s%N)
duration_ms=$(( (bench_end_ns - bench_start_ns) / 1000000 ))

python3 - "$CSV" "$SUMMARY" "$COUNT" "$successes" "$failures" "$duration_ms" "$AMOUNT_PAISE" <<'PY'
import csv, datetime, statistics, sys
csv_path, summary_path = sys.argv[1:3]
planned, successes, failures, duration_ms, amount = map(int, sys.argv[3:])
with open(csv_path, newline="") as f:
    rows = list(csv.DictReader(f))
latencies = [float(r["latency_ms"]) for r in rows if r["result"] == "VALID" and r["latency_ms"]]
ordered = sorted(latencies)
p95 = ordered[max(0, __import__("math").ceil(.95 * len(ordered)) - 1)] if ordered else None
duration_s = duration_ms / 1000
lines = [
    "PledgeRail DRUNIX sequential drawdown benchmark",
    f"Completed at UTC: {datetime.datetime.now(datetime.timezone.utc).isoformat()}",
    f"Planned transactions: {planned}", f"Attempted transactions: {len(rows)}",
    f"Successful VALID commits: {successes}", f"Failed/uncommitted: {failures}",
    f"Drawdown per transaction: {amount} paise",
    f"Successful transaction value: {successes * amount} paise",
    f"Total benchmark duration: {duration_s:.3f} seconds",
    f"Throughput: {successes / duration_s:.6f} valid transactions/second" if duration_s else "Throughput: n/a",
    "Latency definition: helper SubmitWithContext start through Gateway CommitStatus VALID response.",
    "This includes submit/network/orderer batching/commit-status delivery delay; it is not pure chaincode execution time.",
    "Orderer BatchTimeout is recorded in the machine report and contributes to observed latency.",
]
for label, value in (("Average", statistics.mean(latencies) if latencies else None),
                     ("Median", statistics.median(latencies) if latencies else None),
                     ("p95 (nearest rank)", p95), ("Minimum", min(latencies) if latencies else None),
                     ("Maximum", max(latencies) if latencies else None)):
    lines.append(f"{label} submit-to-commit latency: {value:.3f} ms" if value is not None else f"{label} submit-to-commit latency: n/a")
with open(summary_path, "x") as f:
    f.write("\n".join(lines) + "\n")
print("\n".join(lines))
PY

echo "CSV: $CSV"
echo "Summary: $SUMMARY"
echo "Machine report: $MACHINE"
echo "Complete log: $LOG"
[[ $successes -eq $COUNT && $failures -eq 0 ]] || exit 1
echo "Benchmark completed: all $COUNT transactions committed VALID."
