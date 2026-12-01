# mutation-testing

**Use when:** a diff adds or changes source and the tests that came with it might be check theater (green, yet blind to the change), when coverage is high but bugs still slip through, or before trusting tests written by an agent. A test earns its place only if it fails when the diff's behavior is broken (mutation-guided test generation, Meta ACH, FSE 2025).

## Run the gate

`deepmodebot gate mutate run --root <repo> --base <BASE> [--test-cmd CMD] [--max-mutants 8] [--timeout 60] [--seed 0] [--min-score 0.6] [--json]`

Run it after the change and its tests are written, with `BASE` pinned before the work began. Exit 0 only when `ok`. JSON: `{ok, score, killed, survived: [...], survived_boundary: [...], invalid, timeouts, mutants: [...], violations, notes}`.

## What it does

1. **Selects only changed, non-test source lines.** The diff `BASE..worktree` (plus untracked files) is parsed for Python, JS/TS, Go and Rust. Tests, docs, config and `.scratch/` are skipped; so are Python `__main__` blocks and Rust `#[cfg(test)]` tails. Strings, comments, docstrings and regex literals are masked out, never mutated.
2. **Generates deterministic mutants.** Operators: `==`/`!=`, `<`/`<=`, `>`/`>=`, `and`/`or`, `&&`/`||`, binary `+`/`-`, `True`/`False`, dropped guard (`if cond` becomes `if True` or `if False`), return-constant swap (`0`/`1`, booleans, non-empty string to empty), removed `not`/`!`. `--seed` shuffles the candidates, spreading them over distinct lines first; `--max-mutants` caps the valid ones evaluated.
3. **Never touches your tree.** The baseline and every mutant run in a fresh copy under `<root>/.scratch/tmp/mutate-*` (tracked and untracked files; a root `node_modules` is linked in). The copy is removed even on timeout or crash. Use root-relative paths in `--test-cmd`: the copy is the working directory.
4. **Baseline first.** The unmutated copy must pass, and the auto-detected runner must execute at least one test; otherwise `baseline-red` or `baseline-timeout` and no mutant runs.
5. **Kills or survives.** A mutant is **killed** when the test command fails. It **survives** when the tests stay green: a violation naming `file:line`, the original and the mutated line. A run past `--timeout` is a `timeout` violation, never a kill and never a survivor.
6. **Invalid mutants are replaced.** A mutant that does not parse (`compile()`, `node --check`) or compile (Go and Cargo build failures, JS syntax errors) is counted `invalid`, never as killed, and the next candidate takes its place.

## Test command

Auto-detected per language: `pytest` (or `unittest discover`), `node --test` (or `npm test` when `package.json` defines a real `test` script), `go test ./...`, `cargo test`. `--test-cmd` overrides it as an argv without a shell and applies to every language in the diff. Narrow it (one test file) to speed up large suites.

## Fail-closed outcomes

- `no-mutable-lines`: changed source without a single mutable line fails; a diff of only tests, docs and config passes with the note. Unsupported languages (shell, C, ...) count as source here.
- `test-command-error`: the command is missing or cannot be detected.
- `no-valid-mutants`: every candidate was invalid.
- `survived-mutant` / `survived-boundary` while `score < --min-score` (default `0.6`). Boundary rel-swaps (`<`<->`<=`, `>`<->`>=`) are frequently equivalent (behavior-identical), so they are reported apart as `survived_boundary` (still counted in the score); `survived` holds the rest. A human judges the boundary ones; the coordinator may raise `--min-score` per task (`1.0` = any survivor fails).

## Kill the survivors

Replace tautological or mock-heavy assertions with observable-behavior checks (`references/principles/test-behavior-not-implementation.md`), add the boundary case the mutant exposed (the `<` vs `<=` input, the unauthorized caller, the idempotent retry), or add shrinkable property-based invariants (`Hypothesis`, `fast-check`, `proptest`) for round-trip, idempotence, or conservation. Never edit the gate, its threshold, or the mutants to pass.

**Done when** `deepmodebot gate mutate run` exits 0 with every non-equivalent mutant killed on the final diff, and `git status` shows no leftover mutation or `mutate-*` directory.
