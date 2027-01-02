# Deepmodebot catalog

On-demand index of deepmodebot's autonomous modes, all 34 playbooks, 81 techniques, 26 principles, and habits. `SKILL.md` holds the binding rules and compact router; read only the section and linked file your task needs. Paths are relative to this skill.

## Running without the human

Pick the row that matches what the user has or wants.

| The user has or wants | Use |
|---|---|
| One goal driven to a checkable end in this session | Run a goal, session scale (`references/playbooks/run-a-goal.md`) |
| A goal run headless or overnight, no session open | `dmb loop run` (targets `claude\|codex\|agy`), per Self-authoring (`references/playbooks/self-authoring.md`) |
| A multi-day program with many owners | Run a goal, program scale (`references/playbooks/run-a-goal.md`) |
| A whole app or rough idea built across every slice | End-to-end (`references/playbooks/end-to-end.md`) |
| A backlog, or a goal split into many PRs | Work a queue, board source (`references/playbooks/work-a-queue.md`) |
| A queue of independent PRs | Work a queue, PR source (`merge` or `stack-only`) |
| Labeled issues in a repo with `factory.json` | Work a queue, factory source (`references/playbooks/work-a-queue.md`) |
| PRs and issues handled with no session open | GitHub App bot (`references/techniques/github-app.md`) |
| A spec's tickets landed as one PR | Phased build, build mode (`references/playbooks/phased-build.md`) |

## Full playbooks index (34)

Every playbook lives at `references/playbooks/<file>.md`. Open a `todo` list with its steps as `<n>. <short imperative>` before task-specific items; state the reason if a step is skipped.

| Playbook | File | Use for |
|---|---|---|
| Investigation | `investigation` | Read-only question: how does X work, why was Y built this way, are we sure, X or Y? |
| Bug fix | `bug-fix` | A reported defect to reproduce, root-cause, and fix with runtime evidence. |
| Perf issue | `perf-issue` | A measured slowness to trace and improve against a baseline. |
| Hillclimb | `hillclimb` | Sustained improvement of one metric against a target, before/after per hypothesis, one kept change per win. |
| Runtime forensics | `runtime-forensics` | Diagnose a live symptom (leak, idle CPU, glitch) from instrumentation. Deliverable is a diagnosis. |
| Trace forensics | `trace-forensics` | Diagnose a captured artifact (cpuprofile, trace, heap snapshot). Deliverable is a diagnosis. |
| Feature | `feature` | New or changed behavior, built from a named data shape. |
| End-to-end | `end-to-end` | Deliver a whole app, tool, or rough idea across all slices via a machine-checked Scope Manifest (`slices`, `inventory`, `sprint`/`sme_gate`) until finished (or through an explicit sprint/SME checkpoint with remaining scope tracked). |
| Refactoring | `refactoring` | Behavior-preserving structural change (rename, extract, inline, dedupe, move, language ports). |
| Prototype | `prototype` | Throwaway sketch to decide a design, or settle an empirical fork by observing it. |
| Visual parity | `visual-parity` | Pixel-exact UI equivalence between two implementations or styling systems. |
| Reference rebuild | `reference-rebuild` | Rebuild a product UI to the standard of a named app: study reference, design on canvas, build, prove live. |
| Authoring a skill | `authoring-a-skill` | Writing or editing a `SKILL.md` (first step reads `references/techniques/writing-for-agents.md`). |
| Self-authoring | `self-authoring` | Write and prove a reusable prompt, skill, goal, or loop; run goals headless with `dmb loop` (`active_sprint`, `inventory`, `sme_gate`, escalation/fallback, `latest-summary.json`). |
| Eval | `eval` | Test how a skill, prompt, or structure change affects agent behavior, blinded, before promoting it. |
| Multi-phase plan | `multi-phase-plan` | Dependency-ordered multi-PR plan checklist with unit, live, and perf verification boxes, handed back before implementation. |
| Phased build | `phased-build` | Multi-phase/PR work: Plan mode (verifiable checklist), Sprint mode (incremental sprints + SME feedback gate, remaining sprints tracked), Build mode (one spec to one PR). |
| Wayfinder | `wayfinder` | Effort too big for one session with a foggy route: map decision tickets and resolve them until the way is clear. |
| Babysit | `babysit` | Drive a PR or stack to merge-ready: conflicts, review threads, CI. |
| Shipping | `shipping` | Verify a green stack, then land the contiguous verified run bottom-up, each PR on a panel pass. |
| Autonomous run | `autonomous-run` | Own a checkable exit predicate and drive bounded iterations with event/heartbeat wakes until met. |
| Autopilot-full | `autopilot-full` | Parallel per-PR owners off trunk verified once by an independent swarm and merged on green trunk-tested heads. |
| Autopilot-stack | `autopilot-stack` | Run Autopilot-full verification and restacking on dependent PR chains, stopping at verified without merging. |
| Run a goal | `run-a-goal` | Drive one goal to a checkable end unattended: session scale (completion predicate) or program scale (multi-day coordinator). |
| Work a queue | `work-a-queue` | Turn a queue of board tasks, independent PRs (`merge`/`stack-only`), or `factory` CLI issues into merged PRs on panel passes. |
| Setup | `setup` | One-time repo setup: tracker (`docs/deepmodebot/tracker.md`), `GLOSSARY.md`, `docs/adr/`, `CODING_STANDARDS.md`, `AGENTS.md` pointer. |
| Spec | `spec` | Turn a settled conversation into `docs/specs/<slug>.md`, a Scope Manifest when multi-slice, and a `spec` issue. No interview. |
| Tickets | `tickets` | Split a spec or plan into tracer-bullet tickets with blocking edges and incremental sprints (preserving 100% of Total Scope), published to the tracker. |
| Triage | `triage` | Move incoming issues and outside PRs through triage states: verify, shape, brief, label, or decline. |
| Session pickup | `session-pickup` | Resume or take over a prior agent's in-flight work. |
| Pause safely | `pause-safely` | Suspend in-flight work so it can be resumed later. |
| Handoff | `handoff` | Compact the session into a portable doc another agent, harness, or colleague can act on; optionally launch a background agent. |
| Worktree cleanup | `worktree-cleanup` | Reclaim disk by pruning merged or abandoned worktrees, safety-gated. |
| Opening a PR | `opening-a-pr` | Run at the end of any playbook that ships code. |

