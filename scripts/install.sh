#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN_DIR="${COMMS_BIN_DIR:-$HOME/.local/bin}"
BIN_PATH="$BIN_DIR/comms"

cd "$REPO_ROOT"
go build -o ./comms ./cmd/comms

mkdir -p "$BIN_DIR"
# Remove the existing binary first so macOS Apple Silicon does not kill an overwritten Mach-O inode.
rm -f "$BIN_PATH"
cp ./comms "$BIN_PATH"
chmod 755 "$BIN_PATH"

"$BIN_PATH" install "$@"

case ":$PATH:" in
  *":$BIN_DIR:"*) ;;
  *)
    echo "Note: $BIN_DIR is not on your PATH. Add it to your shell profile to run 'comms' directly." >&2
    ;;
esac
