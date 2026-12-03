# Closing the Agentic Loop — Captured Architecture Diagrams & Deepmodebot 5-Hour Enforcement Map

- **Primary Talk:** Kent C. Dodds, *"Closing the Agentic Loop"* (AI Engineer Code Summit, 2026) — [YouTube (`Zo4hSRXD1Ww`)](https://www.youtube.com/watch?v=Zo4hSRXD1Ww)
- **Companion Deck:** [Reveal.js slides (`@kentcdodds/closing-the-agentic-loop`)](https://kody.codes/@kentcdodds/closing-the-agentic-loop) (60 slides, SVG `#thesis` flywheel, speaker notes)
- **Companion Open-Source Skills (MIT):** `kentcdodds/kcd-skills` (`autopilot`, `ship-pr`, `friction-log`, `codebase-cleanup`)
- **Deepmodebot Enforcement Primitives:** `assets/agentic-loop/agentic_loop.py`, `assets/loop/autoloop.py`, `assets/spec-rubric/spec_rubric.py`, `assets/autoroute/autoroute.py`, `assets/local-ci/slop_gate.py`, and cross-harness guards (`antigravity-guard.mjs`, `claude_guard.py`, `omp-contain.ts`).

---

## 1. The Agentic Loop Flywheel (`#thesis`)

Captured from slide `#thesis` (`thesis_loop.svg`): hook real-world **Signal** into a safe **Build -> Verify -> Deploy** wheel so agents continuously deliver **Outcomes you want**.

```mermaid
flowchart LR
    Signal["Signal\nideas · feedback · bugs · friction"]
    Build["Build\nGood PRs · Primitives · ADRs · Spec-to-100"]
    Verify["Verify\nStatic funnel · Local proof · AI review"]
    Deploy["Deploy\nLimited blast radius · Flags · /health SHA"]
    Outcomes(("Outcomes\nyou want"))

    Signal --> Build
    Build --> Verify
    Verify --> Deploy
    Deploy --> Build
    Build -.-> Outcomes
    Verify -.-> Outcomes
    Deploy -.-> Outcomes
    Deploy -.->|"production errors · user feedback · friction"| Signal
```

---

## 2. Earn the Trust to Let Agents Ship: Three Pillars + Keep Improving (`#pillars`)

Captured from talk frame `08:50` (`#pillars`): once the three safety pillars hold, human work shifts from implementation details to **product decisions and outcomes**.

```mermaid
flowchart TD
    P1["Pillar 1: Good PRs\nShort AGENTS.md map · Single verify gate\nPrimitives catalog · ADRs with Revisit-if\nPR Intent / Door / Cleanup / System recap"]
    P2["Pillar 2: Review + Verification\nDeterministic ship-pr tick · Control CLI proof\nStatic-first review funnel · Test-expectation audit\nPost-merge /health SHA verification"]
    P3["Pillar 3: Limit the Blast Radius\nFeature flags (Owner / Metric / Removal)\nRehearsed rollback runbook · Tested isolated backups\nScoped credentials agents never see"]
    KI["Keep Improving (Complaints Department)\nMandatory Friction Log · Prioritized P0-P3 sweep\nCleanup cron agents · Promote friction to static checks"]
    Trust["Earned Autonomy\nJob changes to Product + Outcomes"]

    P1 --> Trust
    P2 --> Trust
    P3 --> Trust
    Trust --> KI
    KI -->|"hardens rules & checks"| P1
```

---

## 3. The 13-Rung Autopilot Ladder (`#ladder`)

Captured from `#ladder` and enforced by `deepmodebot gate loop audit --root . --json`:

```mermaid
flowchart LR
    subgraph P1["P1 · Good PRs"]
        R1["1. AGENTS.md map"] --> R2["2. Single verify gate"]
        R2 --> R3["3. Primitives + ADRs"]
        R3 --> R4["4. PR contract + recap"]
    end
    subgraph P2["P2 · Verify + Review"]
        R5["5. Project control CLI"] --> R6["6. Deterministic ship-pr"]
        R6 --> R7["7. Principles -> static rules"]
    end
    subgraph P3["P3 · Blast Radius"]
        R8["8. Flags + rollback"] --> R9["9. Isolated backup drills"]
    end
    subgraph KI["KI · Keep Improving"]
        R10["10. Friction log + labels"] --> R11["11. Priority triage P0-P3"]
        R11 --> R12["12. Scoped secrets"]
        R12 --> R13["13. Cleanup + friction cron"]
    end

    R4 --> R5
    R7 --> R8
    R9 --> R10
```

---

## 4. Deterministic `ship-pr`: One Tick at a Time (`#ship-pr`)

Captured from talk frame `51:35` and slide `#ship-pr`. Deterministic code owns the state machine (`agentic_loop.py ship-tick`); the agent only executes the single returned focus action and ticks again until done.

```mermaid
flowchart TD
    Tick["ship-tick reads PR state + .deepmodebot/ship-pr.json"]
    Ready["1. Ready\nDraft PR: run simplify pass, then mark ready"]
    CI["2. CI\nHead-SHA terminal checks; red CI -> fix root cause"]
    Review["3. AI + Human Review\nResolve bot findings & threads; human request blocks all tiers"]
    MergeGate{"4. Merge Policy\nDoor & Risk Tier"}
    Park["Park for Human Approval\nrisk=high or Door: one-way"]
    Merge["Auto-Merge\nlow / medium two-way green PR"]
    Deploy["5. Deploy + /health SHA\nRun deployCheck with SHIP_PR_SHA"]
    Friction["6. Friction Log\nFile papercuts or friction none\n(skipped on friction-log/* branches)"]
    Report["7. Report Done\nExit 0"]

    Tick --> Ready --> CI --> Review --> MergeGate
    MergeGate -->|"high / one-way"| Park
    MergeGate -->|"low / medium two-way"| Merge
    Merge --> Deploy --> Friction --> Report
    CI -.->|"pending / red -> fix & tick"| Tick
    Review -.->|"unresolved -> fix & tick"| Tick
```

---

## 5. The Friction Loop ("Complaints Department") (`#loops`)

Captured from talk frame `56:35` and slide `#loops`. Enforced by Antigravity, Claude Code, and `omp` Stop + Pre-Merge hooks (`agentic_loop.py friction`).

```mermaid
flowchart LR
    Work["1. Every PR / Session\nAgent hits papercut (slow tests, stale docs, flaky seed)"]
    Log["2. File Durable Friction\nfriction file (deduped, secrets blocked)\nOR friction none --checked"]
    Triage{"3. Friction Sweep\nfriction sweep"}
    Parked["Parked: needs-decision\nHuman product / policy call"]
    FixAgent["4. Sweep Agent on friction-log/*\nFixes highest priority P0 -> P3\n(friction stop gate skipped on sweep branch)"]
    Static["5. Promote to Static Check\nLint rule / test / guardrail prevents recurrence"]

    Work --> Log --> Triage
    Triage -->|"needs-decision"| Parked
    Triage -->|"actionable P0-P3"| FixAgent
    FixAgent --> Static
    Static -.->|"next PR runs faster"| Work
```

---

## 6. Signal & Product-Decision Loop + Codebase Cleanup (`#signal-loop`, `#product-decision`, `#codebase-cleanup`)

Captured from the closing slides (`#signal-loop`, `#product-decision`, `#codebase-cleanup`): signals feed the factory continuously while cleanup cron agents shrink bloat instead of letting code grow unchecked.

```mermaid
flowchart TD
    S1["User feedback & ideas"] --> Router["Signal Router & Priority Triage"]
    S2["Production errors & broken gates"] --> Router
    S3["Friction log P0-P3"] --> Router
    S4["Cleanup cron (docs freshness, dead code, test pruning)"] --> Router

    Router --> Dec{"Product or One-Way\nDecision Needed?"}
    Dec -->|"Yes"| Human["Flag Human with Options\n(needs-decision / park-human)"]
    Dec -->|"No (Two-Way)"| Factory["Autonomous Closed-Loop Factory\nBuild -> Verify -> Ship -> Deploy"]
    Human -->|"Decision recorded in ADR"| Factory
    Factory --> Lean["Verified Outcome + Smaller Codebase"]
```

---

## 7. Deepmodebot 5-Hour Autonomous Closed-Loop Architecture (`deepmodebot autoloop`)

Implemented in `plugins/deepmodebot/skills/deepmodebot/assets/loop/autoloop.py` (invoked via `deepmodebot autoloop run --hours 5 --auto-push` or `loop.py autoloop run ...`):

```mermaid
flowchart TD
    Start["Launch: deepmodebot autoloop run --hours 5 --auto-push\nRival-PID guard · Sanitized env (no API keys) · Safe autoloop/* branch"]
    Budget{"Window Remaining?\n!STOP & now < deadline & < max_waves"}
    Sensor["5-Tier Deterministic Priority Sensor\n0. REPAIR_BROKEN_GATE (failing fast_check/check)\n1. OPERATOR_STEER (.scratch/autoloop/steer.txt)\n2. FRICTION_SWEEP (P0-P3 actionable; parks needs-decision)\n3. ROADMAP_QUEUE (.scratch/autoloop/roadmap_queue.json)\n4. HIGHEST_VALUE_DISCOVERY (suggest + 13-rung audit)"]
    Route["Per-Wave Auto-Route\nautoroute.py signals + reference skills\nprimitives classify + ADR list + risk/door escalation"]
    Exec["Execute Single Wave via Subscription Harness\nagy / claude / codex / omp (Spec-to-100 + simplify pass)\nTail-only rate-limit & quota_exhausted guard"]
    Gates{"Deterministic Verification\nfast_check + check + slop_gate\nprimitives check + ADR check + orphan TODOs"}
    Retry{"Attempt < 2?"}
    Rollback["Rollback to Pre-Wave Snapshot\ngit reset + clean new untracked files\nMark deferred_after_retry + file parked P1 friction"]
    Ship["Auto-Commit (excluding .scratch/) + Auto-Push\nOptional: --auto-pr (pr-check verified) + --auto-merge-low\nMark completed + friction none + update heartbeat/STATUS/history"]
    Done["Graceful Exit\ncompleted_window / stopped_by_operator / idle_all_clean"]

    Start --> Budget
    Budget -->|"No"| Done
    Budget -->|"Yes"| Sensor
    Sensor -->|"All clean"| Done
    Sensor -->|"Next highest-value wave"| Route --> Exec --> Gates
    Gates -->|"Pass"| Ship --> Budget
    Gates -->|"Fail"| Retry
    Retry -->|"Yes (inject exact failure tail)"| Exec
    Retry -->|"No (2nd failure)"| Rollback --> Budget
```

### Quickstart Commands

```bash
# Preview the next highest-value wave and its auto-routed plan (zero tokens)
deepmodebot autoloop plan --root . --json

# Queue roadmap items (optional; loop also auto-discovers highest-value work when queue is empty)
deepmodebot autoloop queue-add --root . --title "Harden checkout retry" --prompt "Add idempotency key + tests" --priority P0

# Run autonomously for 5 hours with auto-routing, full verification, auto-commit, and auto-push on a safe autoloop/* branch
deepmodebot autoloop run --root . --hours 5 --auto-push --auto-pr

# Steer live while running or stop gracefully after the active wave
deepmodebot autoloop steer "Prioritize fixing flaky auth refresh test next" --root .
deepmodebot autoloop status --root . --json
deepmodebot autoloop stop --root .
```
