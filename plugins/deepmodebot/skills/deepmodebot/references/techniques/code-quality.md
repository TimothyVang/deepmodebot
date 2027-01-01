# code-quality

**Use when:** writing or refactoring non-trivial functions, auditing maintainability or cognitive/cyclomatic/NPath complexity, weighing a speed-vs-clarity tradeoff, or polishing a codebase after a large rewrite or language port.

Tests prove behavior, not maintainability. Agents pass tests while quietly accumulating nested branches, stringly-typed flags, and monolithic functions. Turning subjective "vibes" into fast, directional complexity feedback lets the agent spot and simplify weak code on its own while context is fresh.

Tool: `dmb gate quality` (aliases `dmb quality`, `dmb codequality`, `deepmodebot gate quality`). Standalone native Blood across Python, TS/JS, Rust, Go, Java, C/C++, C#, BAML, Swift, Kotlin, and Zig. `scan` and `diff` exit `0` and record a fresh tree-bound receipt under `.scratch/code-quality/receipt.json` (also refreshed automatically by `dmb prove`); `verdict` / `hook-check` / `dmb gate slop` enforce the fail-closed backpressure contract below without blind numeric caps.

## Fail-closed enforcement (no blind numeric caps)

Enforced across Antigravity (`PreToolUse` / `Stop`), Claude Code (`PreToolUse` / `Stop`), `omp` (`tool_call` / `session_stop`), and `dmb gate slop`:

- **Fresh-check receipt required:** When production functions change, pre-ship (`git commit`, `git push`, `gh pr create`, `gh pr merge`) and `Stop` require a fresh `dmb gate quality` receipt whose SHA-256 matches the current code tree (including staged-vs-worktree mismatch checks). Docs-only, test-only, and constant-only edits pass with zero friction.
- **Hard-block anti-gaming wrappers:** Newly added trivial pass-through forwarding wrappers are blocked outright by hooks and `dmb gate slop` and cannot be acknowledged via `ack` (builtin 1-liners like `str(x)` are exempt).
- **Simplify-or-justify severe hotspots:** Severe regressions (`cognitive` +4 or +3 at >=15, `cyclomatic` +4, `nesting` +2 at >=3, `exits` +3 at >=5, `npath` >=4x at >=256) or severe new outliers (`cognitive >= 25` or `nesting >= 5`) block shipping, `Stop`, and `dmb gate slop` until either simplified and re-checked OR justified via `dmb gate quality ack --root . --fn "<file::name>" --reason "<concrete tradeoff>"`.
- **Stale-on-worsening + Prosecutor audit:** Each `ack` rejects vague excuses (`< 15` chars or boilerplate), binds to exact metrics (invalidating automatically if complexity worsens), and surfaces in `dmb self-grill bundle` for fresh-context Prosecutor review.
- **Anti-tamper & opt-out:** Direct edits/deletes to `.scratch/code-quality/` and `--skip-code-quality` / `--no-code-quality` flags are blocked. Users can explicitly opt out via `DEEPMODEBOT_CODE_QUALITY=0` or `.deepmodebot.json` `{"codeQuality": false}`.

## Check-as-you-go workflow

1. **Check after each finished function or feature slice, not only at the end.** Run `dmb gate quality --functions [PATHS...]` after finishing a cohesive unit (typically 2-7 calls per M/L task) and scan the top outliers: functions much more complex, deeper nested, or longer than their peers.
   Done when outliers in the touched files have been read and either simplified or explicitly justified.
2. **Read the flagged code before changing it.** Metrics point your eyes where to spend tokens; they never replace reading. A flat union/dispatch table with many cases can be cleaner than a deep hierarchy.
   Done when every edit improves actual reader load with tests still green.
3. **Never hill-climb the numbers.** Splitting a function or adding pass-through wrappers solely to shrink a complexity number makes the code harder to follow by scattering logic across call hops. Watch the competing counter-metrics (`trivial_wrappers` and `tiny_functions_pct`) alongside complexity (`cognitive`, `cyclomatic`, `npath`, `nesting`, `exits`) and structural erosion (`high_cc_mass_pct` = share of `cyclomatic * sqrt(lines)` in functions with `CC > 10`).
   Done when zero trivial forwarding wrappers were introduced to game complexity.
