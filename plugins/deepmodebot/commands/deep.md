---
description: "Zero-human-thought deepwork autopilot (/deep): decodes messy prompts, clarifies ambiguous intent once upfront, then autonomously runs 5-verb deepwork (dmb start/note/prove/checkpoint/resume), SOTA research, gap-audit, Hardcore Mode build, gates, real-app proof, and self-grill."
argument-hint: "<raw human thought, bug, URL/org, feature, PR, or messy multi-part goal>"
---

Read `skill://deepmodebot` and run the **Zero-Human-Thought Autopilot** (`Route` Steps `0-5`). In Claude Code, `skill://<name>/<path>` resolves to `${CLAUDE_PLUGIN_ROOT}/skills/<name>/<path>` (or `~/.claude/skills/<name>/<path>`).

- **0. Confirm intent first:** Apply Route Step 0 before prompt upgrades, routing, or execution. Carry its intent statement into the chosen workflow.
- **1. Orient, semantic route & leverage map:** On write tasks, initialize via `dmb start --root . --slug <slug> --title "<goal>" --spec "S1|<spec>|cmd:<proof>" --owned-file <path>` (repeat per path) or `dmb resume --root .` for an active board. Edit and prove only in the reported root. Use `--local-only` for holds or host restrictions. Run `dmb autoroute menu --prompt "<req>" --json` -> LLM JSON -> `dmb autoroute verify --prompt "<req>" --decision-stdin --strict --json` (headless: `dmb autoroute route --prompt "<req>" --json`) and open every `locked_plan.read_targets` entry in order.
  Automatically chain adversarial SOTA **research** / **prior-art** (`dmb research` + `dmb trending` + `dmb net fetch-papers`) and `dmb prompt suggest --root . --limit 0 --json` (`dmb gate gap`) so open/audit goals surface **100% of verified high-leverage tasks** across all subsystems (`Wave 1 P0` / `Wave 2 P1` / `Wave 3 P2`, never capped at 1-3), and default to **Hardcore Mode**.
- **2. Deepwork execution, Spec-to-100 gate & proof:** Log hypotheses and pivots with `dmb note`, checkpoint with `dmb checkpoint`, pass `dmb gate slop|quality|reward|spec|ui|perf|sec|gap` + `dmb gate ci run --cached` + real-artifact proof + `dmb self-grill` before final `dmb prove`. On published branches Auto-Ship pushes a new feature branch by default. Require verified remote SHA. Use Opening a PR + the 3-seat panel for requested PRs.

Request: $ARGUMENTS
