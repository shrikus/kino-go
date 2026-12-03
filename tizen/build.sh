#!/usr/bin/env bash
# Build KinoGo for Samsung TVs (Tizen): tizen/ (config.xml, index.html), the app icon and the client's font zipped into an unsigned
# build/tizen/KinoGo.wgt, its version from the git tag (v0.4.8 → 0.4.8). Signing and installing: Apps2Samsung
# (tizen/README.md) — it signs with the Samsung certificate made for the TV.
#   bash tizen/build.sh [url]   (url: a build that opens this server without asking, e.g. for our own TVs)
set -euo pipefail
url=${1:-}
cd "$(dirname "$0")/.."
ver=${KINOGO_VERSION:-$(git describe --tags --abbrev=0 2>/dev/null | sed 's/^v//')}
ver=${ver%%-*} # Tizen wants x.y.z: a prerelease's -rc1 goes
ver=${ver:-0.0.0}
out=build/tizen
rm -rf "$out/src" && mkdir -p "$out/src"
cp tizen/index.html "$out/src/"
# the address as a sed replacement and a JS string: its & # \ and ' escaped (a query string broke the build)
esc=$(printf '%s' "$url" | sed -e 's/[\\&#]/\\&/g' -e "s/'/\\\\'/g")
sed "s#var DEFAULT = '';#var DEFAULT = '$esc';#" tizen/index.js > "$out/src/index.js"
sed "s/version=\"0.0.0\"/version=\"$ver\"/" tizen/config.xml > "$out/src/config.xml"
cp client/public/icon-512.png "$out/src/icon.png"
mkdir -p "$out/src/fonts" && cp client/public/fonts/manrope-*.woff2 client/public/fonts/OFL.txt "$out/src/fonts/" # the client's type
python3 - "$out/src" "$out/KinoGo.wgt" <<'EOF'
import os, sys, zipfile
src, dst = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(dst, 'w', zipfile.ZIP_DEFLATED) as z:
    for root, _, names in sorted(os.walk(src)):
        for name in sorted(names):
            path = os.path.join(root, name)
            z.write(path, os.path.relpath(path, src))
print(dst, os.path.getsize(dst), 'bytes')
EOF
echo "version $ver"
