#!/usr/bin/env bash
set -euo pipefail

# Release that ships the worker, f2p and mutation gates. Bump together with the Deepmode release.
DEEPMODEBOT_VERSION="${DEEPMODEBOT_VERSION:-0.11.10}"

apt-get update
apt-get install -y --no-install-recommends git python3 nodejs npm ca-certificates

npm install -g "deepmodebot@${DEEPMODEBOT_VERSION}"
ln -sfn "$(npm root -g)/deepmodebot" /opt/deepmodebot

ASSETS=/opt/deepmodebot/plugins/deepmodebot/skills/deepmodebot/assets
for gate in worker-gate/worker_gate.py f2p-gate/f2p_gate.py mutation/mutation_gate.py local-ci/slop_gate.py guardrails/guardrails.py; do
  test -f "$ASSETS/$gate" \
    || { echo "deepmodebot@${DEEPMODEBOT_VERSION} is missing assets/$gate; use a release that ships worker, f2p, mutation, slop, and guardrails gates" >&2; exit 1; }
done

mkdir -p /workspace/.scratch/tmp
git config --global user.name "deepmode-worker"
git config --global user.email "deepmode-worker@localhost"
