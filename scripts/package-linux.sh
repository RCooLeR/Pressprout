#!/usr/bin/env bash
# Build the stock Linux command from the checked-in Desk assets. The caller
# supplies a new output directory outside the source tree.
set -euo pipefail
if [[ $# != 1 || -z $1 ]]; then
  echo 'Usage: bash scripts/package-linux.sh OUTPUT_DIRECTORY' >&2
  exit 2
fi
root=$(cd "$(dirname "$0")/.." && pwd -P)
if [[ $(go env GOHOSTOS) != linux ]]; then
  echo 'Run on Linux to verify the candidate executable.' >&2
  exit 2
fi
out=$(realpath -m -- "$1")
case "$out/" in
  "$root/"*) echo 'Use an output directory outside the source tree.' >&2; exit 2 ;;
esac
mkdir -- "$out"
cd "$root"
export CGO_ENABLED=0 GOOS=linux GOARCH="$(go env GOHOSTARCH)"
go build -trimpath -mod=readonly -o "$out/pressprout" ./cmd/pressprout
cp scripts/release.Dockerfile "$out/Dockerfile"
cd "$out"
./pressprout version --sha256 > version.json
./pressprout serve --help >/dev/null
./pressprout worker --help >/dev/null
sha256sum pressprout version.json Dockerfile > SHA256SUMS
chmod 0755 pressprout
chmod 0644 version.json Dockerfile SHA256SUMS
sha256sum -c SHA256SUMS
digest=$(sha256sum pressprout)
if ! grep -Eq "\"sha256\"[[:space:]]*:[[:space:]]*\"${digest%% *}\"" version.json; then
  echo 'The executable and version receipt do not match.' >&2
  exit 1
fi
archive="pressprout-linux-${GOARCH}.tar.gz"
tar --format=ustar --owner=0 --group=0 --numeric-owner --mtime=@0 \
  -cf - pressprout version.json Dockerfile SHA256SUMS | gzip -n > "$archive"
sha256sum "$archive" > "$archive.sha256"
sha256sum -c "$archive.sha256"