4. **Weigh tradeoffs explicitly.** When an optimization or edge-case fix yields a tiny gain at a steep complexity cost, check `dmb gate quality diff --base HEAD` and revert, simplify, or record a concrete `ack --fn ... --reason "..."` before keeping it.
   Done when every blocking regression or severe outlier is simplified or backed by a valid, concrete `ack`.
5. **Compare side-by-side.** Quality is far easier to recognize comparatively than in isolation. Run `dmb gate quality diff --base <ref> --markdown` (also auto-attached in `dmb self-grill bundle`) to inspect worse vs better functions before shipping.
   Done when `dmb gate quality verdict --root . --require-receipt` passes cleanly.
## Idiomatic Bad/Good patterns

Use concrete contrasts rather than vague "write clean code" reminders:

- **Closed types over stringly-typed flags:** use an enum, tagged union, or literal union instead of open `string`/`int` status codes that accept typos and require catch-all fallthrough branches.
- **Exhaustive dispatch or lookup table over `if` chains:** replace multi-branch `if/else if` ladders on fixed variants with `match`/switch or a map lookup so new variants fail at compile/check time.
- **Early returns / guard clauses over pyramid nesting:** validate and exit at the top of the function so failure states leave the reader's mental stack immediately.
- **Declarative pipelines over mutating accumulator loops:** prefer `filter`/`map`/`flat_map` or Python comprehensions when idiomatic (avoid unnecessary closure allocations inside Python/JS hot loops).
- **Validate once at boundaries; never return sentinel values:** construct validated types at entry boundaries and raise/return typed errors rather than `-1`, `""`, or silent default placeholders.
- **Discriminated states over parallel optionals:** model mutually exclusive states (`Running | Done(result) | Failed(err)`) instead of nullable field bags (`result?` + `error?`).
- **No forwarding wrappers:** delete functions whose entire body forwards the same arguments to one call; keep a wrapper only when it fixes an argument, converts types, or handles errors.

## Two-pass rewrites and dependency graphs

- **Full-codebase rewrites / ports:** freeze an executable equivalence oracle first, execute Pass 1 as a 1:1 file-by-file mechanical port with zero simultaneous refactoring (skimming output continuously), then execute Pass 2 using `dmb gate quality --functions` to polish real hotspots while keeping the oracle 100% green (`references/playbooks/refactoring.md`).
- **Package/module dependency discipline:** prevent agents from inventing tangled packages or pulling unwanted dependencies by locking layer/import rules in `.deepmodebot/policy.xml` `<boundaries>` (`dmb gate slop` enforces them deterministically).

## Provenance

- Source video: [AI Agents Can Rewrite Entire Codebases... But Can They Write GOOD Code?](https://www.youtube.com/watch?v=pg9lbGDUZUs) (Boundary / AI That Works, 2026-12-04; timestamps 0:00, 13:35-27:05, 28:48-43:15, 48:16-50:54).
- First-party companions: [Teaching Agents to Write Maintainable Code](https://boundaryml.com/blog/teaching-agents-to-write-maintainable-code), `BoundaryML/baml-action` (`compare.baml` significance thresholds), and [SlopCodeBench](https://www.scbench.ai/) (`arXiv:2603.24755`, `mass.py` structural erosion and `waste.py` wrapper detection).
- Full verified capture archive (transcript, 20 frames, lessons, SHA-256 manifest): `AI Video References/2026-12-05-boundary-code-quality-pg9lbGDUZUs` ([Drive folder](https://drive.google.com/drive/folders/1-8PM2BWHY93frNP_7Fgvybr-SmESCPCn), member `lessons-learned/lessons.md`).

**Done when** touched production functions have a fresh `dmb gate quality` receipt, zero new trivial wrappers exist, and every severe regression or outlier is simplified or backed by a concrete `ack` audited in `dmb self-grill`.
