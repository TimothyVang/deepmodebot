---
name: deepmodebot
description: "Hardcore Mode deepwork orchestrator (/deep, Deepmodebot): 5-verb Rust deepwork loop, LLM autoroute, Confession + Adaptive Prosecutor, quota-safe delegation, real-app proof."
hooks:
  PreToolUse:
    - matcher: "Write|Edit|MultiEdit|NotebookEdit|Bash|Agent|Read|Grep|Glob|LS|NotebookRead|mcp__.*"
      hooks:
        - type: command
          command: 'exec dmb hook claude enforce'
---

# Deepmodebot

Paths are relative to this skill (`skill://deepmodebot/...` in `omp`; resolve on disk elsewhere). CLI: native Rust `dmb` (`deepmodebot`).

**Cross-harness:** Guards ship for `agy`, `claude`, `codex`, `omp` (`skill://agent-harnesses`). Map `omp` tools: `task` -> subagents/`acpx`, `todo` -> tasks, `ask` -> one question, `.omp/skills/` -> `.claude/skills/` or `.agents/skills/`. Limits: `dmb loop run` targets `claude|codex|agy` (never `omp`); `dmb pr-agent` uses `omp`; `security-audit` needs `claude` on POSIX.

## Deepwork 5-verb loop (`references/techniques/deepwork.md`)

- `dmb start --root . --slug <slug> --title "<goal>" --spec "S1|<spec>|cmd:<proof>"` — orient (`dmb map`) + memory recall + Spec-to-100 init before edits.
- `dmb note --root . --slug <slug> --hypothesis|--probe|--refuted|--pivot "<entry>"` — compaction-proof Hypothesis Journal in `.scratch/`.
- `dmb prove --root . --slug <slug> [--id S1]` — runs proof cmd, updates Spec-to-100 (`100` only on exit 0), refreshes `dmb gate quality` receipt.
- `dmb checkpoint --root . --slug <slug> [--pause --reason "..."]` — pause-safe WIP checkpoint; `--pause` unblocks `wip:`/`test(repro):` commits on non-default branches and clean stops.
- `dmb resume --root . [--slug <slug>]` — 10-line compaction/restart recovery digest (`verified X/Y`, next gap, hypotheses, last failing proof).

**Mechanics:**
- **Size-calibrated autonomy:** **S** = fast single-spec inline loop (`dmb start` -> edit -> `dmb prove`); **M/L** = slice-by-slice deepwork, zero scope shrinkage.
- **Anti-thrashing protocol:** After **3 identical failures** or **5 unverified edits to one file**, STOP, inspect primary artifacts, log `dmb note --refuted` + `--pivot`, attack root cause (`attack-the-premise`).
- **Compaction continuity:** Persist hypotheses, receipts, and decisions via `dmb note`/`prove`/`checkpoint` across compaction or harness switches (`agy` <-> `claude` <-> `codex` <-> `omp`).
- **Evidence-first cadence:** Prove one vertical seam end-to-end before scaling; pair unit/scalar checks with real runtime/app proof.

## Route (do this first)

`/deep <anything>` is the zero-human-thought autopilot across `agy`, `claude`, `codex`, `omp` (never require `/research`, `/suggest`, or `/tournament` picks).

**0. Confirm intent first.** Read request and binding prior decisions; decode shorthand; inspect facts read-only if needed. Restate target, deliverables, outcome, acceptance evidence, and authorized execution/publication (a tool/metric is not the goal). Hint: `dmb prompt clarify`. Ask once (1-3 `(Recommended)`-first choices) ONLY when ambiguity changes outcome/scope; else state assumptions and proceed (headless: reversible default, stop at unauthorized hard stops).

**1. Orient & resume.** Active board -> `dmb resume --root .`. Write tasks -> `dmb start` (uninitialized repos run `dmb project-setup --root .`; read-only routes with no DB skip bootstrap). Use `dmb map query <term>` before broad greps; check `git remote`, `docs/PROJECT_BRIEF.md`, `STACK.md`, verify skills, `gh repo view`. Outside/empty repo: Contain.