Large cross-cutting work with no clean fit, or step-away work that must be trusted later, routes to `references/techniques/figure-it-out.md` (designs a bespoke rigorous playbook). Standing multi-day programs route to `references/playbooks/run-a-goal.md` at program scale.

## Full technique triggers (80)

Each technique is one file at `references/techniques/<name>.md`. Read only what applies; skip for size **S**. Technique and playbook names mean deepmodebot's files, not same-named global skills (`tdd`, `prototype`, `teach`, `wizard`, `retro`, `handoff`).

- **Zero-friction 5-verb deepwork loop & anti-thrashing** -> **deepwork** (`references/techniques/deepwork.md`): `dmb start`, `dmb note`, `dmb prove`, `dmb checkpoint`, `dmb resume`, size-calibrated autonomy, 3-failure/5-edit circuit breaker, compaction continuity, and vertical seam proof.
- **Fast orientation, Orca/git worktrees, own PRs, or manifest state** -> **workspace-map** (`references/techniques/workspace-map.md`): zero-bloat SQLite/FTS5 index (`dmb map` `overview`/`query`/`worktrees`/`prs`/`symbols`/`prune`), shared per repo across worktrees (~300-token turn-1 map).
- **Semantic auto-routing & prompt upgrade** -> **autoroute** (`references/techniques/autoroute.md`, `dmb autoroute` 3-stage LLM router + route critic) and **prompt-upgrade** (`references/techniques/prompt-upgrade.md`, `dmb prompt upgrade`).
- **Expert vocabulary & repo gap suggestions** -> **reframe** (`references/techniques/reframe.md`, disambiguate problem shapes, cited expert terms, rewrite spec) and **suggest** (`references/techniques/suggest.md`, `dmb prompt suggest --limit 0 --ui` full-scope leverage map).
- **Interactive human cockpits, A2UI surfaces & webhook bot UIs** -> **gen-ui** (`references/techniques/gen-ui.md`, `dmb gen-ui` Google A2UI v1.0 compiler/validator + `.scratch/gen-ui/` cap), **live-view** (`references/techniques/live-view.md`, `dmb live-view` local page for the plan, proof and in-page questions) and **webhook-ui** (`references/techniques/webhook-ui.md`, local + Tailscale dashboard relaying clicks).
- **Per-role model & reasoning-budget configuration** -> **model-setup** (`references/techniques/model-setup.md`, `dmb model-setup` idempotent `.deepmodebot/models.json` writer with `large`/`medium`/`small` ladder).
- **Before building anything new** -> **prior-art** (`references/techniques/prior-art.md`): check trending first (`dmb trending find <terms>` / `dmb net trending`), then GitHub, registries, and docs; inspect root `LICENSE` before copying or forking.
- **Module/interface with 2+ viable shapes** -> **architect** (`references/techniques/architect.md`) before coding; skip for small edits crossing one function boundary.
- **Nontrivial change or "are we sure?"** → **how** (`references/techniques/how.md`). Motivation questions → **why** (`references/techniques/why.md`).
- **Parallel fan-out & sibling coordination** → **swarm** (`references/techniques/swarm.md`) for matrices, races, fuzzing, partitions; **arena** (`references/techniques/arena.md`) for code/design bakeoffs; **agent-collaboration** (`references/techniques/agent-collaboration.md`) for sibling messaging and ACP routing; **coworkers** (`references/techniques/coworkers.md`) for direct peer handoffs.
- **Contested design only** → **interrogate** (`references/techniques/interrogate.md`), keeping only findings a run proves.
- **Open direction, blind spots, or vague ambition** → **tournament** (`references/techniques/tournament.md`) before locking one shape.
- **Draft plan or goal to stress-test** → **grill** (`references/techniques/grill.md`; With docs mode when `GLOSSARY.md`/`docs/adr/` exist); **spec-rubric** (`references/techniques/spec-rubric.md`, `dmb spec`, mandatory 0–100 gap-to-done rubric + hook enforcement across Antigravity, Claude Code, and `omp`); founder/10-star ambition & Cut/Keep/Amplify scope challenge → **product-lens** (`references/techniques/product-lens.md`).
- **Complexity backpressure & maintainability** → **code-quality** (`references/techniques/code-quality.md`, `dmb gate quality` / `codequality` fail-closed polyglot complexity backpressure).
- **Adversarial audit, mutation & goal review** → **self-grill** (`references/techniques/self-grill.md`, `dmb self-grill`); mutant survival & property-based/fuzz hardening → **mutation-testing** (`references/techniques/mutation-testing.md`, `dmb gate mutate`); vague goal before looping → **goal-review** (`references/techniques/goal-review.md`) then `self-authoring`.
- **Formal math proofs, TLA+/SMT invariants & Claim-DAGs** -> **formal-verification** (`references/techniques/formal-verification.md`, `dmb verify-proof`: Lean 4 + Comparator, Rocq, TLA+, Z3/SMT-LIB2, Claim-DAG stress-testing).
- **Complex domain or questionable customer spec** → **sme-review** (`references/techniques/sme-review.md`) before locking a spec, starting a loop, or advancing past Sprint 1 (`sme_gate: "required"`); escalate unverified P0/P1 rules via **questionnaire** (`references/techniques/questionnaire.md`).
- **Multi-PR or customer-facing spec** → cut **incremental sprints** (Tickets + Phased build sprint mode; Sprint 1 = verified feedback slice, Sprint 2..N stay queued/deferred in the Scope Manifest as remaining scope, never falsely marked done).
- **Before unattended loops/queues or AI code slop** → **inner-loop** (`references/techniques/inner-loop.md`): harden fast static checks, anti-slop guards, and protected configs before scaling iterations.
- **Tool/skill routing** → **tool-routing** (`references/techniques/tool-routing.md`) for designing automatic tool or skill routers.
- **Visual E2E & design evidence** -> **visual-e2e** (`references/techniques/visual-e2e.md`, `dmb e2e` record/replay + 3-agent image review) and **open-design-evidence** (`references/techniques/open-design-evidence.md`, portable SVG/Mermaid/HTML workflow diagrams).
- **Motion graphics & video forensics** -> `skill://motion-graphics` (`dmb gate motion` / `dmb gate motion init`: 11-repo stack, `STORYBOARD.md` reads-sheet gate, deterministic `f(t)`, `librosa` beat sync, 3-zoom visual QA) and **video-forensics** (`references/techniques/video-forensics.md`, `dmb gate motion-diff`) for shot-by-shot `rea-video` / `VIDEO.md` deconstruction and remake verification.
- **Rate limits, 429s, or heavy token burn** -> `references/principles/guard-the-context-window.md` + `skill://agent-harnesses/references/delegation-efficiency.md` + `dmb quota` / `dmb trace-audit`: enforce nested anti-stacking, pin fast helpers, pack 1 `prosecutor-bundle.md` reviewer, and prune disposables via `dmb gate cleanup --apply`.
- **Measured number** → **benchmark-checklist** (`references/techniques/benchmark-checklist.md`) before reporting or acting.
- **Prose** (reply, docs, PR body, commit) → **unslop** (`references/techniques/unslop.md`); docs and PR/commit text also → **technical-writing** (`references/techniques/technical-writing.md`).
- **Before review** → **no-comments** (`references/techniques/no-comments.md`) on the diff (apply inline for diffs under ~20 lines).
- **Audit & prune agent markdown** → **no-prose** (`references/techniques/no-prose.md`): move enforceable prose rules into code, types, lints, or `dmb gate`, and prune surviving text via 3-arm blinded ablation.
- **TypeScript architecture & boundaries** → **typescript-best-practices** (`references/techniques/typescript-best-practices.md`): discriminated unions, branded primitives, constructive modeling, schemas over `as` casts, and path-encoded boundaries (`.hot.ts`, renderer/main isolation).
- **Repeated correction & self-prompting loops** → **correct** (`references/techniques/correct.md`) at the highest rung; for prompts, skills, goals, or loops, use Self-authoring (`references/playbooks/self-authoring.md`).
- **Any harness edit (instructions, skills, hooks, gates, policy, loop)** -> **sim** (`references/techniques/sim.md`, `dmb sim`): read Self-Improvement Memory, `propose` before evaluating, `record` evolve-set outcome; enforced by `dmb gate slop` and `dmb loop`.
- **Folder layout, repeating workflows, or a tree agents must navigate** -> **folder-structure** (`references/techniques/folder-structure.md`, `dmb gate structure`): folder map in `AGENTS.md`, numbered stages with contracts and checks, closed note types, glossary words, five workspace forms.
- **Words, ontology systems, durable research, or issues** -> **domain-model** (`references/techniques/domain-model.md`), **ontology-systems** (`references/techniques/ontology-systems.md` + `skill://software-architecture/references/ontology-systems-blueprint.md`), **research** (`references/techniques/research.md`, `dmb research`, opportunity probe, decision-brief), **tracker** (`references/techniques/tracker.md`).
- **HTTP/REST/GraphQL/gRPC API contracts, gateways, webhooks & distribution** -> `skill://api-engineering` for OpenAPI/TypeSpec, RFC 9457/9745/8594, signed cursors, 202 jobs, failover gateways, SSRF pinning, scoped idempotency, Schemathesis/Pact, and SDK/CLI/MCP parity.
- **PRs, bots & merge gates** -> **pr-review** (`references/techniques/pr-review.md`), **modernize-pr** (`references/techniques/modernize-pr.md`), **pr-agent** (`references/techniques/pr-agent.md`, `dmb pr-agent`), **pr-conversation** (`references/techniques/pr-conversation.md`), **issue-conversation** (`references/techniques/issue-conversation.md`).
- **GitHub App, outer-loop intake, panel & bespoke work** -> **github-app** (`references/techniques/github-app.md`, `dmb github-app`), **outer-loop-intake** (`references/techniques/outer-loop-intake.md`, Slack/Linear/X triage -> double-repro -> credential-isolated draft PR), **panel** (`references/techniques/panel.md`), **show-me-your-work** (`references/techniques/show-me-your-work.md`), **figure-it-out** (`references/techniques/figure-it-out.md`).
- **Security, zero-downtime migrations & post-ship gates** -> **security-audit** (`references/techniques/security-audit.md` + `dmb gate sec`), **variant-analysis** (`references/techniques/variant-analysis.md`), **expand-contract** (`references/techniques/expand-contract.md`), **release-and-canary** (`references/techniques/release-and-canary.md`).
- **Tooling & DX** -> **tdd** (`references/techniques/tdd.md`), **devex-review** (`references/techniques/devex-review.md`), **architecture-review** (`references/techniques/architecture-review.md`), **git-guardrails** (`references/techniques/git-guardrails.md`), **pre-commit** (`references/techniques/pre-commit.md`), **scrape** (`references/techniques/scrape.md`, `dmb scrape`), **wizard** (`references/techniques/wizard.md`).
- **Instruction hygiene & workflow mining** -> **writing-for-agents** (`references/techniques/writing-for-agents.md`; generate/refresh `AGENTS.md`/`CLAUDE.md`/`.omp/RULES.md` via `dmb gate agents build`), **automate-me** (`references/techniques/automate-me.md`, multi-slice transcript mining -> deterministic CLI/lint split -> compact personal `-mode` skill).
- **Communication & reflection** -> **in-your-own-words** (`references/techniques/in-your-own-words.md`), **sharpen** (`references/techniques/sharpen.md`), **teach** (`references/techniques/teach.md`), **course** (`references/techniques/course.md`), **re-explain** (`references/techniques/re-explain.md`), **recall** (`references/techniques/recall.md`), **catchup-video** (`references/techniques/catchup-video.md`), **blast-radius** (`references/techniques/blast-radius.md`), **reflect** (`references/techniques/reflect.md`), **retro** (`references/techniques/retro.md`).

