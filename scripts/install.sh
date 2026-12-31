#!/bin/sh
set -eu

BSWARM_REPO="${BSWARM_REPO:-Necho-dev/bridgeSwarm}"
BSWARM_VERSION="${BSWARM_VERSION:-latest}"
BSWARM_INSTALL_DIR="${BSWARM_INSTALL_DIR:-$HOME/.local/bin}"
BSWARM_DOWNLOAD_BASE_URL="${BSWARM_DOWNLOAD_BASE_URL:-}"
FROM_DIR=""
RUN_SETUP=0
NO_PATH=0

usage() {
  cat <<'EOF'
Install bridgeSwarm (bswarm + bridgeswarm)

Usage:
  install.sh [options]

Options:
  --version <v>         Version to install (default: latest, or $BSWARM_VERSION)
  --dir <path>          Install directory (default: ~/.local/bin, or $BSWARM_INSTALL_DIR)
  --from-dir <path>     Install from a local release directory (offline / CI testing)
  --setup               Run `bswarm install` after installing the binary
  --no-path             Skip adding install directory to shell rc files
  -h, --help            Show this help message
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --version)
      BSWARM_VERSION="$2"
      shift 2
      ;;
    --version=*)
      BSWARM_VERSION="${1#*=}"
      shift
      ;;
    --dir)
      BSWARM_INSTALL_DIR="$2"
      shift 2
      ;;
    --dir=*)
      BSWARM_INSTALL_DIR="${1#*=}"
      shift
      ;;
    --from-dir)
      FROM_DIR="$2"
      shift 2
      ;;
    --from-dir=*)
      FROM_DIR="${1#*=}"
      shift
      ;;
    --setup)
      RUN_SETUP=1
      shift
      ;;
    --no-path)
      NO_PATH=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "install.sh: unknown option: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

detect_os() {
  os="$(uname -s | tr '[:upper:]' '[:lower:]')"
  case "$os" in
    darwin) echo "darwin" ;;
    linux)  echo "linux" ;;
    *)
      echo "install.sh: unsupported OS: $os" >&2
      exit 1
      ;;
  esac
}

detect_arch() {
  os="$1"
  arch="$(uname -m)"
  if [ "$os" = "darwin" ] && [ "$arch" = "x86_64" ]; then
    # Detect macOS Rosetta 2 translation and prefer native arm64 binary.
    if command -v sysctl >/dev/null 2>&1; then
      if [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || echo 0)" = "1" ]; then
        echo "arm64"
        return
      fi
    fi
  fi
  case "$arch" in
    arm64|aarch64) echo "arm64" ;;
    x86_64|amd64)  echo "amd64" ;;
    *)
      echo "install.sh: unsupported architecture: $arch" >&2
      exit 1
      ;;
  esac
}

http_get() {
  url="$1"
  dest="$2"
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL -o "$dest" "$url"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$dest" "$url"
  else
    echo "install.sh: curl or wget is required" >&2
    exit 1
  fi
}

resolve_latest_version() {
  api_url="https://api.github.com/repos/${BSWARM_REPO}/releases/latest"
  tmp_json="$TMP_DIR/latest.json"
  http_get "$api_url" "$tmp_json"
  tag="$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$tmp_json" | head -n 1)"
  if [ -z "$tag" ]; then
    echo "install.sh: failed to resolve latest release from $api_url" >&2
    exit 1
  fi
  echo "$tag"
}

verify_sha256() {
  file="$1"
  checksums="$2"
  fname="$(basename "$file")"
  expected="$(awk -v f="$fname" '$2 == f || $2 == ("*" f) { print $1; exit }' "$checksums")"
  if [ -z "$expected" ]; then
    echo "install.sh: checksum entry not found for $fname" >&2
    exit 1
  fi
  if command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "$file" | awk '{print $1}')"
  elif command -v shasum >/dev/null 2>&1; then
    actual="$(shasum -a 256 "$file" | awk '{print $1}')"
  else
    echo "install.sh: sha256sum or shasum is required for checksum verification" >&2
    exit 1
  fi
  if [ "$actual" != "$expected" ]; then
    echo "install.sh: SHA256 mismatch for $fname (expected $expected, got $actual)" >&2
    exit 1
  fi
}