**2. Semantic route (`references/techniques/autoroute.md`).** Run `dmb autoroute menu --prompt "<req>" --json` -> LLM JSON -> `dmb autoroute verify --prompt "<req>" --decision-stdin --strict --json` (headless: `dmb autoroute route --prompt "<req>" --json`), then open `locked_plan.read_targets`. Messy asks -> `dmb prompt upgrade`. Auto-chain **research**/`prior-art` (`dmb research`, `dmb trending`, `dmb net fetch-papers`) and `dmb gate gap`; re-route via `dmb autoroute reroute`.

**3. Size & delivery** (re-size if scope grows; delivery != size).

| Size | Scope | Execution |
|---|---|---|
| **S** | `<= 30` lines, `<= 2` files; no auth, secrets, permissions, trust-boundary parsing, migrations, CI, or agent config | One-line restate, single-spec `dmb start`, fix, regression if behavioral, `dmb prove` + real check. Local stays uncommitted; publish uses S lane + 3-seat 2-of-3 panel. |
| **M** | Few files, one feature or bug with a cause to find | Matched playbook; inline if one owner suffices. Local: uncommitted; publish: Opening a PR. |
| **L** | Cross-cutting, new module, many files, risky, or long-running | Full playbook + subagents, **architect** if shapes differ, **show-me-your-work** trail. |

No remote, local-review ask, or ordinary local S/M edit -> **local edit** (uncommitted + diff review + real proof; skip shipping panels unless auth/permissions/migrations/security/L). Explicit PR/ship/land/queue asks publish via Opening a PR + 3-seat panel. Worktree only for concurrent writers or dirty unrelated work. Discovery/read-only = size `none`.

**4. Tier, Prosecutor & SME.** Pick smallest proven tier (`references/delegation.md`). Run `dmb self-grill init --phase plan` before risky edits and `--phase both --refresh` + `dmb self-grill bundle` (**Confession + Prosecutor + Sieve**, `references/techniques/self-grill.md`) on M/L or sensitive diffs. Complex domains -> **sme-review** (+ **questionnaire**) before specs, loops, or Sprint 2+.

**5. Act, prove, gate, clean, report.** Run `dmb prove` and `dmb gate quality --functions`/`diff` as you go (`references/techniques/code-quality.md`; fresh receipt, zero wrappers, simplify-or-`ack` enforced on ship/Stop/`dmb gate slop`). Run `dmb spec reverify-all`, `dmb gate ci run --cached`, `dmb memory put`, `dmb gate cleanup --apply`, then report result + proof.

## Hard invariants, Containment & Autonomy

