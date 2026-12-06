#!/usr/bin/env bash
# Pure Rust Claude Code hook wrapper: delegates directly to `dmb hook claude` (zero Python).
set -euo pipefail
mode="${1:-enforce}"
shift || true
exec dmb hook claude "$mode" "$@"
