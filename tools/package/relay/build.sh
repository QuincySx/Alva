#!/usr/bin/env bash
# Build self-contained Linux release directories. Only the listed files
# enter the archives and container build context, never runtime configuration.
set -euo pipefail
umask 022
cd "$(dirname "$0")/../../.."
dest="$PWD/build/relay"
mkdir -p "$dest"
stage=$(mktemp -d "$dest/.stage.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
export CGO_ENABLED=0 GOOS=linux GOWORK=off
for arch in amd64 arm64; do
  name="alva-relay-linux-$arch"
  folder="$stage/$name"
  mkdir -p "$folder"
  GOARCH="$arch" go build -mod=readonly -trimpath -buildvcs=false -ldflags='-s -w' \
    -o "$folder/alva-relay" ./cmd/alva-relay
  cp LICENSE NOTICE platform/system/ghosttyvt/LICENSE.ghostty tools/package/macos/{LICENSE.uniseg,LICENSE.yamux} tools/package/relay/{README.md,Dockerfile,.dockerignore,alva-relay.service} "$folder/"
  COPYFILE_DISABLE=1 tar -C "$stage" -czf "$stage/$name.tar.gz" \
    "$name"/{alva-relay,README.md,Dockerfile,.dockerignore,alva-relay.service,LICENSE,NOTICE,LICENSE.ghostty,LICENSE.uniseg,LICENSE.yamux}
  mv -f "$stage/$name.tar.gz" "$dest/$name.tar.gz"
done
cd "$dest"
if command -v sha256sum >/dev/null 2>&1; then
  sha256sum alva-relay-linux-{amd64,arm64}.tar.gz >SHA256SUMS
else
  shasum -a 256 alva-relay-linux-{amd64,arm64}.tar.gz >SHA256SUMS
fi
cat SHA256SUMS
