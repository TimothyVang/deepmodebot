---
name: deepmodebot
description: "Hardcore Mode deepwork orchestrator (/deep, Deepmodebot): 5-verb Blood deepwork loop, LLM autoroute, Confession + Adaptive Prosecutor, quota-safe delegation, real-app proof."
hooks:
  PreToolUse:
    - matcher: "Write|Edit|MultiEdit|NotebookEdit|Bash|Agent|Read|Grep|Glob|LS|NotebookRead|mcp__.*"
      hooks:
        - type: command
          command: 'exec dmb hook claude enforce'
---

# Deepmodebot

Paths are relative to this skill (`skill://deepmodebot/...` in `omp`; resolve on disk elsewhere). CLI: native Blood `dmb` (`deepmodebot`).

**Cross-harness:** Guards ship for `agy`, `claude`, `codex`, `omp` (`skill://agent-harnesses`). Map `omp` tools: `task` -> subagents/`acpx`, `todo` -> tasks, `ask` -> one question, `.omp/skills/` -> `.claude/skills/` or `.agents/skills/`. Limits: `dmb loop run|improve` targets `auto|claude|codex|agy|omp` (common provider API keys stripped); `dmb pr-agent` uses `omp`; `security-audit` needs `claude` on POSIX.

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

**0. Confirm intent first.** Read the request, prior decisions and relevant facts. At `/goal` or Deepmode kickoff, agree on outcome, scope, proof and delivery authorization. Ask once only if ambiguity changes the outcome; otherwise state assumptions and proceed. Headless runs choose a reversible default.

Resolve routine blockers without handing them back. Check the failing caller, local precedent and prior attempts. If the answer depends on an external contract, read version-matched primary sources and test a counterexample locally. Keep private details out of queries. Choose the smallest reversible fix, log the evidence and rejected alternative with `dmb note`, implement it and rerun the original check. A failed approach calls for a different probe, not another identical attempt. Checkpoint only genuine access, approval or irreversible decisions. Finish independent work and report the remaining decisions together.

**1. Orient & resume.** For a question or read-only inspection, answer from the smallest relevant source and finish without starting a board, CI or workers. For edits, recover an active board with `dmb resume --root .` or run `dmb start` once. Use `dmb map query <term>` for focused lookup. Inspect remote state only when delivery needs it. Outside an existing project, follow Contain.

**2. Semantic route (`references/techniques/autoroute.md`).** For multi-step or uncertain work run `dmb autoroute menu --prompt "<req>" --json` -> LLM JSON -> `dmb autoroute verify --prompt "<req>" --decision-stdin --strict --json` (headless: `dmb autoroute route --prompt "<req>" --json`), then open `locked_plan.read_targets`. Messy asks -> `dmb prompt upgrade`. When external evidence matters, chain **research**/`prior-art` (`dmb research`, `dmb trending`, `dmb net fetch-papers`) and `dmb gate gap`; an example repo or product the user did not require is one candidate to compare (`dmb trending expand`), not the spec; re-route via `dmb autoroute reroute`.

**3. Size & delivery.** Use `dmb quota plan --root . --task "<intent>" --json` once per scope. Include `--base <ref>` for the actual diff and `--merge-gate` when selecting final verification. Follow the returned task and review limits. Keep small tasks inline, reuse a reviewer across a PR's review rounds, and leave orchestration to the outer coordinator. A child returns evidence to its parent without launching another team. Escalate when scope or risk grows. Repository gates and independent verification requirements still apply.

| Size | Scope | Execution |
|---|---|---|
| **S** | `<= 30` lines, `<= 2` files; no auth, secrets, permissions, trust-boundary parsing, migrations, CI, or agent config | One-line restate, single-spec `dmb start`, fix, regression if behavioral, `dmb prove` + real check. Publish through the S lane only when authorized. |
| **M** | Few files, one feature or bug with a cause to find | Matched playbook; inline if one owner suffices. Local: uncommitted; publish: Opening a PR. |
| **L** | Cross-cutting, new module, many files, risky, or long-running | Full playbook within the delegation budget, **architect** if shapes differ, **show-me-your-work** trail. |

