#!/usr/bin/env bash
set -euo pipefail

# Release that ships worker_gate.py. Bump together with the Deepmode release.
DEEPMODEBOT_VERSION="${DEEPMODEBOT_VERSION:-latest}"

apt-get update
apt-get install -y --no-install-recommends git python3 nodejs npm ca-certificates

npm install -g "deepmodebot@${DEEPMODEBOT_VERSION}"
ln -sfn "$(npm root -g)/deepmodebot" /opt/deepmodebot

test -f /opt/deepmodebot/plugins/deepmodebot/skills/deepmodebot/assets/worker-gate/worker_gate.py \
  || { echo "installed deepmodebot has no worker-gate; use a release that ships it" >&2; exit 1; }

mkdir -p /workspace/.scratch/tmp
git config --global user.name "deepmode-worker"
git config --global user.email "deepmode-worker@localhost"
