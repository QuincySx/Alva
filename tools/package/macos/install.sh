#!/usr/bin/env bash
# INPUT: build.sh, current user's Applications directory
# OUTPUT: Verified Alva Debug.app installed in ~/Applications
# POS: Install the local macOS debug app atomically without launching it.
set -euo pipefail

usage() {
  printf 'Usage: %s [debug]\n' "${0##*/}"
  printf 'Installs ~/Applications/Alva Debug.app.\n'
  printf 'For release packaging, run ALVA_CHANNEL=release tools/package/macos/build.sh.\n'
}

if [[ $# -gt 1 ]]; then
  usage >&2
  exit 2
fi

case "${1-debug}" in
  debug) ;;
  release)
    echo "Local installation only supports the debug channel." >&2
    usage >&2
    exit 2
    ;;
  -h|--help) usage; exit 0 ;;
  *) usage >&2; exit 2 ;;
esac

if [[ "$(uname -s)" != Darwin ]]; then
  echo "Local installation requires macOS." >&2
  exit 1
fi

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$here/../../.." && pwd)"
applications="$HOME/Applications"
name="Alva Debug.app"
bundle_id="work.alva.hub.debug"
destination="$applications/$name"

has_bundle_id() {
  local actual_id
  [[ -d "$1" && ! -L "$1" ]] || return 1
  actual_id="$(/usr/bin/plutil -extract CFBundleIdentifier raw -expect string "$1/Contents/Info.plist" 2>/dev/null)" || return 1
  [[ "$actual_id" == "$bundle_id" ]]
}

replacement_mode() {
  if [[ ! -e "$destination" && ! -L "$destination" ]]; then
    echo exclusive
  elif has_bundle_id "$destination"; then
    echo swap
  else
    echo "Refusing to replace $destination; expected bundle ID $bundle_id." >&2
    return 1
  fi
}

replacement_mode >/dev/null
(
  unset ALVA_BUNDLE_ID ALVA_DATA_DIR
  ALVA_CHANNEL=debug "$here/build.sh"
)

mkdir -p "$applications"
stage="$(mktemp -d "$applications/.alva-install.XXXXXX")"
trap 'rm -rf "$stage"' EXIT
staged_app="$stage/$name"
/usr/bin/ditto "$root/build/macos-debug/$name" "$staged_app"

if ! has_bundle_id "$staged_app"; then
  echo "Built app must have bundle ID $bundle_id." >&2
  exit 1
fi
profile="$staged_app/Contents/Resources/alva-launch.json"
if [[ -e "$profile" || -L "$profile" ]]; then
  echo "Built app contains an unexpected launch profile." >&2
  exit 1
fi
/usr/bin/codesign --verify --deep --strict -R="identifier \"$bundle_id\"" "$staged_app"

mode="$(replacement_mode)"
# The staging directory is on the destination volume. A failed rename leaves
# the current install in place. A successful swap puts the old app in staging.
/usr/bin/python3 -I - "$staged_app" "$destination" "$mode" <<'PY'
import ctypes
import os
import sys

source, destination, mode = sys.argv[1:]
# Darwin's <sys/stdio.h>: RENAME_SWAP and RENAME_EXCL.
flags = {"swap": 0x2, "exclusive": 0x4}
rename = ctypes.CDLL(None, use_errno=True).renamex_np
rename.argtypes = (ctypes.c_char_p, ctypes.c_char_p, ctypes.c_uint)
rename.restype = ctypes.c_int
if rename(os.fsencode(source), os.fsencode(destination), flags[mode]) != 0:
    sys.exit(f"Could not install {destination}: {os.strerror(ctypes.get_errno())}")
PY

rm -rf "$stage"
trap - EXIT
printf 'Installed %s\n' "$destination"
