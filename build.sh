#!/usr/bin/env bash
# Build the client and the server (Go 1.26+ required).
set -euo pipefail
cd "$(dirname "$0")"
command -v go >/dev/null || { echo "Go 1.26+ (https://go.dev/dl) is required"; exit 1; }
make build server
echo "Build done. Start with ./run.sh"
