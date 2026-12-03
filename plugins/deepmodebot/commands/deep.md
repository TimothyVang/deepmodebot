---
description: "Zero-human-thought autopilot (/deep): decodes messy prompts, asks 1-3 clarifying choices upfront ONLY when human intent is genuinely ambiguous, then autonomously chains SOTA research, gap-audit, Hardcore Mode build, gates, real-app proof, and self-grill."
argument-hint: "<raw human thought, bug, URL/org, feature, PR, or messy multi-part goal>"
---

Read `skill://deepmodebot` and run the **Zero-Human-Thought Autopilot** (`Route` Steps `0-5`). Let `<deepmodebot skill>` be the disk directory `skill://deepmodebot` resolves to (`${CLAUDE_PLUGIN_ROOT}/skills/deepmodebot` in Claude Code plugin installs).

- **0. Confirm intent first:** Apply the main skill’s Route Step 0 before prompt upgrades, routing, or execution. Carry its intent statement into the chosen workflow.
- **1. Semantic route:** Orient via `workspace_map.py`, then run `autoroute.py menu --json` → LLM JSON → `autoroute.py verify --strict --json` (headless: `autoroute.py route --json`). On `APPROVED`, open every `locked_plan.read_targets` entry in order, as a URI in omp or relative to the named skill's root in other harnesses.
  Automatically chain adversarial SOTA **research** / **prior-art** (`gap_audit.py` + `trending.py` + `dmb-net`) and `prompt_tools.py suggest --root "<root>" --limit 0` (`deepmodebot gate gap`) so open/audit goals surface **100% of verified high-leverage tasks** across all subsystems (`Wave 1 P0` / `Wave 2 P1` / `Wave 3 P2`, never capped at 1–3), and default to **Hardcore Mode**.
- **2. Full-scope build, Spec-to-100 & Agentic-Loop gates:** Lock every deliverable in `spec_rubric.py init` BEFORE editing repo files (even Size S = 1 spec), reuse `.deepmodebot/primitives.yaml` + linked ADRs, prove `100` ONLY via `verify` + `reverify-all` (`deepmodebot gate spec`), pass `deepmodebot gate slop|reward|spec|loop|ui|perf|sec|gap` + real-artifact proof + **self-grill**, file durable `friction` (or `friction none --checked`) before stopping, leave ordinary local S/M edits uncommitted, and use Opening a PR (`Door`/`Cleanup`/`System recap` + `ship-tick`) + the 3-seat verifier panel when publishing.
Request: $ARGUMENTS
