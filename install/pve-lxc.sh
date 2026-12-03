#!/usr/bin/env bash
# Proxmox VE: create a Debian LXC container and install KinoGo in it. Run on the Proxmox host as root:
#   bash pve-lxc.sh [CTID]
# Env: KINO_HOSTNAME (kinogo), KINO_STORAGE (local-lvm), KINO_BRIDGE (vmbr0), KINO_CORES (2), KINO_MEMORY (2048 MB),
#      KINO_DISK (16 GB), KINO_IP (dhcp, or 192.168.1.20/24,gw=192.168.1.1), KINO_REPO, KINO_VERSION.
set -euo pipefail
command -v pct >/dev/null || { echo "not a Proxmox VE host (no pct)"; exit 1; }
CTID=${1:-$(pvesh get /cluster/nextid)}
HOST=${KINO_HOSTNAME:-kinogo}
STORAGE=${KINO_STORAGE:-local-lvm}
BRIDGE=${KINO_BRIDGE:-vmbr0}
IP=${KINO_IP:-dhcp}
REPO=${KINO_REPO:-shrikus/kino-go}

echo "== template"
pveam update >/dev/null
TMPL=$(pveam available --section system | awk '/debian-13-standard/ {print $2}' | sort | tail -1)
[ -n "$TMPL" ] || { echo "no Debian 13 template in pveam"; exit 1; }
pveam list local | grep -q "$TMPL" || pveam download local "$TMPL"

echo "== container $CTID ($HOST)"
net="name=eth0,bridge=$BRIDGE,ip=$IP"
[ "$IP" = dhcp ] || net="name=eth0,bridge=$BRIDGE,ip=${IP%%,*},${IP#*,}"
pct create "$CTID" "local:vztmpl/$TMPL" --hostname "$HOST" --cores "${KINO_CORES:-2}" --memory "${KINO_MEMORY:-2048}" \
	--swap 512 --rootfs "$STORAGE:${KINO_DISK:-16}" --net0 "$net" --unprivileged 1 --features nesting=1 --onboot 1
pct start "$CTID"
for _ in $(seq 1 30); do
	pct exec "$CTID" -- getent hosts github.com >/dev/null 2>&1 && break
	sleep 2
done

echo "== KinoGo"
pct exec "$CTID" -- bash -c "apt-get update -qq && apt-get install -y -qq curl >/dev/null && \
	curl -fsSL https://raw.githubusercontent.com/$REPO/main/install/install.sh | KINO_REPO=$REPO KINO_VERSION=${KINO_VERSION:-latest} bash"
echo "container $CTID: http://$(pct exec "$CTID" -- hostname -I | awk '{print $1}'):9118"
