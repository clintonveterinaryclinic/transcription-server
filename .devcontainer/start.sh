#!/bin/sh

# Refresh local-dev
echo Refreshing local-dev...
git submodule update --init --remote --merge
echo Done!

# Add the apply alias once
grep -q "alias apply=" /home/vscode/.bashrc || \
  echo "alias apply='/workspaces/transcription-server/local-dev/apply-proto-go.sh'" >> /home/vscode/.bashrc

# Install the grpc go plugins
"$(dirname "$0")/install-proto-plugins.sh"
