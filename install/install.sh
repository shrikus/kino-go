#!/usr/bin/env bash
# Install or update KinoGo on Debian / Ubuntu (a VM, an LXC container, a mini PC). Run as root:
#   curl -fsSL https://raw.githubusercontent.com/shrikus/kino-go/main/install/install.sh | bash
# Env: KINO_VERSION (a release tag, default the latest), KINO_REPO (default shrikus/kino-go).
# An update keeps /etc/kino/kino.json and the data in /var/lib/kino.
set -euo pipefail
REPO=${KINO_REPO:-shrikus/kino-go}
VERSION=${KINO_VERSION:-latest}
[ "$(id -u)" = 0 ] || { echo "run as root"; exit 1; }
case "$(uname -m)" in
	x86_64) ARCH=amd64 ;;
	aarch64 | arm64) ARCH=arm64 ;;
	*) echo "unsupported CPU: $(uname -m)"; exit 1 ;;
esac
echo "== packages (ffmpeg: playback of AC3/DTS in browsers; Firefox on a virtual screen: the trackers' checks)"
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq ca-certificates curl ffmpeg >/dev/null
apt-get install -y -qq --no-install-recommends firefox-esr libnss3-tools fonts-liberation xvfb xauth >/dev/null ||
	echo "== no firefox-esr from apt: the checks in front of trackers stay unsolved (or give Firefox's path in KINO_FIREFOX)"

# the latest release by its tag: the binary, its checksum and the service file all come from the same one
if [ "$VERSION" = latest ]; then
	VERSION=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest")
	case "$VERSION" in
		*/releases/tag/*) VERSION=${VERSION##*/} ;;
		*) echo "no release found in $REPO"; exit 1 ;;
	esac
fi
BASE="https://github.com/$REPO/releases/download/$VERSION"
BIN="kino-linux-$ARCH"

echo "== KinoGo $VERSION from $BASE/$BIN"
id kino >/dev/null 2>&1 || useradd --system --home-dir /var/lib/kino --shell /usr/sbin/nologin kino
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsSL -o "$tmp/$BIN" "$BASE/$BIN"
# the release's checksums: none (404) in the releases before they were published, any other failure stops here
code=$(curl -sSL -o "$tmp/SHA256SUMS" -w '%{http_code}' "$BASE/SHA256SUMS")
case "$code" in
	200)
		grep -E "^[0-9a-f]{64} [ *]$BIN\$" "$tmp/SHA256SUMS" > "$tmp/sum" || { echo "SHA256SUMS has no $BIN: not installed"; exit 1; }
		(cd "$tmp" && sha256sum -c --quiet sum) || { echo "the checksum of $BIN does not match: not installed"; exit 1; }
		echo "== checksum OK"
		;;
	404) echo "== release $VERSION has no SHA256SUMS (an older one): installed without checking" ;;
	*) echo "SHA256SUMS: HTTP $code, not installed"; exit 1 ;;
esac
mkdir -p /opt/kino /etc/kino /var/lib/kino
install -m 755 "$tmp/$BIN" /opt/kino/kino.new && mv /opt/kino/kino.new /opt/kino/kino
rm -rf /opt/kino/web /opt/kino/web.new # the web client is built into kino now
chown kino:kino /var/lib/kino

if [ -f /etc/systemd/system/flaresolverr.service ]; then
	echo "== FlareSolverr out (KinoGo passes Cloudflare with its own browser now)"
	systemctl disable -q --now flaresolverr || true
	rm -f /etc/systemd/system/flaresolverr.service
	systemctl daemon-reload
	rm -rf /opt/flaresolverr
	userdel flaresolverr 2>/dev/null || true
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
  "trackers": {"trackers": {"rutor": {}, "megapeer": {}, "bitru": {}, "noname-club": {}, "torrentby": {}, "ultradox": {}}},
  "rank": {},
  "watch": {},
  "torrserver": {"url": ""},
  "web": {}
 }
}
JSON
	chown root:kino /etc/kino/kino.json
	chmod 640 /etc/kino/kino.json
fi

echo "== service"
curl -fsSL "https://raw.githubusercontent.com/$REPO/$VERSION/install/kino.service" -o /etc/systemd/system/kino.service
systemctl daemon-reload
systemctl enable -q kino
systemctl restart kino
sleep 2
systemctl is-active --quiet kino && echo "KinoGo $(/opt/kino/kino version 2>/dev/null || true) runs: http://$(hostname -I | awk '{print $1}'):9118"
echo "Open it from your home network, set a password, then Settings -> Master database (kinoapi's address and this server's"
echo "API key, made in kinoapi), Settings -> TorrServer and Settings -> Trackers."
