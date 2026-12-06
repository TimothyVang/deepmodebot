---
name: tournament
description: "12-agent receipt-verified tournament bracket (/tournament) surfacing Champion, Runner-Up, and the Full Ranked High-Leverage Portfolio."
---

# /tournament

Read `skill://deepmodebot` (`../deepmodebot/SKILL.md` from this folder, or `~/.gemini/config/plugins/deepmodebot/skills/deepmodebot/SKILL.md` in Antigravity) for **Contain the work**, **Secrets**, and **Autonomy** subscription rules, then read `skill://deepmodebot/references/techniques/tournament.md` (`../deepmodebot/references/techniques/tournament.md`) in full and run the **tournament** bracket on the user's goal. Outside a git repo, create a named project root first per **Contain the work** and keep every scratch or temp file inside `<root>/.scratch/`.

Initialize `<root>/.scratch/tournaments/<slug>/bracket.json` with `dmb tournament init --root . --slug <slug> --prompt-stdin`.
Fan out read-only contenders (`invoke_subagent` with `scout`/`researcher`, `run_workflow`, or harness equivalents), enforce verified receipts (`<repo-rel-path>:<line>`, public `https://...` URL, or `cmd:<probe> -> <output>`) on every pitch and rebuttal, run Round 1 clashes, semifinals, and the final with an independent read-only judge and optional single-insight grafting (`dmb tournament pitch|rebut|judge|status|render`), and present **Champion**, **Runner-Up**, and the **Full Ranked High-Leverage Portfolio (`1..N` across all pitched lenses)** before coding unless explicitly asked to build the winner immediately.

Apply this to what the user asked for.
