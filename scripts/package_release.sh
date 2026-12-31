#!/bin/sh
set -eu

VERSION="${1:-0.1.0}"
DIST_DIR="${2:-dist}"
OUT_DIR="${3:-$DIST_DIR/release}"

CLEAN_VERSION="${VERSION#v}"
mkdir -p "$OUT_DIR"

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT INT TERM

package_unix() {
  src="$1"
  os="$2"
  arch="$3"
  [ -f "$src" ] || return 0
  stage="$TMP_DIR/${os}-${arch}"
  mkdir -p "$stage"
  cp "$src" "$stage/bswarm"
  chmod 0755 "$stage/bswarm"
  archive="$OUT_DIR/bswarm-${CLEAN_VERSION}-${os}-${arch}.tar.gz"
  tar -czf "$archive" -C "$stage" bswarm
  echo "Packaged $archive"
}

package_windows() {
  src="$1"
  arch="$2"
  [ -f "$src" ] || return 0
  stage="$TMP_DIR/windows-${arch}"
  mkdir -p "$stage"
  cp "$src" "$stage/bswarm.exe"
  archive="$OUT_DIR/bswarm-${CLEAN_VERSION}-windows-${arch}.zip"
  rm -f "$archive"
  if command -v zip >/dev/null 2>&1; then
    (cd "$stage" && zip -q "$OLDPWD/$archive" bswarm.exe)
  else
    python3 -c '
import sys, zipfile
with zipfile.ZipFile(sys.argv[1], "w", zipfile.ZIP_DEFLATED) as zf:
    zf.write(sys.argv[2], "bswarm.exe")
' "$archive" "$stage/bswarm.exe"
  fi
  echo "Packaged $archive"
}

package_unix "$DIST_DIR/bswarm-darwin-arm64" darwin arm64
package_unix "$DIST_DIR/bswarm-darwin-amd64" darwin amd64
package_unix "$DIST_DIR/bswarm-linux-amd64"  linux  amd64
package_unix "$DIST_DIR/bswarm-linux-arm64"  linux  arm64
package_windows "$DIST_DIR/bswarm-windows-amd64.exe" amd64
package_windows "$DIST_DIR/bswarm-windows-arm64.exe" arm64

CHECKSUMS="$OUT_DIR/checksums.txt"
rm -f "$CHECKSUMS"

(
  cd "$OUT_DIR"
  for f in bswarm-"${CLEAN_VERSION}"-*.tar.gz bswarm-"${CLEAN_VERSION}"-*.zip; do
    [ -f "$f" ] || continue
    if command -v sha256sum >/dev/null 2>&1; then
      sha256sum "$f" >> checksums.txt
    else
      shasum -a 256 "$f" >> checksums.txt
    fi
  done
)

echo "Generated $CHECKSUMS"
