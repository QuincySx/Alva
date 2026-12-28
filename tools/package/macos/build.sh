#!/usr/bin/env bash
# INPUT: repo Go sources and notices, icon-1024.png, macOS sips/iconutil/codesign/ditto/hdiutil, optional ALVA_* env
# OUTPUT: build/macos/Alva.app and release archives, or build/macos-debug/Alva Debug.app
# POS: Builds and signs the release or debug channel of the alva-hub-desktop product.
#
# Env (all optional):
#   ALVA_CHANNEL          release (default; app, zip and dmg) or debug (ad-hoc signed app with Go symbols)
#   ALVA_VERSION          override version (default: git describe --match 'v[0-9]*' --always --dirty)
#   ALVA_BUNDLE_ID        release only; default work.alva.hub (debug is fixed at work.alva.hub.debug)
#   ALVA_MIN_MACOS        LSMinimumSystemVersion, default 13.0 (also -mmacosx-version-min target)
#   ALVA_DATA_DIR         optional absolute data dir pinned in alva-launch.json; unset (default) writes no
#                         profile, so each user's app uses their own ~/Library/Application Support/Alva
#   ALVA_SIGN_IDENTITY    release only; Developer ID Application identity or ad-hoc ("-", default)
#   ALVA_NOTARY_PROFILE   release only; notarytool profile, requires ALVA_SIGN_IDENTITY; submits + staples
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$here/../../.." && pwd)"
channel="${ALVA_CHANNEL:-release}"
debug_bundle_id="work.alva.hub.debug"
build_flags=(-mod=readonly -tags desktop)
case "$channel" in
  release)
    out="$root/build/macos"
    name="Alva"
    bundle_id="${ALVA_BUNDLE_ID:-work.alva.hub}"
    if [ "$bundle_id" = "$debug_bundle_id" ]; then
      echo "ALVA_BUNDLE_ID $debug_bundle_id is reserved for the debug channel" >&2
      exit 2
    fi
    build_flags+=(-trimpath -ldflags "-s -w")
    identity="${ALVA_SIGN_IDENTITY:--}"
    notary_profile="${ALVA_NOTARY_PROFILE:-}"
    ;;
  debug)
    out="$root/build/macos-debug"
    name="Alva Debug"
    bundle_id="$debug_bundle_id"
    build_flags+=(-ldflags "-X github.com/QuincySx/Alva/apps/hub/desktop.buildChannel=debug")
    identity="-"
    notary_profile=""
    ;;
  *)
    echo "ALVA_CHANNEL must be release or debug" >&2
    exit 2
    ;;
esac
app="$out/$name.app"

version="${ALVA_VERSION:-$(git -C "$root" describe --tags --match 'v[0-9]*' --always --dirty 2>/dev/null || echo 0.0.0-dev)}"
# CFBundleShortVersionString must be numeric dotted; keep the raw describe in CFBundleVersion's companion key.
version="$(printf '%s' "$version" | tr '/ ' '--')"
short="$(printf '%s' "$version" | sed -E 's/^v//; s/^([0-9]+(\.[0-9]+){0,2}).*/\1/')"
case "$short" in [0-9]*) ;; *) short="0.0.0" ;; esac
min_macos="${ALVA_MIN_MACOS:-13.0}"
data_dir="${ALVA_DATA_DIR:-}"
case "$data_dir" in ""|/*) ;; *) echo "ALVA_DATA_DIR must be absolute (launch profile rejects relative paths)" >&2; exit 2 ;; esac
if [ -n "$notary_profile" ] && [ "$identity" = "-" ]; then
  echo "ALVA_NOTARY_PROFILE requires ALVA_SIGN_IDENTITY (Developer ID)" >&2; exit 2
fi

rm -rf "$out"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"

echo "==> build ($channel, $version, min macOS $min_macos)"
(cd "$root" && CGO_ENABLED=0 MACOSX_DEPLOYMENT_TARGET="$min_macos" \
  go build "${build_flags[@]}" \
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

licenses="$app/Contents/Resources/Licenses"
mkdir -p "$licenses"
cp "$root/LICENSE" "$root/NOTICE" "$root/apps/hub/desktop/internal/mermaid/LICENSE.go-mermaid" \
  "$root/platform/sandbox/host/scriptwasm/LICENSE.quickjs" \
  "$root/platform/system/ghosttyvt/LICENSE.ghostty" "$here/LICENSE.x-image" "$here/LICENSE.uniseg" "$here/LICENSE.yamux" "$here/LICENSE.go-mp3" "$licenses/"
wazero_dir="$(cd "$root" && go list -mod=readonly -m -f '{{.Dir}}' github.com/tetratelabs/wazero)"
cp "$wazero_dir/LICENSE" "$licenses/LICENSE.wazero"
cp "$wazero_dir/NOTICE" "$licenses/NOTICE.wazero"

echo "==> Info.plist / launch profile"
cat > "$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleExecutable</key><string>alva-hub-desktop</string>
  <key>CFBundleIdentifier</key><string>$bundle_id</string>
  <key>CFBundleName</key><string>$name</string>
  <key>CFBundleDisplayName</key><string>$name</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$short</string>
  <key>CFBundleVersion</key><string>$short</string>
  <key>CFBundleIconFile</key><string>Alva</string>
  <key>LSMinimumSystemVersion</key><string>$min_macos</string>
  <key>LSApplicationCategoryType</key><string>public.app-category.developer-tools</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSLocalNetworkUsageDescription</key><string>Alva connects to model servers you configure on your local network.</string>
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

if [ "$channel" = "debug" ]; then
  echo "app: $app"
  exit 0
fi

arch="$(uname -m)"
zip="$out/Alva-$version-macos-$arch.zip"
dmg="$out/Alva-$version-macos-$arch.dmg"

if [ -n "$notary_profile" ]; then
  echo "==> notarize"
  ditto -c -k --keepParent "$app" "$out/notarize.zip"
  xcrun notarytool submit "$out/notarize.zip" --keychain-profile "$notary_profile" --wait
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
