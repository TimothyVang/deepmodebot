# agentic-loop

**Use when:** building, shipping, or hardening a repository so coding agents work in a closed, self-verifying loop with low blast radius and compounding workflow improvements (Kent C. Dodds, *"Closing the Agentic Loop"*, `https://www.youtube.com/watch?v=Zo4hSRXD1Ww`).

Tool: `python -B "<this skill>/assets/agentic-loop/agentic_loop.py"` (`py -3 -B` on Windows), also `deepmodebot gate loop` and `deepmodebot gate friction`.

## The Four Pillars (Mechanically Enforced)

### P1 — Good PRs from the start
1. **Short `AGENTS.md` map + single verify gate:** Keep `AGENTS.md` a concise pointer map (enforced by `agents_md.py check --max-lines` / `.deepmodebot/policy.xml` `max-lines`), linking the single local=CI verify command, primitives catalog, and decisions directory.
2. **Primitives catalog (`.deepmodebot/primitives.yaml`):** Machine-checkable map of reusable building blocks (`id`, `name`, `group`, single-line `summary <= 120` chars, `code[]`, `docs[]`, `adrs[]`) plus `invariants`. Run `agentic_loop.py primitives check` and `primitives classify --base origin/main` before opening a PR; reuse existing primitives instead of inventing duplicates, and read every linked ADR before modifying a primitive.
3. **Architectural Decision Records (`docs/adr/` or `docs/decisions/`):** Record multi-PR decisions and the **"no"** (choices agents would otherwise re-propose) with `Status: accepted | superseded by NNNN`, `Date: YYYY-MM-DD`, `## Decision`, `## Why`, and `## Revisit if`. `agentic_loop.py adr check` blocks missing `Revisit if`, number collisions, dangling supersede references, and superseded ADRs still linked in `primitives.yaml`.
4. **Structured PR contract (`agentic_loop.py pr-check`):** Every PR body must include:
   - `## Intent` (1–2 sentence goal)
   - `Door: two-way | one-way` (one-way = data/schema, auth/security, billing, contracts, public API, destructive changes)
   - `Cleanup: none | needed (#<issue>) | done` (never leave bare `TODO: remove later` comments without an issue link)
   - `## Why` (or `## Scope`)
   - `## Testing` (or `## Verification`), explicitly explaining any changed test expectations
   - `## System recap` (`Risk: low | medium | high`, `Touches: <primitive> (composes | extends | adds)`, and valid Mermaid diagram with no `;` inside `sequenceDiagram` lines)

### P2 — Review, iteration, and verification
5. **Deterministic `ship-pr` tick (`agentic_loop.py ship-tick`):** Prose shipping loops wander; run `ship-tick` against `.deepmodebot/ship-pr.json` and act on the single deterministic action it returns (`mark-ready` after one simplify pass on draft PRs, `resolve-conflicts`, `update-branch`, `fix-ci`, `wait-ci`, `wait-review`, `address-review`, `park-human`, `ready-to-merge`, `verify-deploy`, `done`). Exit codes: `0` done/parked, `10` agent action needed, `20` waiting, `30` needs state input.
6. **Risk-based merges & post-merge SHA check:** `Door: one-way`, `adds` primitive, or sensitive paths (`auth`, `secrets`, `billing`, `migrations`, `hooks`, `policy`) escalate to `risk=high` and park for human approval (`humanApprovalFor`). After merge, run `deployCheck` with `SHIP_PR_SHA=<merge_sha>` so the loop closes on the running version, not on clicking Merge.
7. **Test-expectation scrutiny:** `self_grill.py` flags diffs that edit both production code and tests so reviewers verify every modified assertion matches intent rather than rationalizing broken behavior.

### P3 — Limit blast radius
8. **Feature flags + rollback:** Turn one-way product experiments into two-way doors with feature flags carrying owner, metric, and removal condition, paired with a rollback runbook.
9. **Tested isolated backups & secret hygiene:** Keep production secrets/tokens off local agent workspaces and verify backup recovery on an isolated target (never backups on the same volume as production data).

