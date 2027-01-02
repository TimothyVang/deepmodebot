# spec-rubric

**Use when:** every write, build, fix, refactor, or delivery task across Antigravity (`agy`), Claude Code (`claude`), Codex (`codex`), and `omp` (including Size **S** as a 1-item board; read-only questions with zero edits skip it).

Decomposing work into explicit specs, scoring each 0-100 with an actionable delta (*what is left to reach 100*), and requiring external proof for `100` combines **Rubric-Guided Iterative Self-Refinement** (Self-Refine, Reflexion, CRITIC, RefineBench, RubricRefine) with fail-closed hook enforcement.

Tools: native Blood `dmb start` / `dmb prove` / `dmb checkpoint` / `dmb resume` (zero-friction deepwork facade) and `dmb spec` / `dmb gate spec` (low-level rubric commands).

## Anchored scale (no uncalibrated vibes)

- `0` = missing / not started
- `25` = planned or stubbed
- `50` = core path written, incomplete
- `75` = implemented, edge cases or negative checks missing
- `80` = **hard ceiling** for unverified WIP (`dmb spec update` rejects any score `> 80`)
- `100` = **verified with proof** (reachable ONLY via `dmb prove` / `dmb spec verify` running a non-trivial check or critic-approved artifact)

## Loop

1. **Lock specs before editing.** Run `dmb start --root . --slug <slug> --title "<goal>" --spec "S1|<title>|cmd:<proof>" --owned-file <path>` (or use `--specs-json`). Repeat `--owned-file` per task path. Edit and run `dmb prove` in the returned worktree. For Auto-Ship, require its remote SHA confirmation before reporting delivery. For manual boards, use `dmb spec init` with `--subcheck "S1|c1|<label>|test:<test command>"` and `--specs-json`. Trivial/bypass proof commands (`true`, `echo`, `|| true`, `--no-cov`, `--skip-gates`) and version commands (`go version`, `node --version`) are rejected.
2. **Track gaps below 100.** Use `dmb spec update --root . --slug <slug> --id S1 --score <0|25|50|75|80> --gap "<exact delta left>" --next "<exact action>"` (or `--check c1=pass` to derive WIP score from binary subchecks).
3. **Prove 100 externally.** Run `dmb prove --root . --slug <slug> --id S1` (or `dmb spec verify --root . --slug <slug> --id S1`). It executes the locked proof command, records exit code + output digest + current repo tree hash, refreshes the `dmb gate quality` receipt, and sets `score = 100` only on exit `0`. Failing proofs demote the spec and record the failing tail in `gap_to_100`. A passing proof is still held below 100 when a test changed since the board was created checks nothing, already passed before the change, or was deleted with no replacement. For a refactor that keeps behavior, log why with `dmb note --root . --slug <slug> --spec-id S1 --decision 'tests exempt: <why>'` and prove again.
4. **Lock against regressions.** Any later change to file contents marks earlier `100` specs **stale** (`tree_sha != verified_tree_sha`). Staging, committing and branch switches that keep the same contents do not, so prove once and then commit. Run `dmb spec reverify-all --root . --slug <slug>` (or `dmb prove --root . --slug <slug>`) after final edits; regressions auto-demote to `50`. Proofs time out after 1800 s by default (`--timeout <seconds>`). A proof of `dmb gate ci run --full --root .` reuses the passing full-CI run for the same contents, so the spec proof and the pre-merge CI receipt share one run.
5. **Pause cleanly or resume across compactions.** Run `dmb checkpoint --root . --slug <slug> --pause --reason "<why>"` to authorize clean `wip:`/`test(repro):` commits on non-default branches and clean stops without forging `100`s. Recover after compaction, restarts, or harness handoffs with `dmb resume --root . [--slug <slug>]` (or `dmb spec attach`).
6. **Prosecute 100s on M/L.** `dmb self-grill bundle` automatically loads the active Spec-to-100 board so the fresh-context Prosecutor tries to disprove every `100/100`.

Use `test:` for a Cargo test, Node TAP or Python unittest summary. Empty, ignored, skipped or failed selections do not count. Use `cmd:` for non-test checks. Give every subcheck its own distinct command (`proof_kind` and `proof_cmd` in JSON); WIP checkmarks are not evidence. A label-only subcheck cannot be verified. Keep verification in the target worktree: a receipt from a different checkout is not portable.

## Hard hook enforcement (Antigravity, Claude Code, omp)

- **Auto-arm:** `PreInvocation` (`agy`), `UserPromptSubmit` (`claude`), and `before_agent_start` (`omp`) arm the session and inject the Spec-to-100 contract. Opt out only via `DEEPMODEBOT_SPEC_RUBRIC=0` or `.deepmodebot.json` `"specRubric": false`.
- **Spec-First write gate:** `PreToolUse` / `tool_call` blocks non-`.scratch` repo edits until `dmb start` or `dmb spec init` locks the board.
- **Anti-tamper:** direct edits or shell mutations targeting `.scratch/spec-rubric/*.db` are denied; SQLite score edits without valid receipts fail `dmb spec verdict`.
- **No ship under 100:** `git commit`, `git push`, `gh pr create`, and `gh pr merge` are blocked until `dmb spec verdict` passes (except `wip:` / `test(repro):` commits on non-default branches with an active `dmb checkpoint --pause`).
- **Stop gate:** `Stop` (`agy`/`claude`) and `session_stop` (`omp`) ask the session to keep going while a board it owns is unfinished. They never halt a session, and a session without its own board stops freely. To stop early, run `dmb checkpoint --pause --reason "..."`. Genuinely blocked items require `dmb spec block --evidence ... --unblock ...`.

**Done when** every spec is `100/100` with fresh proof (`dmb gate spec` exits 0) and reported in the reply scoreboard.
