# deepwork

**Use when:** executing any write, build, fix, refactor, or multi-hour engineering effort across Antigravity (`agy`), Claude Code (`claude`), Codex (`codex`), and `omp`.

High-leverage engineering fails for four predictable reasons: scope drift, silent thrashing on a broken premise, context loss across compactions or restarts, and unverified "it should work" claims. Deepwork replaces ceremony with a 5-verb Blood workflow backed by durable repo-local state under `.scratch/`.

## The 5-verb zero-friction Blood interface

| Verb | Command | Purpose |
|---|---|---|
| **Start** | `dmb start --root . --slug <slug> --title "<goal>" --spec "S1\|<spec>\|cmd:<proof>" --owned-file <path>` | Repeat per task path. On a published branch work only in the returned isolated root. For a hold or restricted host use `--local-only` or `DEEPMODEBOT_AUTO_SHIP=off` before starting. |
| **Note** | `dmb note --root . --slug <slug> --hypothesis\|--probe\|--refuted\|--pivot "<entry>"` | Appends a timestamped entry to the compaction-proof Hypothesis Journal stored in the board and project memory. |
| **Prove** | `dmb prove --root . --slug <slug> [--id S1]` | Runs locked proofs and refreshes quality. Auto-Ship commits and pushes when all specs pass. Require verified branch and remote SHA. Retry rejected pushes with the same command in the same root. |
| **Checkpoint** | `dmb checkpoint --root . --slug <slug> [--pause --reason "..."]` | Saves a pause-safe WIP checkpoint; `--pause` explicitly authorizes `wip:` / `test(repro):` commits on non-default branches and clean stops without fake `100`s. |
| **Resume** | `dmb resume --root . [--slug <slug>]` | Prints a 10-line compaction/restart recovery digest: verified `X/Y`, next gap to `100`, active hypotheses, and last failing proof. |

## Core deepwork mechanics

### 1. Size-calibrated autonomy

- **Size S** (`<= 30` lines, `<= 2` files, no auth/secrets/permissions/trust-boundary parsing/migrations/CI/agent config): one-line restate, single-spec `dmb start`, direct edit, `dmb prove`, real-artifact check. Skip multi-agent ceremonies, tournament brackets, and heavy planning docs unless asked.
- **Size M/L** (multi-file feature, root-cause bug, cross-cutting refactor, or multi-slice delivery): full slice-by-slice deepwork loop with zero scope shrinkage. Keep 100% of deliverables in the locked Spec-to-100 board (and `dmb loop manifest` for multi-slice work), drive each vertical slice to `100/100`, and run `dmb self-grill` before shipping.
- **Re-size upward immediately** if an apparent S change uncovers shared-state bugs, trust boundaries, or broader regressions. Never shrink requested scope without explicit user approval.

### 2. Hypothesis-driven debugging and anti-thrashing protocol

Treat every non-trivial failure as an experiment, not a guessing game:

1. State the falsifiable hypothesis before editing: `dmb note --root . --slug <slug> --hypothesis "<cause and predicted signal>"`.
2. Run the cheapest discriminating probe first and record the raw observation: `dmb note --root . --slug <slug> --probe "<cmd and observed output>"`.
3. **Hard circuit breaker:** after **3 identical failing attempts** OR **5 unverified edits to the same file**, **STOP editing immediately**.
   - Log why the current premise failed: `dmb note --root . --slug <slug> --refuted "<evidence disproving premise>"`.
   - Step back to primary artifacts (source, logs, stack traces, binary behavior, protocol spec) and attack the root cause from first principles (`references/principles/attack-the-premise.md`).
   - Log the new strategy before touching code again: `dmb note --root . --slug <slug> --pivot "<new root-cause plan>"`.
4. Never mask failures by weakening assertions, catching broadly, loosening thresholds, or retrying unchanged commands.

### 3. Compaction and multi-hour continuity

Context windows compact and sessions move across harnesses (`agy` <-> `claude` <-> `codex` <-> `omp`). Never keep critical working state only in chat history:

- Persist every active hypothesis, refuted dead end, architectural choice, and verified receipt into `.scratch/` via `dmb note` and `dmb prove`.
- Record the branch, PR, head SHA, pending job and next proof via `dmb note --root . --slug <slug> --probe "<entry>"`, then save with `dmb checkpoint --root . --slug <slug>`. Add `--pause --reason "<blocker>"` only when work must actually pause. Resume automatically after transient failures or context changes.
- On any fresh session, restart, or post-compaction wakeup, run `dmb resume --root .` first to recover the exact 10-line state (verified `X/Y`, active spec gaps, live hypotheses, last failing proof) with zero duplicated boards or repeated dead ends.

### 4. Evidence-first proof cadence

- **Prove one thin vertical seam before scaling:** before authoring a broad multi-file subsystem, land one complete end-to-end seam (input -> core logic -> real boundary -> observed output) and verify it live. Fix broken joints, coordinates, contracts, or types at the seam before replicating across files.
- **Atomic verify after every unit:** run `dmb prove --root . --slug <slug> --id <S#>` as soon as a spec unit is ready rather than deferring verification to the end.
- **Real runtime proof over scalar metrics:** unit tests prove isolated invariants; always pair them with real CLI, API, database, or rendered UI execution (`dmb e2e rehearsal` for visual UI surfaces; deterministic golden traces for headless targets).
- **Final regression lock.** Run `dmb prove --root . --slug <slug>` to refresh stale proofs. Use `--rerun` for an explicit fresh run. If another verifier owns the lock, wait for its result before retrying. Run `dmb gate quality verdict --root . --require-receipt`, `dmb gate ci run --cached` where configured, and self-grill for M/L or sensitive changes. The merge worktree still needs its own valid full-CI receipt.
- **Bounded output.** Save raw output and exit status under `.scratch/`. On success report the command, status and result. On failure feed the saved log to `dmb compact` on stdin, then inspect the relevant source, changed lines and nearby diagnostics. Keep the full log for ambiguous failures. Never use the summary command's exit code as the test result.

## Pause-safe WIP discipline

- A pause is never completion. If blocked on an external dependency, SME decision, or hard stop, record the blocker (`dmb spec block --id <S#> --evidence "..." --unblock "..."`) or pause cleanly via `dmb checkpoint --root . --slug <slug> --pause --reason "..."`.
- On non-default feature branches, an active `paused` checkpoint authorizes clean `wip:` or failing-repro `test(repro):` commits without forging `100/100` scores.

**Done when** every non-blocked spec is freshly verified `100/100` via `dmb prove` / `dmb spec reverify-all`, active hypotheses are resolved in the journal, `dmb gate quality` and repo CI pass on the current tree, and real runtime evidence matches the user's intent (or a `dmb checkpoint --pause` cleanly records remaining gaps and blockers).
