#!/usr/bin/env bash
#
# Install (or update) a PledgeRail instance on homeserver.
#
#   sudo bash /home/abhijith/pledgerail/deploy/homeserver/install.sh                         # mock ledger
#   sudo bash /home/abhijith/pledgerail2/deploy/homeserver/install.sh --instance pledgerail2 # DRUNIX
#
# Two instances, fully separate (code folder, database, settings, services, nginx site, URL):
#
#   instance      URL                                     ledger                       ports
#   pledgerail    https://pledgerail-drunix.abhijith-sriram.in   in-process mock ledger       8130 8131 8132
#   pledgerail2   https://pledgerail2.abhijith-sriram.in  the DRUNIX test network      8133 8134 8135
#                                                         (~/drunix, chaincode pledgerail-live)
#
# Ports are nginx (the tunnel's target), Go API, risk engine; all loopback-only.
#
# Idempotent: safe to re-run, and re-running IS the update path (it rebuilds the API, the risk
# engine's venv and the website from the checked-out code, and restarts the services).
#
# Getting code onto the server (the GitHub repo is private and the server holds no GitHub
# credentials): ~/<instance> is a plain git repo with receive.denyCurrentBranch=updateInstead, so
# from a machine that can pull from GitHub:
#
#   git push ssh://abhijith@192.168.1.19/home/abhijith/<instance> <branch>
#   ssh -t abhijith@192.168.1.19 "sudo bash ~/<instance>/deploy/homeserver/install.sh --instance <instance>"
#
# What it touches, per instance (<i> = instance name):
#   PostgreSQL               one role and one database, both called <i>
#   /etc/<i>.env             secrets + settings, generated once (secrets are never overwritten)
#   /etc/systemd/system/<i>-api.service and <i>-risk.service   (rendered from *.service.in)
#   /etc/nginx/sites-available/<i>         (+ symlink in sites-enabled; from site.nginx.conf.in)
#   /etc/cloudflared/config.yml            ONE ingress rule added, backed up first
#   /var/www/<i>             the built website (nginx cannot read /home/abhijith)
#   /srv/nas/<i>             the risk engine's SQLite files
#
# Build tools: Go comes from /home/abhijith/.local/go (no system Go on this box), node/npm and
# python3 from the system.
#
# Ledger:
#   mock    the in-process mock ledger; its state is snapshotted into PostgreSQL.
#   drunix  every write is a chaincode transaction on the DRUNIX test network running in Docker on
#           this machine (see deploy/homeserver/DRUNIX.md). PostgreSQL holds the read model.
# Demo data is seeded once, on an empty database (on DRUNIX that is ~100 ledger transactions,
# about five minutes).
#
# Options:
#   --instance NAME     pledgerail (default) or pledgerail2
#   --reset-demo-data   start the demo over: dump the database to <data dir>/backups, drop it, and
#                       re-seed it (also clears the risk engine's stored price ticks). Needed to
#                       pick up seed changes, because the seed only ever fills an EMPTY database.
#                       On DRUNIX the old ledger state cannot be dropped, so this also needs
#   --chaincode NAME    a freshly deployed chaincode to use from now on (drunix instances only).

set -euo pipefail

INSTANCE=pledgerail
RESET_DEMO=0
NEW_CHAINCODE=""
while [ $# -gt 0 ]; do
    case "$1" in
        --instance) INSTANCE="${2:-}"; shift 2 ;;
        --reset-demo-data) RESET_DEMO=1; shift ;;
        --chaincode) NEW_CHAINCODE="${2:-}"; shift 2 ;;
        *) printf 'unknown option: %s\n' "$1" >&2; exit 2 ;;
    esac
done

case "$INSTANCE" in
    pledgerail)  HOSTNAME_FQDN=pledgerail-drunix.abhijith-sriram.in; WEB_PORT=8130; API_PORT=8131; RISK_PORT=8132; LEDGER=mock ;;
    pledgerail2) HOSTNAME_FQDN=pledgerail2.abhijith-sriram.in;       WEB_PORT=8133; API_PORT=8134; RISK_PORT=8135; LEDGER=drunix ;;
    *) printf 'unknown instance: %s (pledgerail or pledgerail2)\n' "$INSTANCE" >&2; exit 2 ;;