ensure_path_rc() {
  install_dir="$1"
  case ":$PATH:" in
    *":$install_dir:"*) return 0 ;;
  esac

  shell_name="$(basename "${SHELL:-sh}")"
  case "$shell_name" in
    zsh)
      rc_file="$HOME/.zshrc"
      line="export PATH=\"$install_dir:\$PATH\" # bridgeSwarm"
      ;;
    bash)
      rc_file="$HOME/.bashrc"
      line="export PATH=\"$install_dir:\$PATH\" # bridgeSwarm"
      ;;
    fish)
      rc_file="$HOME/.config/fish/config.fish"
      line="fish_add_path \"$install_dir\" # bridgeSwarm"
      ;;
    *)
      rc_file="$HOME/.profile"
      line="export PATH=\"$install_dir:\$PATH\" # bridgeSwarm"
      ;;
  esac

  mkdir -p "$(dirname "$rc_file")"
  if [ -f "$rc_file" ] && grep -Fq "# bridgeSwarm" "$rc_file"; then
    return 0
  fi
  printf '\n%s\n' "$line" >> "$rc_file"
  echo "Added $install_dir to $rc_file (restart your shell or run: export PATH=\"$install_dir:\$PATH\")"
}

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT INT TERM

OS="$(detect_os)"
ARCH="$(detect_arch "$OS")"

RAW_VERSION="$BSWARM_VERSION"
if [ "$RAW_VERSION" = "latest" ]; then
  if [ -n "$FROM_DIR" ]; then
    echo "install.sh: --version <v> is required when using --from-dir" >&2
    exit 1
  fi
  RAW_VERSION="$(resolve_latest_version)"
fi

CLEAN_VERSION="${RAW_VERSION#v}"
TAG_VERSION="v${CLEAN_VERSION}"
ARCHIVE_NAME="bswarm-${CLEAN_VERSION}-${OS}-${ARCH}.tar.gz"
ARCHIVE_PATH="$TMP_DIR/$ARCHIVE_NAME"
CHECKSUMS_PATH="$TMP_DIR/checksums.txt"

if [ -n "$FROM_DIR" ]; then
  if [ ! -f "$FROM_DIR/$ARCHIVE_NAME" ]; then
    echo "install.sh: archive not found: $FROM_DIR/$ARCHIVE_NAME" >&2
    exit 1
  fi
  if [ ! -f "$FROM_DIR/checksums.txt" ]; then
    echo "install.sh: checksums.txt not found in $FROM_DIR" >&2
    exit 1
  fi
  cp "$FROM_DIR/$ARCHIVE_NAME" "$ARCHIVE_PATH"
  cp "$FROM_DIR/checksums.txt" "$CHECKSUMS_PATH"
else
  if [ -n "$BSWARM_DOWNLOAD_BASE_URL" ]; then
    BASE_URL="${BSWARM_DOWNLOAD_BASE_URL%/}"
  else
    BASE_URL="https://github.com/${BSWARM_REPO}/releases/download/${TAG_VERSION}"
  fi
  echo "Downloading ${ARCHIVE_NAME} (${TAG_VERSION})..."
  http_get "${BASE_URL}/${ARCHIVE_NAME}" "$ARCHIVE_PATH"
  http_get "${BASE_URL}/checksums.txt" "$CHECKSUMS_PATH"
fi

verify_sha256 "$ARCHIVE_PATH" "$CHECKSUMS_PATH"

EXTRACT_DIR="$TMP_DIR/extract"
mkdir -p "$EXTRACT_DIR"
tar -xzf "$ARCHIVE_PATH" -C "$EXTRACT_DIR"

BIN_SRC="$EXTRACT_DIR/bswarm"
if [ ! -f "$BIN_SRC" ]; then
  echo "install.sh: expected binary 'bswarm' not found in archive" >&2
  exit 1
fi

mkdir -p "$BSWARM_INSTALL_DIR"
TMP_TARGET="$BSWARM_INSTALL_DIR/.bswarm.tmp.$$"
cp "$BIN_SRC" "$TMP_TARGET"
chmod 0755 "$TMP_TARGET"
mv -f "$TMP_TARGET" "$BSWARM_INSTALL_DIR/bswarm"
ln -sf "bswarm" "$BSWARM_INSTALL_DIR/bridgeswarm"

if [ "$NO_PATH" -eq 0 ]; then
  ensure_path_rc "$BSWARM_INSTALL_DIR"
fi

"$BSWARM_INSTALL_DIR/bswarm" version
"$BSWARM_INSTALL_DIR/bridgeswarm" version

if [ "$RUN_SETUP" -eq 1 ]; then
  "$BSWARM_INSTALL_DIR/bswarm" install
else
  echo ""
  echo "Installed bswarm and bridgeswarm to $BSWARM_INSTALL_DIR."
  echo "Next step: run 'bswarm install' to register MCP, skills, and the Hive Board service."
fi
