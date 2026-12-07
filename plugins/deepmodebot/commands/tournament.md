---
description: "Run a 12-agent evidence-backed tournament bracket across architecture and research lenses, proposing Champion, Runner-Up, and the Full Ranked High-Leverage Portfolio"
argument-hint: "<open goal, subsystem, or 'find architecture and research gaps in ...'>"
---

Read `skill://deepmodebot` (`## Hard invariants, Containment & Autonomy`) and `skill://deepmodebot/references/techniques/tournament.md` in full, then run the **tournament** bracket on $ARGUMENTS. Outside a git repo, create a named project root first per `## Hard invariants, Containment & Autonomy` and keep every scratch or temp file inside `<root>/.scratch/`.

Initialize `<root>/.scratch/tournaments/<slug>/bracket.json` via `dmb tournament init --root . --slug <slug> --prompt-stdin`, lock the intent rubric before collecting pitches, then run `dmb tournament pitch|rebut|judge|status|render`. Require checkable receipts (`<repo-rel-path>:<line>`, public `https://...` URL, or `cmd:<probe> -> <output>`). Present Champion, Runner-Up, and the Full Ranked High-Leverage Portfolio before production edits. Discovery-only requests stop for a pick; an original build request continues with the Champion unless I asked to choose first or no candidate won.

Goal: $ARGUMENTS