esac

APP_USER=abhijith
APP_DIR=/home/abhijith/$INSTANCE
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
GO_BIN=/home/abhijith/.local/go/bin/go
ENV_FILE=/etc/$INSTANCE.env
DATA_DIR=/srv/nas/$INSTANCE
WEB_ROOT=/var/www/$INSTANCE
DB_NAME=$INSTANCE
DB_USER=$INSTANCE
API_UNIT=$INSTANCE-api
RISK_UNIT=$INSTANCE-risk
CF_CONFIG=/etc/cloudflared/config.yml
TUNNEL_ID=6d4003bd-0238-4a7b-bce4-96b9e51174a0
DRUNIX_TN=/home/abhijith/drunix/drunix-network/test-network
DEFAULT_CHAINCODE=pledgerail-live

say()  { printf '\n\033[1;36m==> %s\033[0m\n' "$*"; }
warn() { printf '\033[1;33mWARNING: %s\033[0m\n' "$*"; }
die()  { printf '\n\033[1;31mFAILED: %s\033[0m\n' "$*" >&2; exit 1; }

[ "$(id -u)" -eq 0 ] || die "run this with sudo"
[ -d "$APP_DIR/backend" ] && [ -d "$APP_DIR/frontend" ] && [ -d "$APP_DIR/risk-engine" ] ||
    die "$APP_DIR is not a PledgeRail checkout -- push the repo there first (see the top of this script)"
[ -z "$NEW_CHAINCODE" ] || [ "$LEDGER" = drunix ] || die "--chaincode is only for DRUNIX instances"

rand_hex() { python3 -c "import secrets; print(secrets.token_hex($1))"; }
rand_b64() { python3 -c "import base64, secrets; print(base64.b64encode(secrets.token_bytes($1)).decode())"; }
port_busy() { ss -ltnH "( sport = :$1 )" 2>/dev/null | grep -q .; }
# A port in use is fine if it is ours (re-run); anything else holding it is a conflict.
need_port() { # port unit
    if port_busy "$1" && ! systemctl is-active --quiet "$2"; then
        die "port $1 is already in use by something that is not $2 -- pick another port"
    fi
}
# render TEMPLATE: fill in this instance's values.
render() {
    sed -e "s|@INSTANCE@|$INSTANCE|g" -e "s|@APP_DIR@|$APP_DIR|g" -e "s|@DATA_DIR@|$DATA_DIR|g" \
        -e "s|@WEB_ROOT@|$WEB_ROOT|g" -e "s|@HOSTNAME@|$HOSTNAME_FQDN|g" -e "s|@LEDGER@|$LEDGER|g" \
        -e "s|@WEB_PORT@|$WEB_PORT|g" -e "s|@API_PORT@|$API_PORT|g" -e "s|@RISK_PORT@|$RISK_PORT|g" "$1"
}

say "Instance $INSTANCE ($LEDGER ledger) -> https://$HOSTNAME_FQDN"

# ------------------------------------------------------------ 0. pre-flight
say "Pre-flight"
need_port "$WEB_PORT" nginx
need_port "$API_PORT" "$API_UNIT"
need_port "$RISK_PORT" "$RISK_UNIT"
[ -x "$GO_BIN" ] || die "no Go toolchain at $GO_BIN"
command -v node >/dev/null && command -v npm >/dev/null || die "node/npm are needed to build the website"
python3 -m venv --help >/dev/null 2>&1 || die "python3 venv support is missing (apt install python3-venv)"
command -v nginx >/dev/null || die "nginx is not installed"
command -v psql  >/dev/null || die "postgresql is not installed"
if [ "$LEDGER" = drunix ]; then
    [ -d "$DRUNIX_TN/organizations/peerOrganizations" ] || die "no DRUNIX test network at $DRUNIX_TN (see deploy/homeserver/DRUNIX.md)"
    for c in lp1.org1 lp1.org2 cp.org1 cp.org2 orderer.example.com; do
        [ "$(docker inspect -f '{{.State.Running}}' "$c" 2>/dev/null)" = true ] || die "DRUNIX container $c is not running (cd $DRUNIX_TN && ./network.sh up)"
    done
