---
name: deep
description: "Zero-human-thought deepwork autopilot (/deep): decodes messy prompts, clarifies ambiguous intent once upfront, then autonomously runs 5-verb deepwork (dmb start/note/prove/checkpoint/resume), SOTA research, gap-audit, build, gates, and proof."
---

# /deep

Read `skill://deepmodebot` (`../deepmodebot/SKILL.md` from this folder, or `~/.gemini/config/plugins/deepmodebot/skills/deepmodebot/SKILL.md` in Antigravity) and run **Route** (`Steps 0-5`). In Antigravity, `skill://<name>/<path>` resolves to `../<name>/<path>` (or via `omp_resolve`).

- **0. Confirm intent first:** Apply the main skill's Route Step 0 before prompt upgrades, routing, or execution. Carry its intent statement into the chosen workflow.
- **1. Orient, semantic route & full-scope leverage map:** On write tasks, initialize in one shot via `dmb start --root . --slug <slug> --title "<goal>" --spec "S1|<spec>|cmd:<proof>"` (or `dmb resume --root .` if resuming an active board). Use `dmb autoroute menu --prompt "<req>" --json` -> JSON -> `dmb autoroute verify --prompt "<req>" --decision-stdin --strict --json` (headless: `dmb autoroute route --prompt "<req>" --json`).
  Automatically chain **research** / **prior-art** (`dmb research` + `dmb trending` + `dmb net fetch-papers`) and `dmb prompt suggest --root . --limit 0 --json` (`dmb gate gap`) so open/audit goals reveal **100% of verified high-leverage tasks** across all subsystems (never capped at 1-3), and default to **Hardcore Mode**.
- **2. Deepwork execution, Spec-to-100 & proof:** Log hypotheses and anti-thrash pivots with `dmb note`, prove specs atomically with `dmb prove` (updates Spec-to-100 + refreshes `dmb gate quality` receipt), checkpoint cleanly with `dmb checkpoint`, keep writes inside root, pass `dmb gate slop|quality|reward|spec|ui|perf|sec|gap` + `dmb gate ci run --cached` + real-artifact proof + `dmb self-grill`, leave ordinary local S/M edits uncommitted, and use Opening a PR + the 3-seat verifier panel when publishing.

Apply this to what the user asked for.
