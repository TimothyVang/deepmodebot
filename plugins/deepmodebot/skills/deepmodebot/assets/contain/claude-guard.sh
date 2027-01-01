#!/usr/bin/env bash
# Claude Code hook wrapper for Blood: delegates directly to `dmb hook claude` (zero Python).
set -euo pipefail
mode="${1:-enforce}"
shift || true
exec dmb hook claude "$mode" "$@"
