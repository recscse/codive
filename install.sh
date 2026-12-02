#!/usr/bin/env bash
set -euo pipefail

# codive installer for macOS and Linux.
# Usage: curl -fsSL https://recscse.github.io/codive/install.sh | bash

echo "Installing codive (local-first code context engine)..."

INSTALL_DIR="${HOME}/.local/bin"
mkdir -p "$INSTALL_DIR"
TARGET_BIN="$INSTALL_DIR/codive"

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$OS" in
  linux|darwin) ;;
  *) echo "Unsupported operating system: $OS" >&2; exit 1 ;;
esac
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH" >&2; exit 1 ;;
esac

INSTALLED=0
TMP_DIR="$(mktemp -d)"
cleanup() { rm -rf "$TMP_DIR"; }
trap cleanup EXIT

# Prefer a published binary, but verify its release checksum before extraction.
if command -v curl >/dev/null 2>&1; then
  LATEST_URL="$(curl -fsSLI -o /dev/null -w '%{url_effective}' https://github.com/recscse/codive/releases/latest 2>/dev/null || true)"
  TAG="${LATEST_URL##*/}"
  if [ -n "$TAG" ] && [ "$TAG" != "latest" ]; then
    ASSET="codive_${TAG}_${OS}_${ARCH}.tar.gz"
    BASE_URL="https://github.com/recscse/codive/releases/download/$TAG/$ASSET"
    if curl -fsSL "$BASE_URL" -o "$TMP_DIR/$ASSET" 2>/dev/null &&
       curl -fsSL "$BASE_URL.sha256" -o "$TMP_DIR/$ASSET.sha256" 2>/dev/null; then
      EXPECTED="$(awk 'NR == 1 {print $1}' "$TMP_DIR/$ASSET.sha256")"
      if command -v sha256sum >/dev/null 2>&1; then
        ACTUAL="$(sha256sum "$TMP_DIR/$ASSET" | awk '{print $1}')"
      elif command -v shasum >/dev/null 2>&1; then
        ACTUAL="$(shasum -a 256 "$TMP_DIR/$ASSET" | awk '{print $1}')"
      else
        ACTUAL=""
      fi
      if [ -n "$EXPECTED" ] && [ "$EXPECTED" = "$ACTUAL" ]; then
        tar -xzf "$TMP_DIR/$ASSET" -C "$TMP_DIR"
        if [ -x "$TMP_DIR/codive" ] && "$TMP_DIR/codive" version --no-color >/dev/null 2>&1; then
          install -m 0755 "$TMP_DIR/codive" "$TARGET_BIN"
          INSTALLED=1
        fi
      else
        echo "Release checksum verification failed; will try a source build if Go is installed." >&2
      fi
    fi
  fi
fi

# Fall back to a source build when a verified release binary is unavailable.
if [ "$INSTALLED" -ne 1 ]; then
  if command -v go >/dev/null 2>&1; then
    echo "Building codive with Go..."
    if GOBIN="$INSTALL_DIR" go install github.com/recscse/codive@latest &&
       [ -x "$TARGET_BIN" ] &&
       "$TARGET_BIN" version --no-color >/dev/null 2>&1; then
      INSTALLED=1
    fi
  fi
fi

if [ "$INSTALLED" -ne 1 ]; then
  echo "Installation failed: no verified release binary was installed and the Go source-build fallback was unavailable or failed." >&2
  echo "Download a binary from https://github.com/recscse/codive/releases or install Go and retry." >&2
  exit 1
fi

case ":$PATH:" in
  *":$INSTALL_DIR:"*) ;;
  *)
    for rc in "$HOME/.profile" "$HOME/.bashrc" "$HOME/.zshrc"; do
      if [ -f "$rc" ] && ! grep -Fq "$INSTALL_DIR" "$rc"; then
        printf '\nexport PATH="%s:$PATH"\n' "$INSTALL_DIR" >> "$rc"
      fi
    done
    export PATH="$INSTALL_DIR:$PATH"
    ;;
esac

echo "codive installed and verified at $TARGET_BIN"
echo "Next: cd into a repository and run 'codive setup'."
