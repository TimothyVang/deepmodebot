#!/usr/bin/env bash
# Git and anti-reward-hacking guard wrapper for Blood: delegates directly to `dmb hook git`.
set -euo pipefail
exec dmb hook git "$@"
