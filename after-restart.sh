#!/usr/bin/env bash
# Run after every macOS restart: macOS drops the packet filter rule behind the
# host.container.internal alias, through which containers reach Ollama on the Mac's
# localhost. The alias stays listed, so it is deleted and created again.
#
# Usage: ./after-restart.sh   (asks for the admin password)
set -euo pipefail

domain="host.container.internal"

sudo container system dns delete "$domain" || true
sudo container system dns create "$domain" --localhost 203.0.113.113

echo "Ollama from a container: $(
    container run --rm --progress none docker.io/curlimages/curl:latest \
        --silent \
        --fail \
        --max-time 5 \
        "http://$domain:11434/api/version"
)"
