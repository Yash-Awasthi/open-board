#!/usr/bin/env bash
# Build the board, put it on PATH, and wire every detected MCP client.
# Override the destination with OB_BIN_DIR; extra arguments go to `ob install`.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
bin="${OB_BIN_DIR:-$HOME/.local/bin}"
mkdir -p "$bin"
cd "$root"
go build -o "$bin/ob" ./cmd/ob
echo "built $bin/ob"
case ":$PATH:" in
  *":$bin:"*) ;;
  *) echo "note: add $bin to PATH with:  export PATH=\"$bin:\$PATH\"" ;;
esac
exec "$bin/ob" install "$@"
