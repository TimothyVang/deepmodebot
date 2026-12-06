#!/usr/bin/env bash
# Pure Rust git & anti-reward-hacking guard wrapper: delegates directly to `dmb hook git`.
set -euo pipefail
exec dmb hook git "$@"