Keep local work uncommitted unless asked to publish. For authorized delivery, open one PR per independent slice, each from its own worktree, and push each as soon as its proof passes. Never wait on one PR's checks, review or merge before pushing the next. Follow Opening a PR. Respect PR-only and hold instructions. Use a separate worktree when concurrent writers or unrelated edits could interfere.

**4. Tier, Prosecutor & SME.** Pick smallest proven tier (`references/delegation.md`). Run `dmb self-grill init --phase plan --prompt "<ask>"` before risky edits and `--phase both --refresh` + `dmb self-grill bundle` (**Confession + Prosecutor + Sieve**, `references/techniques/self-grill.md`) on M/L or sensitive diffs. Complex domains -> **sme-review** (+ **questionnaire**) before specs, loops, or Sprint 2+.

**5. Act, prove, recover.** Run targeted checks while editing. Use `dmb prove --root . --slug <slug>` for stale proofs and a fresh quality receipt, then `dmb gate ci run --cached` where configured. Keep full logs in `.scratch/`, capture the exit code first and feed the saved log to `dmb compact` on stdin for a short failure summary. Reuse valid results. When a job is running, wait for its completion notification and continue independent work. Diagnose, fix and retry failures within scope. Checkpoint before a handoff. Pause only at a real blocker. See `references/techniques/deepwork.md`.

## Hard invariants, Containment & Autonomy

- **Systems decisions:** For performance work or a consequential architecture choice in any language, use `references/systems-library.md`. Match the workload to a case, read the relevant passage when available, and test what would disprove the choice on this system.

- **Full-scope & Spec-to-100 (`references/full-scope.md`, `references/techniques/spec-rubric.md`):** Lock specs BEFORE edits (`dmb start`/`dmb spec init`); WIP caps at `80` (`0/25/50/75/80`) with `--gap`/`--next`; only `dmb prove`/`dmb spec verify` reaches `100`. For every multi-item goal, list original request IDs in protected goal `requirements` before mapping them to `dmb loop manifest` inventory and `todo`. Only the user removes scope. Audits/`/suggest` list **100% of verified high-leverage tasks** (`dmb prompt suggest --root . --limit 0 --json`, waves `P0`/`P1`/`P2`). Pause != done (`dmb checkpoint --pause`).
- **Finish the original goal.** Map each request and follow-up to a concrete outcome, its real entrypoint and evidence. Work through all slices by default. After each pass, compare the actual result to the request, not just your plan. Missing behavior? Keep implementing. Blocked item? Finish independent work and report the exact unblock step. Only close when the joined user workflow and every requested outcome pass.
- **Reasoning gates:** Separate facts, assumptions, unknowns before planning; audit delivery for gaps/overclaims (`dmb self-grill check-diff`, `dmb verify-proof`); 2 stalls -> check premise; 3 failures or 5 unverified edits -> anti-thrash circuit breaker.
- **Contain (`references/contain.md`):** One root (`git rev-parse --show-toplevel`); all writes inside root; temp in `<root>/.scratch/tmp/`; worktrees in `<main>/.worktrees/<branch>/`. Guards enforce file, read, workflow, swarm, MCP, and shell containment.
- **Hardcore & zero reward hacking (`hardcore-mode`, `no-reward-hacking`):** Build the first-principles architectural ceiling, never stubs/MVPs. Never weaken tests/types/coverage/thresholds, mock the SUT, add `.skip`/`--no-cov`/`continue-on-error`, or use primitive stand-ins; enforce `dmb gate reward` (including sealed `run-judge`).
- **SIM & owner rules (`references/techniques/sim.md`, `references/rule-approval.md`):** Before harness edits, run `dmb sim read` -> `propose` -> `record` (append-only `.deepmodebot/sim.json`). With `.deepmodebot/rules/ledger.json`, never edit rule files directly; draft in `.scratch/`, run `dmb rules propose [--user]` (never `init|approve|reject`).
- **Real-artifact proof (`prove-it-works`):** Before testing, name the domain and judge the real artifact by user and expert outcomes; follow the domain and multimodal method in `references/principles/prove-it-works.md`. Tests alone are not proof. Visual UI (`web|desktop|mobile`) passes `dmb e2e rehearsal init|approve|verdict --strict` over full video; headless CLI/API captures deterministic golden traces.
- **Craft:** One folder, one job; new top-level folders need a row in the `AGENTS.md` folder map and names use `GLOSSARY.md` words (**folder-structure**, `dmb gate structure`). Name data shapes first (`model-the-domain`; domains/DBs -> `skill://software-architecture`); M/L adds "Why I chose this" citing read principles; zero lying comments (**no-comments**); secrets -> `skill://secrets-and-auth`; UI -> `skill://frontend-ui` (`dmb gate ui --fail-on-p1`, `dmb gate visual-gate`).
- **PRs & hard stops:** **pr-review** before opening; `dmb pr-agent` once per eligible head (skip size S); **security-audit** (`dmb gate sec`) on sensitive diffs. Land authorized own PRs through **pr-conversation** after a 2-of-3 **panel** pass and green required checks at that head (`--admin` only on explicit `/land-pr` or `"autonomousMerge": true` for required review alone). Hard stops (batch at end): shared force-push, deleting others' data/branches, deploys/releases, external messages, forge bypasses, spend, user-only creds, outside-root writes, rewriting repo rules.
- **Subscriptions & workers (`references/delegation.md`):** Subscriptions only (unset API keys in children). Start briefs with `Read <this installed skill>/worker.md before anything else.`, assign exclusive files, enforce slices/receipts via `dmb gate worker`.

