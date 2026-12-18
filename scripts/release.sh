#!/usr/bin/env bash
# Build release binaries for darwin and linux, amd64 and arm64, into dist/, with checksums.
# Usage: scripts/release.sh VERSION      (for example 0.2.0)
# It builds and prints the gh command to publish; it never publishes anything itself.
set -euo pipefail

if [ $# -ne 1 ] || ! [[ "$1" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]]; then
  echo "usage: scripts/release.sh VERSION   (like 0.2.0 or 0.2.0-rc1)" >&2
  exit 2
fi
version="$1"
cd "$(dirname "$0")/.."

if [ -n "$(git status --porcelain)" ]; then
  echo "refusing to release from a dirty tree; commit or stash first" >&2
  exit 1
fi

pkg=github.com/spekGod/open-write/internal/cli
rm -rf dist
mkdir dist
for os in darwin linux; do
  for arch in amd64 arm64; do
    out="dist/open-write_${version}_${os}_${arch}"
    echo "building $out" >&2
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath \
      -ldflags "-s -w -X ${pkg}.Version=${version}" -o "$out" ./cmd/open-write
  done
done
(cd dist && shasum -a 256 open-write_* > SHA256SUMS)

echo "built:" >&2
ls -l dist >&2
cat <<MSG

To publish (not run for you):
  git tag v${version} && git push origin v${version}
  gh release create v${version} dist/* --title "open-write ${version}" --generate-notes
MSG