fi
# Some steps run as other users (postgres, abhijith) who cannot see the directory this was started
# from; every path below is absolute.
cd /
systemctl is-active --quiet postgresql || systemctl start postgresql
for i in $(seq 1 20); do runuser -u postgres -- pg_isready -q && break; sleep 1; done
runuser -u postgres -- pg_isready -q || die "PostgreSQL is not accepting connections"
echo "ok"

# ------------------------------------------------------------ 1. secrets + settings
say "Settings ($ENV_FILE)"
install -d -m 0755 -o "$APP_USER" -g "$APP_USER" "$DATA_DIR" "$DATA_DIR/risk-engine"
if [ ! -f "$ENV_FILE" ]; then
    printf '%s\n' \
        "# PledgeRail ($INSTANCE) runtime settings, read by $API_UNIT and $RISK_UNIT. Read by systemd," \
        "# which is not a shell: no quotes, no \$substitution. Generated by deploy/homeserver/install.sh." > "$ENV_FILE"
    chown root:root "$ENV_FILE"; chmod 600 "$ENV_FILE"
    echo "created"
fi
env_val() { grep -E "^$1=" "$ENV_FILE" 2>/dev/null | head -1 | cut -d= -f2- || true; }
set_env() { # KEY VALUE: replace the line, or append it
    local tmp; tmp=$(mktemp)
    grep -v -E "^$1=" "$ENV_FILE" > "$tmp" || true
    printf '%s=%s\n' "$1" "$2" >> "$tmp"
    install -m 600 -o root -g root "$tmp" "$ENV_FILE"; rm -f "$tmp"
}
set_env_once() { [ -n "$(env_val "$1")" ] || set_env "$1" "$2"; }

DB_PASSWORD=$(env_val DATABASE_URL | sed -n 's#^postgres://[^:]*:\([^@]*\)@.*#\1#p')
[ -n "$DB_PASSWORD" ] || DB_PASSWORD=$(rand_hex 20)

# secrets: generated once, kept across re-runs
set_env_once JWT_SECRET "$(rand_hex 32)"
set_env_once RISK_ENGINE_SECRET "$(rand_hex 32)"
set_env_once DEMO_PRICE_SIGNING_KEY "$(rand_hex 32)"
# backend
set_env BACKEND_PORT "$API_PORT"
set_env STORE_MODE postgres
set_env DATABASE_URL "postgres://$DB_USER:$DB_PASSWORD@127.0.0.1:5432/$DB_NAME?sslmode=disable"
set_env CORS_ORIGINS "https://$HOSTNAME_FQDN"
set_env LEDGER_ADAPTER_MODE "$LEDGER"
set_env SEED_ON_START false
set_env AUTO_REVALUE_ON_PRICE true
set_env RISK_ENGINE_URL "http://127.0.0.1:$RISK_PORT"
if [ "$LEDGER" = drunix ]; then
    OLD_CHAINCODE=$(env_val DRUNIX_CHAINCODE)
    if [ "$RESET_DEMO" = 1 ] && [ -n "$OLD_CHAINCODE" ] && { [ -z "$NEW_CHAINCODE" ] || [ "$NEW_CHAINCODE" = "$OLD_CHAINCODE" ]; }; then
        die "on DRUNIX the old ledger state stays on chaincode $OLD_CHAINCODE, so a fresh seed needs a fresh chaincode: deploy one (see deploy/homeserver/DRUNIX.md) and pass --chaincode <its name>"
    fi
    set_env DRUNIX_TEST_NETWORK "$DRUNIX_TN"
    set_env DRUNIX_CHANNEL mychannel
    [ -n "$NEW_CHAINCODE" ] && set_env DRUNIX_CHAINCODE "$NEW_CHAINCODE"
    set_env_once DRUNIX_CHAINCODE "$DEFAULT_CHAINCODE"
    set_env DRUNIX_ORG1_PEER localhost:7051
    set_env DRUNIX_ORG2_PEER localhost:9051
    set_env_once DRUNIX_PUBLISHER_SEED "$(rand_b64 32)"
    # The chaincode refuses drawdowns on prices older than 24 h; re-attest prices every 6 h.
    set_env PRICE_HEARTBEAT_MINUTES 360
    echo "DRUNIX chaincode: $(env_val DRUNIX_CHAINCODE)"