- **Full-scope & Spec-to-100 (`references/full-scope.md`, `references/techniques/spec-rubric.md`):** Lock specs BEFORE edits (`dmb start`/`dmb spec init`); WIP caps at `80` (`0/25/50/75/80`) with `--gap`/`--next`; only `dmb prove`/`dmb spec verify` reaches `100`. M/L locks 100% of deliverables/inventory in `dmb loop manifest` (`todo`); only user removes scope. Audits/`/suggest` list **100% of verified high-leverage tasks** (`dmb prompt suggest --root . --limit 0 --json`, waves `P0`/`P1`/`P2`). Pause != done (`dmb checkpoint --pause`).
- **Reasoning gates:** Separate facts, assumptions, unknowns before planning; audit delivery for gaps/overclaims (`dmb self-grill check-diff`, `dmb verify-proof`); 2 stalls -> check premise; 3 failures or 5 unverified edits -> anti-thrash circuit breaker.
- **Contain (`references/contain.md`):** One root (`git rev-parse --show-toplevel`); all writes inside root; temp in `<root>/.scratch/tmp/`; worktrees in `<main>/.worktrees/<branch>/`. Guards enforce file, read, workflow, swarm, MCP, and shell containment.
- **Hardcore & zero reward hacking (`hardcore-mode`, `no-reward-hacking`):** Build the first-principles architectural ceiling, never stubs/MVPs. Never weaken tests/types/coverage/thresholds, mock the SUT, add `.skip`/`--no-cov`/`continue-on-error`, or use primitive stand-ins; enforce `dmb gate reward` (including sealed `run-judge`).
- **SIM & owner rules (`references/techniques/sim.md`, `references/rule-approval.md`):** Before harness edits, run `dmb sim read` -> `propose` -> `record` (append-only `.deepmodebot/sim.json`). With `.deepmodebot/rules/ledger.json`, never edit rule files directly; draft in `.scratch/`, run `dmb rules propose [--user]` (never `init|approve|reject`).
- **Real-artifact proof (`prove-it-works`):** Run the real app/CLI/service; tests alone are not proof. Visual UI (`web|desktop|mobile`) passes `dmb e2e rehearsal init|approve|verdict --strict` over full video; headless CLI/API captures deterministic golden traces.
- **Craft:** Name data shapes first (`model-the-domain`; domains/DBs -> `skill://software-architecture`); M/L adds "Why I chose this" citing read principles; zero lying comments (**no-comments**); secrets -> `skill://secrets-and-auth`; UI -> `skill://frontend-ui` (`dmb gate ui --fail-on-p1`, `dmb gate visual-gate`).
- **PRs & hard stops:** **pr-review** before opening; `dmb pr-agent` once open; **security-audit** (`dmb gate sec`) on sensitive diffs. Own PRs land via **pr-conversation** after exact-head **panel** (3 verifiers, `>= 2` passes) and green checks (`--admin` only on explicit `/land-pr` or `"autonomousMerge": true` for required review alone). Hard stops (batch at end): shared force-push, deleting others' data/branches, deploys/releases, external messages, forge bypasses, spend, user-only creds, outside-root writes, rewriting repo rules.
- **Subscriptions & workers (`references/delegation.md`):** Subscriptions only (unset API keys in children). Start briefs with `Read <this installed skill>/worker.md before anything else.`, assign exclusive files, enforce slices/receipts via `dmb gate worker`.

## Routes

Paths live in `dmb autoroute menu --prompt "<req>" --json` and `references/catalog.md`; open verified `locked_plan.read_targets`.

