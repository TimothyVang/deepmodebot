---
name: suggest
description: "Map 100% of highest-leverage project tasks (/suggest) across all subsystems; output wave-ranked file:line-backed /deep prompts."
---

# /suggest

Read `skill://deepmodebot` (`../deepmodebot/SKILL.md` from this folder, or `~/.gemini/config/plugins/deepmodebot/skills/deepmodebot/SKILL.md` in Antigravity) for **Contain the work** and **Non-negotiables**, then read `skill://deepmodebot/references/techniques/suggest.md` (`../deepmodebot/references/techniques/suggest.md`) in full and run **suggest** on the active repository.

Run `dmb prompt suggest --root . --limit 0 --ui --json` (paired with `dmb gate gap --root . --json` and `dmb gate perf --root . --advisory --json` when relevant), verify every gap and overclaim against real files, drop false positives, add any domain/product/SOTA capability levers found in code/docs, and return the **complete wave-ranked High-Leverage Task Map (`1..N`, never truncated to 1-3)** grouped into `Wave 1 (P0)` / `Wave 2 (P1)` / `Wave 3 (P2)` with exact `file:line` receipts plus a link to `.scratch/gen-ui/suggest/index.html`.

Apply this to what the user asked for.
