#!/usr/bin/env bash
#
# One-time root setup so the DRUNIX test network (npci/drunix) can run on homeserver.
#
#   sudo bash /home/abhijith/pledgerail/deploy/homeserver/drunix-host-setup.sh
#
# 1. installs Docker Engine + the compose plugin from Ubuntu's own packages
# 2. keeps Docker's images and volumes on /srv (300 GB free) instead of / (15 GB free)
# 3. lets abhijith run docker without sudo (the docker group is root-equivalent on this box)
# 4. adds a `docker-compose` shim: DRUNIX's network.sh calls the old hyphenated command for
#    its YugabyteDB/KeyDB containers, and Ubuntu only ships `docker compose`
# Safe to re-run.
set -euo pipefail

APP_USER=abhijith
DATA_ROOT=/srv/docker

[ "$(id -u)" -eq 0 ] || { echo "Run with sudo" >&2; exit 1; }

echo ">> packages"
if ! command -v docker >/dev/null; then
    install -d -m 0711 "$DATA_ROOT"
    install -d -m 0755 /etc/docker
    # Set before Docker first starts, so nothing is ever written under /var/lib/docker.
    [ -f /etc/docker/daemon.json ] || printf '{\n  "data-root": "%s"\n}\n' "$DATA_ROOT" > /etc/docker/daemon.json
    apt-get update -qq
    DEBIAN_FRONTEND=noninteractive apt-get install -y docker.io docker-compose-v2
else
    echo "docker already installed: $(docker --version)"
fi
systemctl enable --now docker >/dev/null

echo ">> docker group"
usermod -aG docker "$APP_USER"

echo ">> docker-compose shim"
if ! command -v docker-compose >/dev/null; then
    printf '#!/bin/sh\nexec docker compose "$@"\n' > /usr/local/bin/docker-compose
    chmod 0755 /usr/local/bin/docker-compose
fi

docker info --format 'Docker {{.ServerVersion}}, data root {{.DockerRootDir}}'
docker compose version
echo
echo "Done. $APP_USER can use docker from a NEW ssh session (group membership is read at login)."