## Full principles directory (26)

One file per principle in `references/principles/<name>.md`. Read the file before applying or citing it.

- **Core (design):** `hardcore-mode` (aim straight for the first-principles architectural ceiling, zero sandbagging), `laziness-protocol` (bias to deletion, smallest change), `foundational-thinking` (types, data structures, shared state before logic), `redesign-from-first-principles` (integrate a requirement as if there from day one), `subtract-before-you-add` (remove complexity first), `experience-first` (design from user experience).
- **Core (execution):** `attack-the-premise` (two fixes sharing a premise failed the same gate, so test it), `minimize-reader-load` (count layers/hidden state; collapse one-caller wrappers), `outcome-oriented-execution` (converge on target architecture, no throwaway compat), `exhaust-the-design-space` (2-3 prototypes for novel decisions), `build-the-lever` (build the script/checker reviewers rerun).
- **Architecture:** `model-the-domain`, `boundary-discipline` (guards at boundaries, trust internal types, pure core), `type-system-discipline` (illegal states unrepresentable, brand primitives, parse at boundaries), `make-operations-idempotent`, `migrate-callers-then-delete-legacy-apis`, `separate-before-serializing-shared-state`.
- **Verification:** `prove-it-works`, `no-reward-hacking` (freeze test/reference thresholds, prove upstream build provenance, pair scalar gates with an independent perceptual/semantic judge), `fix-root-causes` (a guard fixes only legitimate states), `sequence-verifiable-units`, `test-behavior-not-implementation`, `explain-the-number`.
- **Delegation:** `guard-the-context-window`, `never-block-on-the-human` (proceed on reversible work, present results, let the human correct).
- **Meta:** `encode-lessons-in-structure` (repeated instruction becomes a lint, check, or script).

## Habits worth keeping

- Restate-in-your-own-words is the highest-leverage first move on any fuzzy ask, report, or thread.
- Prototypes beat abstract plans; empirical runs catch real risks without inventing imaginary ones.
- Your codebase is the memory: turn repeated agent nits into types, lints, tests, or structure.
- Artifacts beat explanations: show failing/passing tests, before/after screenshots, logs, or traces.
- Every stage can stop the line: "not a bug", "can't reproduce", and "too risky" protect downstream work.