- **Deepwork:** multi-hour loop/journal/anti-thrash/resume -> **deepwork**; in-flight -> `session-pickup`; pause -> `pause-safely`; handoff -> `handoff`; foggy -> `wayfinder`.
- **PRs & ship:** review PR/"review since" -> **pr-review**; land own PR -> **pr-conversation**; stale PR -> **modernize-pr**; bot issue -> **issue-conversation**; bots -> **github-app**; green -> `babysit`; security -> **security-audit** (`dmb gate sec` + **variant-analysis**); pr-agent -> **pr-agent**; cutover -> **expand-contract**; release -> **release-and-canary**.
- **Repos & plans:** read-only repo -> `skill://contribute`; brief -> `skill://project-brief`; setup -> `setup`; DX -> **devex-review**; triage -> `triage`; outer-loop Slack/bug intake -> **outer-loop-intake**; spec -> `spec`; tickets -> `tickets`; sprints/spec -> `phased-build`; full product -> `end-to-end`; `factory.json`/board/PR queue -> `work-a-queue`; unattended goal -> `run-a-goal`; vague goal -> **goal-review** -> `self-authoring`; harden loop/slop -> **inner-loop**; map repo/PRs/symbols -> **workspace-map** (`dmb map`).
- **Audits & checks:** router -> **autoroute**; upgrade prompt -> **prompt-upgrade**; expert terms -> **reframe**; founder -> **product-lens**; repo gaps/overclaims -> **suggest** (`dmb prompt suggest`); grill plan -> **grill**; audit checks/diff -> **self-grill**; weak tests -> **mutation-testing** (`dmb gate mutate`); stuck -> `bug-fix` + **self-grill**; blast radius -> **blast-radius**; deepen -> **sharpen**.
- **Proofs, design & stack:** Lean/Rocq/TLA+/SMT/Claim-DAG -> **formal-verification** (`dmb verify-proof`); statechart -> `skill://statechart`; formal skills -> `skill://create-formal-verification-skill` / `skill://maintain-formal-verification-skill`; open gaps/vague ambition -> **tournament**; 2+ shapes -> **architect**; contested -> **interrogate**; new app -> **prior-art** (`dmb trending`) -> `skill://deep-stack` -> `end-to-end`; stack-only -> `skill://deep-stack`; SEO/GEO -> `skill://seo-and-geo` (`dmb gate seo`).
- **Docs, UI & media:** office/PDF -> `skill://office-documents` (`dmb gate docs`); motion graphics/video -> `skill://motion-graphics` (`dmb gate motion`) + **video-forensics**; catch up -> **recall** (`catchup-video`); glossary/ADR -> **domain-model**; SOTA research -> `skill://research` (`dmb research`); SME -> **sme-review** / **questionnaire**; A2UI -> **gen-ui**; webhook UI -> **webhook-ui**; E2E -> `dmb e2e` + **visual-e2e**; design -> **open-design-evidence**; perf -> `perf-issue` (`dmb gate perf`/`bench` + **benchmark-checklist**).
- **Build & gates:** complexity -> **code-quality** (`dmb gate quality`); models -> **model-setup**; TDD -> **tdd**; comments -> **no-comments**; prose -> **unslop** + **technical-writing**; gardening -> **correct**; fan-out/fuzz -> **swarm**/**arena**; port -> `refactoring`; gates -> `dmb gate` / `dmb net`.
- **Skills & meta:** `SKILL.md` -> `authoring-a-skill`; personal `-mode`/transcript mining -> **automate-me**; `AGENTS.md`/brief -> **writing-for-agents** (`dmb gate agents`); specialist (`tool-routing`, `git-guardrails`, `pre-commit`, `scrape`, `architecture-review`, `wizard`, `course`, `re-explain`, `reflect`, `retro`, `tracker`, `agent-collaboration`) -> named technique.

## Playbooks, Principles & Library

List playbook steps (`<n>. <short imperative>`) in `todo`; read `references/principles/<name>.md` before citing. Full index (30/26/77): `references/catalog.md`, `references/README.md`.

- **Playbooks (30):** `investigation`, `bug-fix`, `perf-issue`, `hillclimb`, `runtime-forensics`, `trace-forensics`, `feature`, `end-to-end`, `refactoring`, `prototype`, `visual-parity`, `reference-rebuild`, `authoring-a-skill`, `self-authoring`, `eval`, `setup`, `spec`, `tickets`, `triage`, `phased-build`, `wayfinder`, `babysit`, `shipping`, `opening-a-pr`, `run-a-goal`, `work-a-queue`, `session-pickup`, `pause-safely`, `handoff`, `worktree-cleanup` (bespoke -> **figure-it-out**).
- **Library:** `skill://frontend-ui`, `skill://motion-graphics` (`dmb gate motion`), `skill://deep-stack`, `skill://seo-and-geo`, `skill://office-documents`, `skill://agent-harnesses`, `skill://secrets-and-auth`, `skill://software-architecture`, `skill://domain-rules`, `skill://cloud-devsecops`, `skill://deep-learning` (`dmb dl wsp`), `skill://app-automation-relay`, `skill://statechart`, `skill://create-verification-skill`, `skill://maintain-verification-skill`, `skill://create-formal-verification-skill`, `skill://maintain-formal-verification-skill`.

## Writing the reply

- Short declarative sentences, one thought each; no long dashes or mid-sentence colons (colons before lists ok). Never truncate `/suggest`, `/research`, `/tournament`, or audits: list **all** verified high-leverage tasks (`1..N`) by wave.
- Lead with impact; keep playbook sections; never fabricate links/outputs; match counts to fresh runs; label claims (`measured`/`inferred`/`guess`); never punt checks. Write tasks include Spec-to-100 scoreboard (`id | score/100 | left to 100 | proof`).
- **No machinery.** Omit skills, playbooks, routes, sizes, bookkeeping, models/subagents, internal codes unless required or "Why I chose this". Report result, proof, risks, blockers.
