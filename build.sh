#!/usr/bin/env bash
# Build KinoGo: the web client (client/, Node + npm), then the server with the client compiled in — one static
# binary, nothing beside it.
#   ./build.sh                           -> bin/kino (this machine's OS and CPU)
#   ./build.sh linux/amd64 linux/arm64   -> bin/kino-linux-amd64, bin/kino-linux-arm64
# Env: VERSION (default: the last tag and the commit, v0.5.23-61c7e5e; -dirty with changes not committed),
# SKIP_CLIENT=1 (client/dist is already built: use it as it is).
set -euo pipefail
cd "$(dirname "$0")"
if [ -z "${VERSION:-}" ] && git rev-parse --git-dir >/dev/null 2>&1; then
	VERSION="$(git describe --tags --abbrev=0 2>/dev/null || echo dev)-$(git rev-parse --short=7 HEAD)"
	git diff --quiet HEAD -- 2>/dev/null || VERSION="$VERSION-dirty"
fi
ver=${VERSION:-dev}

if [ "${SKIP_CLIENT:-}" != 1 ]; then
	echo "== client"
	(cd client && { [ -d node_modules ] || npm ci --no-audit --no-fund --ignore-scripts; } && npm run build)
fi
[ -f client/dist/index.html ] || { echo "client/dist/index.html is missing: build the client (cd client && npm run build)"; exit 1; }

echo "== server $ver"
mkdir -p bin
build() { # build <os> <arch> <out>
	CGO_ENABLED=0 GOOS=$1 GOARCH=$2 go build -trimpath -ldflags "-s -w -X kino-go/core.Version=$ver" -o "$3" ./cmd/kino
	echo "$3 ($(du -h "$3" | cut -f1))"
}
if [ $# -eq 0 ]; then
	build "$(go env GOOS)" "$(go env GOARCH)" bin/kino
fi
for t in "$@"; do
	build "${t%/*}" "${t#*/}" "bin/kino-${t%/*}-${t#*/}"
done