## Routes

Paths live in `dmb autoroute menu --prompt "<req>" --json` and `references/catalog.md`; open verified `locked_plan.read_targets`.

- **API engineering:** HTTP/REST/GraphQL/gRPC contracts, OpenAPI/TypeSpec, RFC 9457/9745/8594, signed cursors, 202 jobs, gateways, webhooks, SSRF, idempotency, or SDK/CLI/MCP parity -> `skill://api-engineering`.

- **Deepwork:** multi-hour loop/journal/anti-thrash/resume -> **deepwork**; in-flight -> `session-pickup`; pause -> `pause-safely`; handoff -> `handoff`; foggy -> `wayfinder`.
- **PRs & ship:** review PR/"review since" -> **pr-review**; land own PR -> **pr-conversation**; stale PR -> **modernize-pr**; bot issue -> **issue-conversation**; bots -> **github-app**; green -> `babysit`; security -> **security-audit** (`dmb gate sec` + **variant-analysis**); pr-agent -> **pr-agent**; cutover -> **expand-contract**; release -> **release-and-canary**.
- **Repos & plans:** read-only repo -> `skill://contribute`; brief -> `skill://project-brief`; setup -> `setup`; DX -> **devex-review**; triage -> `triage`; outer-loop Slack/bug intake -> **outer-loop-intake**; spec -> `spec`; tickets -> `tickets`; sprints/spec -> `phased-build`; full product -> `end-to-end`; `factory.json`/board/PR queue -> `work-a-queue`; unattended goal -> `run-a-goal`; vague goal -> **goal-review** -> `self-authoring`; harden loop/slop -> **inner-loop**; map repo/PRs/symbols -> **workspace-map** (`dmb map`).
- **Audits & checks:** router -> **autoroute**; upgrade prompt -> **prompt-upgrade**; expert terms -> **reframe**; founder -> **product-lens**; repo gaps/overclaims -> **suggest** (`dmb prompt suggest`); grill plan -> **grill**; audit checks/diff -> **self-grill**; weak tests -> **mutation-testing** (`dmb gate mutate`); stuck -> `bug-fix` + **self-grill**; blast radius -> **blast-radius**; deepen -> **sharpen**.
- **Proofs, design & stack:** Lean/Rocq/TLA+/SMT/Claim-DAG -> **formal-verification** (`dmb verify-proof`); statechart -> `skill://statechart`; formal skills -> `skill://create-formal-verification-skill` / `skill://maintain-formal-verification-skill`; open gaps/vague ambition -> **tournament**; 2+ shapes -> **architect**; contested -> **interrogate**; new app -> **prior-art** (`dmb trending`) -> `skill://deep-stack` -> `end-to-end`; stack-only -> `skill://deep-stack`; SEO/GEO -> `skill://seo-and-geo` (`dmb gate seo`).
- **Docs, UI & media:** office/PDF -> `skill://office-documents` (`dmb gate docs`); motion graphics/video -> `skill://motion-graphics` (`dmb gate motion`) + **video-forensics**; catch up -> **recall** (`catchup-video`); glossary/ADR -> **domain-model**; folder layout/workspace/"structure this for agents" -> **folder-structure**; SOTA research -> `skill://research` (`dmb research`); SME -> **sme-review** / **questionnaire**; A2UI -> **gen-ui**; live page (plan, proof, questions) -> **live-view** (`dmb live-view`); webhook UI -> **webhook-ui**; E2E -> `dmb e2e` + **visual-e2e**; design -> **open-design-evidence**; perf -> `perf-issue` (`dmb gate perf`/`bench` + **benchmark-checklist**).
- **Build & gates:** complexity -> **code-quality** (`dmb gate quality`); TypeScript -> **typescript-best-practices**; models -> **model-setup**; TDD -> **tdd**; comments -> **no-comments**; markdown audit -> **no-prose**; prose -> **unslop** + **technical-writing**; gardening -> **correct**; fan-out/fuzz -> **swarm**/**arena**; port -> `refactoring`; gates -> `dmb gate` / `dmb net`.
- **Skills & meta:** `SKILL.md` -> `authoring-a-skill`; personal `-mode`/transcript mining -> **automate-me**; `AGENTS.md`/brief -> **writing-for-agents** (`dmb gate agents`); specialist (`tool-routing`, `git-guardrails`, `pre-commit`, `scrape` (also "find/clone every X"), `architecture-review`, `wizard`, `course`, `re-explain`, `reflect`, `retro`, `tracker`, `agent-collaboration`) -> named technique.

## Playbooks, Principles & Library

List playbook steps (`<n>. <short imperative>`) in `todo`; read `references/principles/<name>.md` before citing. Full index (34/26/81): `references/catalog.md`, `references/README.md`.

- **Playbooks (34):** `investigation`, `bug-fix`, `perf-issue`, `hillclimb`, `runtime-forensics`, `trace-forensics`, `feature`, `end-to-end`, `refactoring`, `prototype`, `visual-parity`, `reference-rebuild`, `authoring-a-skill`, `self-authoring`, `eval`, `setup`, `spec`, `tickets`, `triage`, `multi-phase-plan`, `phased-build`, `wayfinder`, `babysit`, `shipping`, `opening-a-pr`, `autonomous-run`, `autopilot-full`, `autopilot-stack`, `run-a-goal`, `work-a-queue`, `session-pickup`, `pause-safely`, `handoff`, `worktree-cleanup` (bespoke -> **figure-it-out**).
- **Library:** `skill://frontend-ui`, `skill://motion-graphics` (`dmb gate motion`), `skill://deep-stack`, `skill://seo-and-geo`, `skill://office-documents`, `skill://agent-harnesses`, `skill://api-engineering`, `skill://secrets-and-auth`, `skill://software-architecture`, `skill://domain-rules`, `skill://cloud-devsecops`, `skill://deep-learning` (`dmb dl wsp`), `skill://app-automation-relay`, `skill://reverse-api-engineer`, `skill://statechart`, `skill://create-verification-skill`, `skill://maintain-verification-skill`, `skill://create-formal-verification-skill`, `skill://maintain-formal-verification-skill`.

## Writing the reply

- Short declarative sentences, one thought each; no long dashes or mid-sentence colons (colons before lists ok). Never truncate `/suggest`, `/research`, `/tournament`, or audits: list **all** verified high-leverage tasks (`1..N`) by wave.
- Lead with impact; keep playbook sections; never fabricate links/outputs; match counts to fresh runs; label claims (`measured`/`inferred`/`guess`); never punt checks. Write tasks include Spec-to-100 scoreboard (`id | score/100 | left to 100 | proof`).
- **No machinery.** Omit skills, playbooks, routes, sizes, bookkeeping, models/subagents, internal codes unless required or "Why I chose this". Report result, proof, risks, blockers.