fi
# risk engine. csv + no PRICE_HISTORY_FILE = the real market history bundled in
# risk-engine/data/historical_prices.csv (Nifty 50, Sensex, AMFI funds rescaled to the demo assets).
set_env BACKEND_URL "http://127.0.0.1:$API_PORT"
set_env PRICE_PROVIDER csv
set_env PRICE_STORE_PATH "$DATA_DIR/risk-engine/prices.db"
set_env RISK_OUTBOX_PATH "$DATA_DIR/risk-engine/risk_outbox.db"
echo "ok"

# ------------------------------------------------------------ 2. database
say "Database"
db() { runuser -u postgres -- psql -v ON_ERROR_STOP=1 -qtAX "$@"; }
if [ "$(db -c "SELECT 1 FROM pg_roles WHERE rolname='$DB_USER'")" = "1" ]; then
    db -c "ALTER ROLE $DB_USER WITH LOGIN PASSWORD '$DB_PASSWORD'"
else
    db -c "CREATE ROLE $DB_USER WITH LOGIN PASSWORD '$DB_PASSWORD'"
fi
if [ "$RESET_DEMO" = "1" ] && [ "$(db -c "SELECT 1 FROM pg_database WHERE datname='$DB_NAME'")" = "1" ]; then
    say "Resetting the demo data (--reset-demo-data)"
    systemctl stop "$RISK_UNIT" 2>/dev/null || true
    systemctl stop "$API_UNIT" 2>/dev/null || true
    install -d -m 0700 -o root -g root "$DATA_DIR/backups"
    snapshot="$DATA_DIR/backups/pre-reset-$(date -u +%Y%m%d-%H%M%S).dump"
    (umask 077; runuser -u postgres -- pg_dump --format=custom --dbname="$DB_NAME" > "$snapshot")
    pg_restore --list "$snapshot" >/dev/null || die "the database dump is unreadable ($snapshot); nothing was dropped"
    echo "    dump of the old data: $snapshot"
    db -c "DROP DATABASE $DB_NAME WITH (FORCE)"
    rm -f "$DATA_DIR"/risk-engine/*.db "$DATA_DIR"/risk-engine/*.db-*
fi
[ "$(db -c "SELECT 1 FROM pg_database WHERE datname='$DB_NAME'")" = "1" ] || db -c "CREATE DATABASE $DB_NAME OWNER $DB_USER"
echo "role and database ready"

# ------------------------------------------------------------ 3. build the API (as abhijith)
say "API: build (as $APP_USER)"
# Built to a new file and renamed over the old one, so a running binary is never written in place.
runuser -u "$APP_USER" -- env GOTOOLCHAIN=local CGO_ENABLED=0 bash -c "
    set -e
    cd '$APP_DIR/backend'
    '$GO_BIN' build -trimpath -o api.new ./cmd/api
    mv -f api.new api
"
echo "built $APP_DIR/backend/api"

# The API's own CLI, run as abhijith with exactly the service's environment (one KEY=VALUE line of
# the env file per argument, read into an array so nothing is split or glob-expanded).
api_cli() {
    local -a envs
    mapfile -t envs < <(grep -E '^[A-Z_0-9]+=' "$ENV_FILE")
    runuser -u "$APP_USER" -- env -i PATH=/usr/bin:/bin HOME=/home/abhijith "${envs[@]}" "$APP_DIR/backend/api" "$@"
}

# The ledger's state is held by the running API (mock: in memory, snapshotted to the database
# on every change), so the API must not be running while the seed writes.
if systemctl is-active --quiet "$API_UNIT"; then
    systemctl stop "$RISK_UNIT" 2>/dev/null || true
    systemctl stop "$API_UNIT"
fi
say "Database migrations"
api_cli migrate
if [ "$LEDGER" = drunix ]; then
    say "Demo data (only seeds an empty database; on DRUNIX this is ~100 ledger transactions, about 5 minutes)"
else
    say "Demo data (only seeds an empty database)"
fi
api_cli seed | grep -v '"level":"INFO","msg":"http' | tail -n 40

# ------------------------------------------------------------ 4. risk engine venv (as abhijith)
say "Risk engine: virtualenv (as $APP_USER)"
runuser -u "$APP_USER" -- bash -c "
    set -e
    cd '$APP_DIR/risk-engine'
    [ -d .venv ] || python3 -m venv .venv
    .venv/bin/pip install --quiet --upgrade pip
    .venv/bin/pip install --quiet --only-binary=:all: -r '$HERE/risk-engine-requirements.txt'
    .venv/bin/python -c 'import fastapi, uvicorn, pandas, numpy, httpx; print(\"risk engine deps OK\")'
"

# ------------------------------------------------------------ 5. website build (as abhijith)
say "Website: build (as $APP_USER)"
# VITE_API_URL is deliberately EMPTY: frontend/src/lib/api.ts uses ??, so the browser calls /api
# on the same host, which is exactly what nginx serves.
runuser -u "$APP_USER" -- env VITE_API_URL= bash -c "
    cd '$APP_DIR/frontend' &&
    (npm ci --no-audit --no-fund --loglevel=error || npm install --no-audit --no-fund --loglevel=error) &&
    npm run build
"
[ -f "$APP_DIR/frontend/dist/index.html" ] || die "the website build produced no dist/index.html"
if grep -rqs "localhost:8080" "$APP_DIR/frontend/dist"; then
    die "the built website still points at localhost:8080 (VITE_API_URL was not empty)"
fi
rm -rf "$WEB_ROOT"
install -d -m 0755 "$WEB_ROOT"
cp -a "$APP_DIR/frontend/dist/." "$WEB_ROOT/"
chown -R root:root "$WEB_ROOT"
chmod -R a+rX "$WEB_ROOT"
echo "website copied to $WEB_ROOT"

# ------------------------------------------------------------ 6. services
say "Services"
render "$HERE/api.service.in"  > "/etc/systemd/system/$API_UNIT.service"
render "$HERE/risk.service.in" > "/etc/systemd/system/$RISK_UNIT.service"
chmod 0644 "/etc/systemd/system/$API_UNIT.service" "/etc/systemd/system/$RISK_UNIT.service"
systemctl daemon-reload
systemctl enable "$API_UNIT" "$RISK_UNIT" >/dev/null 2>&1
systemctl restart "$API_UNIT"
for i in $(seq 1 30); do curl -fsS -o /dev/null "http://127.0.0.1:$API_PORT/ready" 2>/dev/null && break; sleep 1; done
curl -fsS -o /dev/null "http://127.0.0.1:$API_PORT/ready" ||
    { journalctl -u "$API_UNIT" -n 40 --no-pager; die "the API is not ready on 127.0.0.1:$API_PORT (log above)"; }
echo "API is up on 127.0.0.1:$API_PORT"
if [ "$LEDGER" = drunix ]; then
    # The service runs with IPAddressDeny=any/IPAddressAllow=localhost: prove it still reaches the peers.
    STATUS=$(curl -fsS "http://127.0.0.1:$API_PORT/api/v1/ledger/status" || true)
    echo "$STATUS" | python3 -c 'import json,sys; s=json.load(sys.stdin)["data"]; ok=[p for p in s["peers"] if p["ok"]]; print("DRUNIX: channel %s, chaincode %s, block height %s, %d/%d peers reachable" % (s["channel"], s["chaincode"], s["block_height"], len(ok), len(s["peers"]))); sys.exit(0 if len(ok)==len(s["peers"]) else 1)' ||
        { journalctl -u "$API_UNIT" -n 30 --no-pager; die "the API cannot reach the DRUNIX peers (status: $STATUS)"; }
fi
systemctl restart "$RISK_UNIT"
for i in $(seq 1 30); do curl -fsS -o /dev/null "http://127.0.0.1:$RISK_PORT/health" 2>/dev/null && break; sleep 1; done
curl -fsS -o /dev/null "http://127.0.0.1:$RISK_PORT/health" ||
    { journalctl -u "$RISK_UNIT" -n 40 --no-pager; die "the risk engine is not up on 127.0.0.1:$RISK_PORT (log above)"; }
echo "risk engine is up on 127.0.0.1:$RISK_PORT"

# ------------------------------------------------------------ 7. nginx
say "nginx"
SITE=/etc/nginx/sites-available/$INSTANCE
[ -f "$SITE" ] && cp -a "$SITE" "$SITE.bak.$(date +%Y%m%d-%H%M%S)" || true
render "$HERE/site.nginx.conf.in" > "$SITE"
chmod 0644 "$SITE"
ln -sf "$SITE" "/etc/nginx/sites-enabled/$INSTANCE"
if ! nginx -t; then
    rm -f "/etc/nginx/sites-enabled/$INSTANCE"
    die "nginx rejected the config -- the new site was disabled, nothing else changed"
fi
systemctl reload nginx || systemctl restart nginx
sleep 1
HOSTHDR="Host: $HOSTNAME_FQDN"
curl -fsS -o /dev/null -H "$HOSTHDR" "http://127.0.0.1:$WEB_PORT/" || die "nginx is not serving the website on 127.0.0.1:$WEB_PORT"
CODE=$(curl -s -o /dev/null -w '%{http_code}' -H "$HOSTHDR" "http://127.0.0.1:$WEB_PORT/api/v1/auth/me" || true)
[ "$CODE" = "401" ] || die "nginx -> API answered $CODE on /api/v1/auth/me, expected 401"
echo "nginx is serving the website and the API on 127.0.0.1:$WEB_PORT"

# ------------------------------------------------------------ 8. cloudflared
if grep -q "hostname: $HOSTNAME_FQDN" "$CF_CONFIG"; then
    say "Tunnel already routes $HOSTNAME_FQDN -- config left untouched"
else
    say "Adding one ingress rule to the existing tunnel"
    BACKUP="$CF_CONFIG.bak.$(date +%Y%m%d-%H%M%S)"
    cp -a "$CF_CONFIG" "$BACKUP"
    echo "    backup: $BACKUP"
    # Insert immediately before the catch-all: rules match top to bottom, and every existing
    # hostname keeps its order and precedence.
    awk -v host="$HOSTNAME_FQDN" -v port="$WEB_PORT" '
        !done && /^[[:space:]]*-[[:space:]]*service:[[:space:]]*http_status:404/ {
            print "  - hostname: " host
            print "    service: http://127.0.0.1:" port
            done = 1
        }
        { print }
        END { if (!done) exit 3 }
    ' "$BACKUP" > "$CF_CONFIG" || { cp -a "$BACKUP" "$CF_CONFIG"; die "no catch-all rule found -- $CF_CONFIG restored from $BACKUP"; }

    # `--config` belongs to `tunnel`, not to `ingress validate` (in the wrong place cloudflared
    # prints "Incorrect Usage" and still exits 0).
    if ! cloudflared tunnel --config "$CF_CONFIG" ingress validate; then
        cp -a "$BACKUP" "$CF_CONFIG"
        die "ingress validation failed -- $CF_CONFIG rolled back, tunnel untouched"
    fi
    say "Reloading cloudflared (the other apps' tunnel drops for a few seconds)"
    systemctl restart cloudflared
    sleep 3
    systemctl is-active --quiet cloudflared || {
        cp -a "$BACKUP" "$CF_CONFIG"
        systemctl restart cloudflared
        die "cloudflared would not start -- config rolled back and restarted"
    }
fi

say "Done"
echo
echo "  https://$HOSTNAME_FQDN   ($LEDGER ledger)"
echo
if ! getent hosts "$HOSTNAME_FQDN" >/dev/null 2>&1; then
    echo "  $HOSTNAME_FQDN does not resolve yet. Create the DNS record once, as $APP_USER (no sudo):"
    echo "      cloudflared tunnel route dns $TUNNEL_ID $HOSTNAME_FQDN"
    echo
fi
echo "  Demo logins (README): borrower1@demo.pledgerail ... admin@demo.pledgerail, password Demo#Pass123"
echo
echo "  Logs:     journalctl -u $API_UNIT -f        journalctl -u $RISK_UNIT -f"
echo "  Restart:  sudo systemctl restart $API_UNIT $RISK_UNIT"
echo "  Update:   git push ssh://abhijith@192.168.1.19/home/abhijith/$INSTANCE <branch>   (from your PC)"
echo "            then: sudo bash $APP_DIR/deploy/homeserver/install.sh --instance $INSTANCE"
echo
