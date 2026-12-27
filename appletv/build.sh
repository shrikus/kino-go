#!/usr/bin/env bash
# The Apple TV app, unsigned: build/appletv/KinoGo.ipa (each viewer signs it for their own box: appletv/README.md).
# Needs a Mac with Xcode 16 or newer. The version: KINOGO_VERSION, else the git tag.
set -euo pipefail
cd "$(dirname "$0")/.."
ver=${KINOGO_VERSION:-$(git describe --tags --abbrev=0 2>/dev/null | sed 's/^v//' || true)}
ver=${ver%%-*} # Apple's versions are numbers alone
out=build/appletv
rm -rf "$out"
mkdir -p "$out/Payload"
xcodebuild -project appletv/KinoGo.xcodeproj -scheme KinoGo -configuration Release -sdk appletvos \
  -destination 'generic/platform=tvOS' -derivedDataPath "$out/work" -quiet \
  MARKETING_VERSION="${ver:-0.0.0}" CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY= build
cp -R "$out/work/Build/Products/Release-appletvos/KinoGo.app" "$out/Payload/"
(cd "$out" && zip -qry KinoGo.ipa Payload)
rm -rf "$out/work" "$out/Payload"
echo "$out/KinoGo.ipa version ${ver:-0.0.0} $(wc -c < "$out/KinoGo.ipa") bytes"
