# spec-rubric

**Use when:** every write, build, fix, refactor, or delivery task across Antigravity (`agy`), Claude Code, and `omp` (including Size **S** as a 1-item board; read-only questions with zero edits skip it).

Decomposing work into explicit specs, scoring each 0–100 with an actionable delta (*what is left to reach 100*), and requiring external proof for `100` combines **Rubric-Guided Iterative Self-Refinement** (Self-Refine, Reflexion, CRITIC, RefineBench, RubricRefine) with fail-closed hook enforcement.

Tool: `python -B "<this skill>/assets/spec-rubric/spec_rubric.py"` (`py -3 -B` on Windows), also `deepmodebot gate spec`.

## Anchored scale (no uncalibrated vibes)

- `0` = missing / not started
- `25` = planned or stubbed
- `50` = core path written, incomplete
- `75` = implemented, edge cases or negative checks missing
- `80` = **hard ceiling** for unverified WIP (`update` rejects any score `> 80`)
- `100` = **verified with proof** (reachable ONLY via `verify` running a non-trivial check or critic-approved artifact)

## Loop

1. **Lock specs before editing.** Run `spec_rubric.py init --root . --slug <slug> --session <id> --title "<goal>" --spec "S1|<title>|cmd:<proof>" ...` (supports `--subcheck "S1|c1|<label>"` and `--specs-json`). Trivial/bypass proof commands (`true`, `echo`, `|| true`, `--no-cov`, `--skip-gates`) are rejected.
2. **Track gaps below 100.** Use `spec_rubric.py update --id S1 --score <0|25|50|75|80> --gap "<exact delta left>" --next "<exact action>"` (or `--check c1=pass` to derive WIP score from binary subchecks).
3. **Prove 100 externally.** Run `spec_rubric.py verify --id S1`. It runs the locked proof command itself, records exit code + output digest + current repo tree hash, and sets `score = 100` only on exit `0`. Failing proofs demote the spec and record the failing tail in `gap_to_100`.
4. **Lock against regressions.** Any subsequent repo edit marks earlier `100` specs **stale** (`tree_sha != verified_tree_sha`). Run `spec_rubric.py reverify-all` after final edits; regressions auto-demote to `50`.
5. **Prosecute 100s on M/L.** `self_grill.py bundle` automatically loads the active Spec-to-100 board so the fresh-context Prosecutor tries to disprove every `100/100`.

## Hard hook enforcement (Antigravity, Claude Code, omp)

- **Auto-arm:** `PreInvocation` (`agy`), `UserPromptSubmit` (`claude`), and `before_agent_start` (`omp`) arm the session and inject the Spec-to-100 contract. Opt out only via `DEEPMODEBOT_SPEC_RUBRIC=0` or `.deepmodebot.json` `"specRubric": false`.
- **Spec-First write gate:** `PreToolUse` / `tool_call` blocks non-`.scratch` repo edits until `spec_rubric.py init` locks the board.
- **Anti-tamper:** direct edits or shell mutations targeting `.scratch/spec-rubric/*.db` are denied; SQLite score edits without valid receipts fail `verdict --strict`.
- **No ship under 100:** `git commit`, `git push`, `gh pr create`, and `gh pr merge` are blocked until `verdict --strict` passes.
- **Stop gate:** `Stop` (`agy`/`claude`) and `session_stop` (`omp`) block finishing while any non-blocked spec is `< 100` or stale (capped at 3 continuations per turn; genuinely blocked items require `spec_rubric.py block --evidence ... --unblock ...`).

**Done when** every spec is `100/100` with fresh proof (`deepmodebot gate spec` exits 0) and reported in the reply scoreboard.
