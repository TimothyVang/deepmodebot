#!/usr/bin/env bash
set -euo pipefail

# Release that ships the worker, f2p and mutation gates. Bump together with the Deepmode release.
DEEPMODEBOT_VERSION="${DEEPMODEBOT_VERSION:-0.11.14}"

apt-get update
apt-get install -y --no-install-recommends git nodejs npm ca-certificates libsqlite3-0

npm install -g "deepmodebot@${DEEPMODEBOT_VERSION}"
ln -sfn "$(npm root -g)/deepmodebot" /opt/deepmodebot

test "$(dmb --runtime)" = deepmodebot-runtime:blood
available=$(dmb gate --help)
for gate in worker f2p mutate slop guardrails; do
  grep -Eq "(<|[|])$gate([|]|>)" <<<"$available"
done

mkdir -p /workspace/.scratch/tmp
git config --global user.name "deepmode-worker"
git config --global user.email "deepmode-worker@localhost"
