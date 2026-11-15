#!/usr/bin/env bash
# INPUT: repo Go sources, icon-1024.png, macOS sips/iconutil/codesign/ditto/hdiutil, optional ALVA_* env
# OUTPUT: build/macos/Alva.app, Alva-<version>-macos-<arch>.zip and .dmg
# POS: Repeatable macOS release packaging for the alva-hub-desktop product binary (no GUI launch).
#
# Env (all optional):
#   ALVA_VERSION          override version (default: git describe --match 'v[0-9]*' --always --dirty)
#   ALVA_BUNDLE_ID        default work.alva.hub
#   ALVA_MIN_MACOS        LSMinimumSystemVersion, default 13.0 (also -mmacosx-version-min target)
#   ALVA_DATA_DIR         optional absolute data dir pinned in alva-launch.json; unset (default) writes no
#                         profile, so each user's app uses their own ~/Library/Application Support/Alva
#   ALVA_SIGN_IDENTITY    e.g. "Developer ID Application: Name (TEAMID)"; default is ad-hoc ("-")
#   ALVA_NOTARY_PROFILE   notarytool keychain profile; requires ALVA_SIGN_IDENTITY; submits + staples
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$here/../../.." && pwd)"
out="$root/build/macos"
app="$out/Alva.app"

version="${ALVA_VERSION:-$(git -C "$root" describe --tags --match 'v[0-9]*' --always --dirty 2>/dev/null || echo 0.0.0-dev)}"
# CFBundleShortVersionString must be numeric dotted; keep the raw describe in CFBundleVersion's companion key.
version="$(printf '%s' "$version" | tr '/ ' '--')"
short="$(printf '%s' "$version" | sed -E 's/^v//; s/^([0-9]+(\.[0-9]+){0,2}).*/\1/')"
case "$short" in [0-9]*) ;; *) short="0.0.0" ;; esac
bundle_id="${ALVA_BUNDLE_ID:-work.alva.hub}"
min_macos="${ALVA_MIN_MACOS:-13.0}"
data_dir="${ALVA_DATA_DIR:-}"
case "$data_dir" in ""|/*) ;; *) echo "ALVA_DATA_DIR must be absolute (launch profile rejects relative paths)" >&2; exit 2 ;; esac
arch="$(uname -m)"
identity="${ALVA_SIGN_IDENTITY:--}"
if [ -n "${ALVA_NOTARY_PROFILE:-}" ] && [ "$identity" = "-" ]; then
  echo "ALVA_NOTARY_PROFILE requires ALVA_SIGN_IDENTITY (Developer ID)" >&2; exit 2
fi

rm -rf "$out"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"

echo "==> build ($version, min macOS $min_macos)"
(cd "$root" && CGO_ENABLED=0 MACOSX_DEPLOYMENT_TARGET="$min_macos" \
  go build -mod=readonly -trimpath -ldflags "-s -w" -tags desktop \
  -o "$app/Contents/MacOS/alva-hub-desktop" ./cmd/alva-hub-desktop)

echo "==> icon"
iconset="$out/Alva.iconset"
mkdir -p "$iconset"
for s in 16 32 128 256 512; do
  sips -z "$s" "$s" "$here/icon-1024.png" --out "$iconset/icon_${s}x${s}.png" >/dev/null
  sips -z "$((s * 2))" "$((s * 2))" "$here/icon-1024.png" --out "$iconset/icon_${s}x${s}@2x.png" >/dev/null
done
iconutil -c icns "$iconset" -o "$app/Contents/Resources/Alva.icns"
rm -rf "$iconset"

echo "==> Info.plist / launch profile"
cat > "$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleExecutable</key><string>alva-hub-desktop</string>
  <key>CFBundleIdentifier</key><string>$bundle_id</string>
  <key>CFBundleName</key><string>Alva</string>
  <key>CFBundleDisplayName</key><string>Alva</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$short</string>
  <key>CFBundleVersion</key><string>$short</string>
  <key>CFBundleIconFile</key><string>Alva</string>
  <key>LSMinimumSystemVersion</key><string>$min_macos</string>
  <key>LSApplicationCategoryType</key><string>public.app-category.developer-tools</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSPrincipalClass</key><string>NSApplication</string>
</dict>
</plist>
PLIST
# Without a profile the bundle resolves the current user's data directory at
# runtime. Only an explicit ALVA_DATA_DIR pins one (strict version-1 manifest;
# no --demo, no secrets).
if [ -n "$data_dir" ]; then
python3 -I - "$app/Contents/Resources/alva-launch.json" "$data_dir" <<'PY'
import json, sys
json.dump({"version": 1, "arguments": ["--data-dir", sys.argv[2]]}, open(sys.argv[1], "w"), indent=2)
PY
fi
plutil -lint "$app/Contents/Info.plist"

echo "==> codesign ($identity)"
if [ "$identity" = "-" ]; then
  codesign --force --deep --sign - "$app"
else
  codesign --force --deep --options runtime --timestamp --sign "$identity" "$app"
fi
codesign --verify --deep --strict --verbose=2 "$app"

zip="$out/Alva-$version-macos-$arch.zip"
dmg="$out/Alva-$version-macos-$arch.dmg"

if [ -n "${ALVA_NOTARY_PROFILE:-}" ]; then
  echo "==> notarize"
  ditto -c -k --keepParent "$app" "$out/notarize.zip"
  xcrun notarytool submit "$out/notarize.zip" --keychain-profile "$ALVA_NOTARY_PROFILE" --wait
  xcrun stapler staple "$app"
  rm -f "$out/notarize.zip"
fi

echo "==> package"
ditto -c -k --keepParent "$app" "$zip"
stage="$out/dmg-stage"
mkdir -p "$stage"
cp -R "$app" "$stage/"
ln -s /Applications "$stage/Applications"
hdiutil create -quiet -volname "Alva" -srcfolder "$stage" -ov -format UDZO "$dmg"
rm -rf "$stage"
if [ "$identity" != "-" ]; then codesign --force --sign "$identity" --timestamp "$dmg"; fi

echo "app: $app"; echo "zip: $zip"; echo "dmg: $dmg"
