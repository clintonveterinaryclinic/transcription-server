#!/usr/bin/env bash
# Builds the server as one file that doesn't need anything else: dist/transcription-server
#
# Usage: ./build.sh [amd64|arm64]
# Without a processor, it's the one of this computer. Only needs Docker.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"

if [ ! -d local-dev/proto ]; then
  echo "There are no protos. Run: git submodule update --init" >&2
  exit 1
fi

platform=()
case "${1:-}" in
  "") ;;
  amd64 | arm64) platform=(--platform "linux/$1") ;;
  *) echo "Usage: ./build.sh [amd64|arm64]" >&2; exit 1 ;;
esac

docker build "${platform[@]}" \
  --build-arg "VERSION=$(git describe --tags --always --dirty 2>/dev/null || echo dev)" \
  --target binary --output dist .
echo "Built dist/transcription-server"
