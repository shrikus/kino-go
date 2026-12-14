#!/usr/bin/env bash
# Install or update KinoGo on Debian / Ubuntu (a VM, an LXC container, a mini PC). Run as root:
#   curl -fsSL https://raw.githubusercontent.com/shrikus/kino-go/main/install/install.sh | bash
# Env: KINO_VERSION (a release tag, default the latest), KINO_REPO (default shrikus/kino-go).
# An update keeps /etc/kino/kino.json and the data in /var/lib/kino.
set -euo pipefail
REPO=${KINO_REPO:-shrikus/kino-go}
FS_VERSION=v3.5.2 # FlareSolverr: the trackers behind Cloudflare (RuTracker)
VERSION=${KINO_VERSION:-latest}
[ "$(id -u)" = 0 ] || { echo "run as root"; exit 1; }
case "$(uname -m)" in
	x86_64) ARCH=amd64 ;;
	aarch64 | arm64) ARCH=arm64 ;;
	*) echo "unsupported CPU: $(uname -m)"; exit 1 ;;
esac
if [ "$VERSION" = latest ]; then
	URL="https://github.com/$REPO/releases/latest/download/kino-linux-$ARCH"
else
	URL="https://github.com/$REPO/releases/download/$VERSION/kino-linux-$ARCH"
fi

echo "== packages (ffmpeg: playback of AC3/DTS in browsers)"
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq ca-certificates curl ffmpeg >/dev/null

echo "== KinoGo from $URL"
id kino >/dev/null 2>&1 || useradd --system --home-dir /var/lib/kino --shell /usr/sbin/nologin kino
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsSL -o "$tmp/kino" "$URL"
mkdir -p /opt/kino /etc/kino /var/lib/kino
install -m 755 "$tmp/kino" /opt/kino/kino.new && mv /opt/kino/kino.new /opt/kino/kino
rm -rf /opt/kino/web /opt/kino/web.new # the web client is built into kino now
chown kino:kino /var/lib/kino

FS=""
if [ "$ARCH" = amd64 ]; then
	if [ "$(cat /opt/flaresolverr/.version 2>/dev/null)" != "$FS_VERSION" ]; then
		echo "== FlareSolverr $FS_VERSION (the trackers behind Cloudflare)"
		id flaresolverr >/dev/null 2>&1 || useradd --system --home-dir /opt/flaresolverr --shell /usr/sbin/nologin flaresolverr
		curl -fsSL "https://github.com/FlareSolverr/FlareSolverr/releases/download/$FS_VERSION/flaresolverr_linux_x64.tar.gz" | tar -xz -C "$tmp"
		rm -rf /opt/flaresolverr && mv "$tmp/flaresolverr" /opt/flaresolverr && echo "$FS_VERSION" > /opt/flaresolverr/.version
		chown -R flaresolverr:flaresolverr /opt/flaresolverr
	fi
	curl -fsSL "https://raw.githubusercontent.com/$REPO/main/install/flaresolverr.service" -o /etc/systemd/system/flaresolverr.service
	systemctl daemon-reload
	systemctl enable -q flaresolverr
	systemctl restart flaresolverr
	FS=http://127.0.0.1:8191
else
	echo "== FlareSolverr: no build for $ARCH (its releases are x86-64 only) — the trackers behind Cloudflare stay off;"
	echo "   run it in Docker and set trackers.flaresolverr in /etc/kino/kino.json"
fi

if [ ! -f /etc/kino/kino.json ]; then
	echo "== config /etc/kino/kino.json"
	cat > /etc/kino/kino.json <<JSON
{
 "listen": ":9118",
 "data_dir": "/var/lib/kino",
 "log_level": "info",
 "cache": {"memory_mb": 64, "disk_mb": 4096},
 "modules": {
  "trackers": {"flaresolverr": "$FS", "trackers": {"rutor": {}, "megapeer": {}, "bitru": {}, "noname-club": {}, "torrentby": {}, "ultradox": {}}},
  "rank": {},
  "watch": {},
  "torrserver": {"url": ""},
  "web": {}
 }
}
JSON
	chown root:kino /etc/kino/kino.json
	chmod 640 /etc/kino/kino.json
elif [ -n "$FS" ] && grep -q '"flaresolverr": ""' /etc/kino/kino.json; then
	sed -i "s#\"flaresolverr\": \"\"#\"flaresolverr\": \"$FS\"#" /etc/kino/kino.json # an earlier install had none
fi

echo "== service"
curl -fsSL "https://raw.githubusercontent.com/$REPO/main/install/kino.service" -o /etc/systemd/system/kino.service
systemctl daemon-reload
systemctl enable -q kino
systemctl restart kino
sleep 2
systemctl is-active --quiet kino && echo "KinoGo $(/opt/kino/kino version 2>/dev/null || true) runs: http://$(hostname -I | awk '{print $1}'):9118"
echo "Open it from your home network, set a password, then Settings -> Master database (kinoapi's address and this server's"
echo "API key, made in kinoapi), Settings -> TorrServer and Settings -> Trackers."
