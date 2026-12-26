#!/usr/bin/env bash
# Install dependencies, build the client and the server (Node 22.12+ and Go 1.26+ required).
set -euo pipefail
cd "$(dirname "$0")"
command -v node >/dev/null || { echo "Node 22.12+ is required"; exit 1; }
npm ci
npm run build:client
command -v go >/dev/null || { echo "Go (https://go.dev/dl) is required"; exit 1; }
make server
echo "Build done. Start with ./run.sh"