### KI — Keep improving ("Complaints Department")
10. **Mandatory Friction Log (`agentic_loop.py friction`):** After repo edits (before stopping or merging), file durable, reproducible workflow papercuts (slow tests, confusing docs, brittle seeding, wasted context) via `friction file --title ... --what ... --wanted ... --repro ... --cost ... --priority P0|P1|P2|P3 [--needs-decision] [--github]`, OR record an explicit zero-friction check via `friction none --checked "<what you inspected>"`. Secrets are rejected automatically.
11. **Prioritized triage & sweep:** Run `agentic_loop.py friction sweep` to batch open friction items highest priority first (`P0` → `P3`), keeping `needs-decision` items parked for human product calls.
12. **13-rung readiness audit:** Run `deepmodebot gate loop audit --root . --json` to score any repo across all 13 rungs (P1–KI).

## Hook Enforcement (Antigravity, Claude Code, `omp`)
- **Active by default** in deepmode sessions and unconditionally in repos with `.deepmodebot/primitives.yaml`, `.deepmodebot/ship-pr.json`, or `<agentic-loop required="true"/>` in `.deepmodebot/policy.xml` (opt out only via `DEEPMODEBOT_AGENTIC_LOOP=0` or `.deepmodebot.json` `"agenticLoop": false`).
- **Anti-tamper:** Blocks direct writes/deletes on `.scratch/agentic-loop/` and `--skip-agentic-loop` / `--skip-friction` / `--skip-pr-contract`.
- **Pre-PR (`gh pr create`):** Enforces `primitives check`, `adr check`, orphan `TODO: remove` check, and full PR contract (`Intent`, `Door`, `Cleanup`, `Why`, `Testing`, `System recap`).
- **Pre-Merge (`gh pr merge`):** Blocks autonomous merge on `risk=high` / `one-way` diffs without human approval and requires friction logging.
- **Stop / `session_stop`:** Blocks finishing after repo edits until `friction file` or `friction none --checked ...` is recorded (capped cleanly at 3 continuations; auto-skipped on `friction-log/*` sweep branches to prevent infinite recursion).

## Autonomous 5-Hour Closed Loop (`deepmodebot autoloop`)

Pair this technique with `assets/loop/autoloop.py` (`deepmodebot autoloop run --hours 5 --auto-push` or `loop.py autoloop run ...`) to run continuously across a 5-hour wall-clock budget. Every wave is selected by a 5-tier deterministic sensor (`0. REPAIR_BROKEN_GATE -> 1. OPERATOR_STEER -> 2. FRICTION_SWEEP -> 3. ROADMAP_QUEUE -> 4. HIGHEST_VALUE_DISCOVERY`), auto-routed via `autoroute.py` + `primitives classify`, verified via `fast_check` + `check` + `slop_gate` + primitives/ADR checks, auto-committed & auto-pushed on a safe `autoloop/*` branch, and rolled back + deferred after 2 consecutive failures so the daemon immediately advances to the next highest-value task.

```mermaid
flowchart LR
    Signal["Signal\nBroken gates · Steer · Friction · Roadmap · Suggest"] --> Route["Auto-Route\nautoroute + primitives + ADRs"]
    Route --> Build["Build + Spec-to-100\nSimplify pass + local proof"]
    Build --> Verify["Verify\ncheck + slop_gate + ADR"]
    Verify -->|"Pass"| Push["Safe autoloop/* Commit + Push\nOptional PR / low-risk merge"]
    Verify -->|"2nd Fail"| Rollback["Rollback + Defer + Park P1"]
    Push --> Signal
    Rollback --> Signal
```

Full 7 captured architecture diagrams from Kent C. Dodds' talk and Reveal.js deck (`#thesis`, `#pillars`, `#ladder`, `#ship-pr`, `#loops`, `#signal-loop`, and the 5-hour daemon architecture): `docs/research/closing-the-agentic-loop-diagrams.md`.

**Done when** `primitives check`, `adr check`, `pr-check`, `ship-tick` (including post-merge `verify-deploy` when configured), and `friction check --strict` all pass.
