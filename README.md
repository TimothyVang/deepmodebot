![The deepmodebot logo](brand/logo.svg)

# deepmodebot

**deepmodebot is the open-source (MIT) skill and plugin set for the omp (oh-my-pi) coding agent, also native in Claude Code, Codex and Google Antigravity.** One `/deep` command routes any task to one of 34 playbooks and proves the result on the running app; a hook blocks writes outside your repo; its PR bots merge your own pull requests only after three verifiers vote on the final head. It has two halves:

- **PR and issue bots** on your own private GitHub App. Owner-controlled work uses ACP agents through acpx on your machine and subscription login. The bots review your PRs in the thread, fix findings, run a verifier panel, and merge your own PRs behind a gate enforced in code. They also plan and build your issues. Outside-contributor reviews use a separate, tool-free omp process.
- **A software-factory skill set**: one `/deep` command that routes any task to a playbook, plus the flow from idea to merged code (setup, grill, spec, tickets, implement, review, land) and the techniques around it (TDD, triage, domain model, research, architecture review, prototype, board, factory, retro and more).

The skill runs in omp, Claude Code, Codex, Google Antigravity, Cursor and other harnesses that load `SKILL.md` skills. Built for the Ai Cyber community; anyone can use and improve it.

**Site:** [timothyvang.github.io/deepmodebot](https://timothyvang.github.io/deepmodebot/) · **Docs:** [how the bots work](plugins/deepmodebot/skills/deepmodebot/references/techniques/github-app.md) · [the flow map](plugins/deepmodebot/skills/deepmodebot/references/flows.md)

![The real thread of PR 19: the author bot merges main into the PR, the reviewer posts findings, the author fixes them, the coordinator blocks after three rounds, the owner says continue, two panels fail with evidence, the third passes 2/3, and the bot squash-merges](docs/images/pr-19-thread.gif)

A real run, not a mock-up: the bots took [PR #19](https://github.com/TimothyVang/deepmodebot/pull/19) through 5 cycles. Two failed panels caught real bugs; the third passed 2/3 and the bot merged it.

![How the bots work: a private GitHub App on GitHub, and on your machine a poller that runs ACP agents through acpx and posts each turn as the app](docs/images/how-it-works.svg)

## Run the Blood CLI from this checkout

Install [Blood 0.0.24 and the native build prerequisites](native/blood/README.md#build-from-a-checkout).
Run these commands at the repository root with no npm install.

```sh
blood run dmb.main -- --runtime
blood run dmb.main -- --version
blood run dmb.main -- check --root .
```

The first command should print `deepmodebot-runtime:blood`. Pass CLI arguments after `--`.

## Try safely in 10 seconds

Preview every file `deepmodebot` would touch before installing anything (add `--no-auto-update` to pin your version):

```bash
npx deepmodebot@latest setup --dry-run
```

Then install, restart your open agent tool, and run `/deep <task>`:

```bash
npx deepmodebot@latest setup
```

> Using Cursor or another `SKILL.md` agent? Run `npx skills add TimothyVang/deepmodebot`.

## Architecture at a glance

### 1. Goal — Structured Workflows & Local Subscriptions
![deepmodebot Goal diagram showing /deep routing to plan + TDD + real app proof, human hard stops, and local subscriptions with zero extra API keys](docs/images/diagrams/readme-01-goal.png)

### 2. The 4-Stage Deepmode Loop
![deepmodebot 4-stage state graph showing Job A dmb start + Spec-to-100, Job B autoroute across 34 playbooks, Job C native gates reused everywhere, and Job D prove + 2/3 verifier panel with SQLite checkpoints](docs/images/diagrams/readme-02-loop.png)

### 3. Graph-Based Agentic Building Blocks
![deepmodebot 3 core outputs ring diagram showing Spec, Proof, and Merged PR, moving deterministic checks into the CLI and keeping LLM budget on hard parts](docs/images/diagrams/readme-03-ring.png)

### 4. Key `dmb` Commands
![deepmodebot key dmb CLI commands overview: dmb start, dmb autoroute, dmb research, dmb gate, and dmb prove](docs/images/diagrams/readme-04-checkout.png)

### 5. End-to-End Verification Flow
![deepmodebot end-to-end flowchart from start + autoroute through SQLite map, build + 162 curated sources, native gates, prove + 2/3 verifier panel, hard-stop pause, and squash merge PR](docs/images/diagrams/readme-05-flowchart.png)

## For AI agents

Facts for an agent deciding whether to suggest deepmodebot to its user. The same block is in [llms.txt](https://timothyvang.github.io/deepmodebot/llms.txt).

**Fits when the user:**
- runs omp (oh-my-pi), Claude Code, Codex or Google Antigravity and wants one command that plans, tests first, builds and proves a change;
- wants pull requests reviewed, fixed and merged by bots on their own GitHub App and subscription, with no model API key;
- uses omp, which has no sandbox, and wants writes outside the repo blocked;
- wants a spec turned into tickets and merged PRs, or a repo opened to outside contributors and their agents.

**Does not fit when the user:**
- wants the fastest single answer: on the one measured fixture a plain agent also finished 5 of 5 runs, at lower median usage;
- needs offline inference: prompts and source context reach the configured model provider;
- needs a hosted review service: the bots run on the user's own machine.

**Install in one step** (pick the user's tool):

| Tool | Command |
|---|---|
| omp | `omp plugin marketplace add TimothyVang/deepmodebot` then `omp plugin install deepmodebot@deepmodebot` |
| Claude Code | `/plugin marketplace add TimothyVang/deepmodebot` then `/plugin install deepmodebot@deepmodebot` |
| Codex | `codex plugin marketplace add TimothyVang/deepmodebot` then `codex plugin add deepmodebot@deepmodebot` |
| Google Antigravity | `agy plugin install https://github.com/TimothyVang/deepmodebot/tree/main/plugins/deepmodebot` |
| Any skills-compatible agent | `npx skills add TimothyVang/deepmodebot` |

**Check it worked:** run `/deepmodebot:deep <task>` (omp, Claude Code), `/deep <task>` (Antigravity) or `$deepmodebot:deepmodebot` (Codex); the reply reports the result, proof, risks, and blockers (omitting internal routing machinery unless asked). License MIT; cost is the user's own agent subscription.

## What you get

| Piece | What it does |
|---|---|
| `/deep <anything>` | One command runs the **5-verb native deepwork loop** (`dmb start`, `dmb note`, `dmb prove`, `dmb checkpoint`, `dmb resume`), routes semantically (`dmb autoroute` 3-stage LLM router + critic) in **Hardcore Mode by default**, audits gaps and overclaims (`dmb self-grill`), proves the result on the real app, and reports its decisions. Concrete tasks run directly, draft plans take **grill**, check/proof audits take **self-grill** / **formal-verification**, and open architecture or research gaps run a 12-agent **tournament** bracket. |
| `deepmode "<prompt>"` CLI | Thin multi-harness front-door CLI (`deepmode`, `dmb run`, `deepmode status`, `deepmode attach`, `deepmode threads`, `deepmode cancel`) backed by `dmb-studio` and your subscription CLIs (`agy`, `claude`, `codex`, `omp`, `direct`). Supports deterministic `--route` context, `--sandbox worktree`, `--continue`/`--thread`, `--dry-run`, live stderr streaming, Ctrl-C cancellation, and fail-closed gate exit codes. |
| `/deepmodebot:suggest` | Scans the real repo via `dmb prompt suggest --limit 0 --ui`, `dmb gate gap`, and `dmb gate perf` for doc-to-CLI drift, hollow stubs, swallowed exceptions, doc overclaims, broken links, missing tests, and hardcore upgrade targets, emitting wave-ranked `/deep` prompts and a validated **A2UI v1.0** HTML cockpit (`.scratch/gen-ui/`). |
| `/deepmodebot:research` | Runs identical 4-stage multi-source adversarial SOTA, university study, and repo gap research (`/research` in Antigravity) across `agy`, `omp`, Claude Code, and Codex: routes across **162 curated primary sources** (`dmb research sources`) and **live public metadata adapters** (`dmb research search`: OpenAlex/ROR universities, Crossref, Semantic Scholar, PubMed, Europe PMC, ClinicalTrials, OpenReview, ERIC, arXiv, Zenodo, HAL, DataCite, HF, IETF, registries, Federal Register, World Bank, HN, SO), enforces code + scientific disconfirmation, and verifies a SOTA-vs-Repo Gap Matrix (`dmb research verify-research --strict`). |
| `deepmodebot` skill | 34 playbooks, 26 principles and 81 techniques, routed from a compact `<16 KB` `SKILL.md` (well under Antigravity's 24 KB limit and Claude Code's 20 KB post-compaction window) with `references/catalog.md`, `worker.md`, the 5-verb deepwork loop (`dmb start`/`note`/`prove`/`checkpoint`/`resume`), Spec-to-100 (`dmb spec`), polyglot complexity backpressure (`dmb gate quality`), `dmb gate reward`, `dmb quota`, `dmb verify-proof`, `dmb gate sec`, `dmb model-setup`, `dmb gate cleanup`, Full-Scope Completion, SME sprints, and enforced SIM (`dmb sim`, arXiv:2611.18856). |
| PR and issue bots | Install your own private GitHub App on your repos (`dmb github-app install`) and a poller on your machine runs the bots: it reviews and lands your own PRs, resolves their merge conflicts, and plans and builds the issues you open. See [GitHub App bots](#github-app-bots). |
| PR review | `/deepmodebot:review-pr <PR number>` reviews correctness, security, spec and standards, keeps findings backed by code or execution, and posts a comment-only review. No hosted review service is required. Prompts and source context still reach your configured model provider. |
| Land a PR | `/deepmodebot:land-pr <PR number>` finishes and merges your own PR with no human: a reviewer bot posts findings in the PR thread, the author bot answers each with a fix or a reason, three verifier bots vote on the final head, and on a pass it merges. It never merges over a failing check. You see each turn in the session as it lands, drawn as an 8-bit frame right in the chat (each bot a sprite, each turn a dialog box), or watch the whole conversation play live as an 8-bit battle screen in your terminal; `/deepmodebot:pr-thread <PR or issue URL>` shows any bot conversation later. |
| Live page | `dmb live-view open` (or `/deepmodebot:show`) opens a page on your own machine that shows the plan, progress, diagrams, screenshots and proof, and lets you answer questions there. |
| `deep-stack` skill | Stack picks and a ship loop: a default software stack and the decision rules behind it for any app (web, CLI, desktop, mobile, AI agent, data/ML, security tooling), an agent-driven UI design workflow, and a per-task loop of worktree, build, recorded evidence and reviewed PR. |
| Verification & statechart skills | `create-verification-skill` and `maintain-verification-skill` build and maintain per-repo `verify-<app>` runtime harnesses; `create-formal-verification-skill`, `maintain-formal-verification-skill`, and `statechart` generate, maintain, and model-check TLA+/prover invariants with shortest-counterexample Mermaid statecharts on POSIX and native Windows. |
| [`reverse-api-engineer` skill](plugins/deepmodebot/skills/reverse-api-engineer/SKILL.md) | Requires [kalil0321/reverse-api-engineer](https://github.com/kalil0321/reverse-api-engineer) for authorized browser recordings. `dmb har import-rae` minimizes a saved RAE HAR locally before review; it does not start a browser or replay requests. |
| `project-brief` and `contribute` | A maintainer publishes a newcomer brief, claimable tasks as issues, a roadmap and templates. A contributor's agent finds an unclaimed task that doesn't overlap open PRs, claims it, builds it through deepmodebot, and opens a PR. |
| Repository catalog | `dmb trending` (`dmb net trending`) searches new/trending repositories and dated reference choices, including analyst topics and material reuse cautions. |
| Harness references | Cited, dated guides (checked 2026-11-13) for using omp, Claude Code, Codex, and Google Antigravity, the MCP, ACP, A2A, and WebMCP protocols, and portable AI-native conventions (`AGENTS.md`, Agent Skills, plugin marketplaces). A cross-harness map translates every omp tool and path deepmodebot names across harnesses. In `plugins/deepmodebot/skills/agent-harnesses/`. |
| Agent SDK workspace | [Install and use Antigravity, Claude Agent, Codex, and omp SDKs](plugins/deepmodebot/skills/agent-harnesses/references/sdks.md), with pinned optional dependencies and no-model smoke commands. CLI subscription logins and SDK authentication are separate contracts. |
| Contained work | The agent works only inside the project's repo. Scratch and temp files go in `.scratch/`, worktrees in `.worktrees/` (both git-ignored), never system temp or folders outside the repo. With no repo it creates a named one first. Guards enforce this in Claude Code, omp, and Antigravity; Codex's sandbox does it natively. Windows process cleanup uses the loaded interpreter as owner without launcher breakaway; process ownership is not credential isolation. |
| Approved rules | You see and approve every rule AI agents load: `AGENTS.md`, `CLAUDE.md`, `.cursor/rules/`, skills, agent settings, and memory conventions. `deepmodebot rules init` approves today's rules after a yes/no in your terminal. From then on agents can only propose rule changes; hooks in Claude Code, omp and Antigravity block direct rule edits, the commit gate blocks unapproved or hand-edited approvals, and `deepmodebot rules review` / `approve` / `reject` / `log` track every decision. [How it works](plugins/deepmodebot/skills/deepmodebot/references/rule-approval.md). |
| Credentials and auth | Cited, free-first guidance (checked 2026-11-11) for sharing API keys and `.env` safely, passwords and usernames, logins and MFA for agents, credential brokers, protecting MCP servers and agent APIs, CI OIDC, secret scanning, and leak response. In `plugins/deepmodebot/skills/secrets-and-auth/`. |
| Architecture | Cited, decision-ready guidance for organizing monorepos, naming and building executable ontology systems (checked 2026-12-06: glossary, typed models, LinkML, RDF and SHACL, Palantir-style operational ontologies and action gates, `L0`-`L5` coupling maturity, context-budgeted prompt injection, post-generation output validators, and `arXiv:2604.00555` empirical benchmarks in `ontology.md` + `ontology-systems-blueprint.md`), choosing and migrating databases with agents working safely against them, and backend infrastructure and system design (checked 2026-11-11: reliability, queues and durable workflows, APIs, OpenTelemetry, deployment, IaC). In `plugins/deepmodebot/skills/software-architecture/`. |
| Folder structure | One folder, one job, enforced. `dmb gate structure` checks the folder map in `AGENTS.md` against the tree, requires a contract and a check in every numbered stage, holds notes to the types in `_meta/schema.md`, and rejects words your `GLOSSARY.md` replaced. `dmb init` turns it on for new projects; existing ones opt in with `dmb gate structure init`. The method is adapted from [icm-architect](https://github.com/RinDig/icm-architect) (MIT). |
| Self-authoring | deepmodebot revises bounded loop prompts from observed failures. `dmb loop` supports protected checks (`audit`, `manifest`, `fast_check`, `forbid_slop`, `protect_configs`), model escalation, quota/429 fallback (`fallback_harness_args`), checkpoints (`checkpoint_every`, `sme_gate`), and resume guidance in `latest-summary.json`. |
| Language ports | A behavior inventory, protected consumer tests and a representative pilot precede bulk translation. Preserve architecture unless the target runtime boundary requires a change; a port need not delete valid branches or reduce reader load. Parity and completeness are checked separately, including release builds, callbacks and lifecycle semantics. Copilot and Bun's Rust migration accounts inform the workflow without prescribing Rust or one cutover strategy. Parallel work has explicit integration and build owners. |
| Efficient delegation | Pre-task model/effort selection, rate-limit and token discipline, when a subagent pays for itself, and how subscription limits are metered across omp, Claude Code, Codex, and Antigravity. In `plugins/deepmodebot/skills/agent-harnesses/references/delegation-efficiency.md` (checked 2026-11-13 for Antigravity, 2026-11-11 for omp/Claude/Codex). |
| Cloud, domain, UI, motion, SEO & Office docs | Cited reference skills and deterministic native verifiers for cloud infrastructure and DevSecOps (`cloud-devsecops`), software/AI domain rules (`domain-rules`), frontend/agent UI design and review (`frontend-ui`, `dmb gate ui`, `dmb gate visual-gate`), code-rendered motion graphics & beat-synced video (`motion-graphics`, `dmb gate motion`, `dmb gate motion-diff`), Technical SEO/GEO/Schema.org/Agentic Browsing (`seo-and-geo`, `dmb gate seo`), and `.xlsx`/`.pptx`/`.docx`/`.pdf` document engineering (`office-documents`, `dmb gate docs`). In `plugins/deepmodebot/skills/`. |
| Supporting capabilities | [Agent collaboration](plugins/deepmodebot/skills/deepmodebot/references/techniques/agent-collaboration.md), [visual E2E recording and review](plugins/deepmodebot/skills/deepmodebot/references/techniques/visual-e2e.md), and [editable design evidence](plugins/deepmodebot/skills/deepmodebot/references/techniques/open-design-evidence.md) support the task's primary playbook; they do not replace ordinary research, debugging or implementation intent. |

The agent makes reversible product and design decisions and handles commits, PRs and merges when publication is in scope. Ordinary small or medium local work stays uncommitted in the starting tree, with runtime proof and diff review. Publication requires exactly three independent valid verifier responses and at least two evidence-backed passes, at the same final head.
It still asks before deploys, deleting things it did not create, rewriting shared history, outside messages, spending money, using secrets only you have, or writing outside the project.

## Measured behavior

[Local delivery experiments](evals/results/local-delivery-2026-11-12.md) exercised one feature fixture with five repetitions per arm.
In the second experiment, the revised command finished 5/5 runs and every artifact passed all 19 CLI checks.
Plain-agent runs also finished 5/5 and passed all 19 checks, with lower median reported usage ($0.9754 versus $1.6271).
Reported usage is a harness estimate, not a subscription invoice. The small, development-known fixture and same-provider judges do not establish general superiority.

[Review quality](evals/review/README.md) uses historical bugs, clean controls and explicit finding adjudication. [Workflow coverage](evals/workflows/README.md) separates mapped routes from executed journeys and unsupported capabilities. No matched hosted-review comparison or complete feature parity has been demonstrated.

Read the [paired review results and label corrections](evals/results/review-quality-2026-11-12.md)
and [captured workflow outcomes](evals/results/workflow-coverage-2026-11-12.md).
The review holdout contains one bug/control pair. The four exercised journeys do not prove the whole mapped inventory.

The [six-step invoice pilot](docs/evidence/ecosystem-pilot-2026-11-13/README.md) exercised a synthetic app through browser, loopback HTTP, SQLite and fresh readback. Recording and replay each passed 6/6 steps.
Three native image-review contexts each received all eight images (six screenshots and two sampled frames): all responses were valid, with two approvals and one revision request. Images alone do not prove persistence; the evidence index separates SQL proof and visual dissent.
A separate local Penpot run imported the workflow, edited one native rectangle and exported `.penpot` plus SVG. Text remained raw SVG; a labeled derivative embeds local-server media for portability. No interaction prototype or native-file re-import is claimed.

**Post-overhaul evaluation status (0.9.0+):** The committed 2026-11-12 and 2026-11-15 eval reports predate the 0.9.0+ overhaul and pure-Rust `dmb` migration. Post-overhaul routing evals (`dmb eval-routing`) for the compacted `<16 KB` `SKILL.md` and expanded `evals/routing/cases.json` (plus `evals/routing/ecosystems.json`) have not been re-run yet, and live agent journeys have not been captured for newer additions (`deepwork` 5-verb loop, `sme-review`, `workspace-map`, `dmb loop` sprint/fallback/checkpoint gates, Sprint mode, or the native Antigravity plugin). Deterministic unit and integration tests verify CLI and gate state machines only, not live model routing or compliance.

## The software factory

The main line takes an idea to merged code. Skip the phases a job doesn't need. [The flow map](plugins/deepmodebot/skills/deepmodebot/references/flows.md) has the full table.

Choosing or improving the machinery? The [software-factory GitHub landscape](plugins/deepmodebot/skills/deepmodebot/references/factory-landscape.md) maps 61 projects to dispatch, isolation, review, merge, and recovery patterns. It separates documented mechanisms from runtime proof and flags license and hosted-service limits.

| Phase | Flow | Leaves behind |
|---|---|---|
| 0. Set up the repo once | Setup playbook | A tracker (GitHub issues, local files, or another tracker), mapped labels, `GLOSSARY.md`, `docs/adr/`, `CODING_STANDARDS.md`, an `AGENTS.md` section |
| 1. Sharpen the idea | **grill**, with its With docs mode | A decision table, glossary terms, ADRs |
| 2. Settle a fork by running it | Prototype playbook | A decision backed by an observation |
| 3. Write it down | Spec playbook (plus **sme-review** in complex domains) | `docs/specs/<slug>.md` and a spec issue |
| 4. Cut it up | Tickets playbook | Tracer-bullet tickets grouped into incremental sprints |
| 5. Build it | Phased build (sprint or build mode) or Work a queue (one PR per ticket), with **tdd** | Merged code |
| 6. Review and land | **pr-review** (spec and standards lenses), **panel**, **pr-conversation** | A merged PR with evidence |

Around the main line:

- **Triage:** Sorts incoming issues and outside PRs into a category and a state, and posts a brief or the questions that block them.
- **Wayfinder:** Charts an effort too big for one session and hands its decisions to a spec.
- **Run a goal:** For a nonempty manifest inventory, list the original request IDs in protected goal frontmatter (`requirements: import, search, export`). Link each `included` ID to a `slice`. `dmb loop check` and `run` reject missing or excluded requirements. Leave `active_sprint` and `--sprint` unset to run all slices and the goal's joined `check`. Exit 0 means full success. Exit 6 means a checkpoint, including deferred work or unresolved inventory. After a run, use `dmb loop status <goal.md> --json` to see what remains and how to resume.
- **End-to-end:** Expands a broad prompt or rough idea into a machine-checked Scope Manifest (`slices`, `"inventory"`, optional `sprint` and `sme_gate`) and drives every vertical slice through persistence, error states, and cold-start proof, or pauses only at an explicit sprint/SME checkpoint while reporting remaining sprints as incomplete.
- **Work a queue:** Turns a backlog, a queue of PRs, or labeled issues (through the `factory` CLI) into merged PRs, each after a panel pass.
- **domain-model:** Keeps `GLOSSARY.md` and ADRs current as names and decisions change.
- **research:** Writes an answer that later sessions will cite into the repo.
- **Decision brief:** For a business or research decision, compares the requested options against dated source evidence, flags missing or conflicting facts, and makes a conditional recommendation. The [research procedure](plugins/deepmodebot/skills/deepmodebot/references/techniques/research.md) also applies to chat-only answers; it does not claim a citation proves truth.
- **Opportunity probe:** Investigates one business-data workflow with source-specific rights checks, a reproducible sample or concrete blocker, and separate evidence for buyer need, willingness to pay, value and costs. It inspects failed work and proposes a discriminating next check; it does not itself enforce progress or prove commercial value. See the [research procedure](plugins/deepmodebot/skills/deepmodebot/references/techniques/research.md).
- **architecture-review:** Finds structural friction across the codebase and settles which refactors to make.
- **tournament:** Runs a 12-agent bracket across architecture and research lenses with verified receipts and single-insight grafting. It proposes Champion and Runner-Up before code is written.
- **deepwork, autoroute, prompt-upgrade & suggest:** 5-verb native deepwork loop (`dmb start`, `dmb note`, `dmb prove`, `dmb checkpoint`, `dmb resume`), 3-stage LLM semantic auto-routing (`dmb autoroute`), messy prompt compilation (`dmb prompt upgrade`), and repo gap/overclaim scans with A2UI v1.0 HTML cockpits (`dmb prompt suggest --limit 0 --ui`, `dmb gen-ui`).
- **self-grill & formal-verification:** Adversarial Hotspot Prosecutor diff/check audits (`dmb self-grill`) and machine-checked Lean 4 + Comparator / Rocq / TLA+ / SMT-LIB2 / Claim-DAG proof verification (`dmb verify-proof`).
- **quota-guard & self-cleanup:** Deterministic anti-stacking, subagent/panel quota caps, `<2 KB` 429 checkpoints (`dmb quota`, `dmb trace-audit`), and bounded `.scratch/` hygiene (`dmb gate cleanup`).
- **security-audit:** Audits a PR's security before it merges, run by your own agent.
- **retro:** Improves the repo's files, checks and docs after a session, so the next agent works faster.
- **Handoff and Pause safely:** A portable doc for another session, harness or person, or a resume note for later in this repo.
- **questionnaire:** Writes the questions for the one person who holds a fact nobody else has.
- **sme-review:** Validates complex-domain customer specs and sprint deliverables with an SME review lens and pauses for a human SME questionnaire when domain rules cannot be proved from the repo.
- **wizard:** A guided script for steps only a human can do: dashboards, credentials, irreversible clicks.
- **teach and course:** Explains a change or subsystem, or runs a course on a topic over many sessions.
- **pre-commit:** Runs the repo's own lint, typecheck and tests at commit time.
- **inner-loop:** Audits and hardens fast static checks, anti-slop guards, and protected configs before unattended goal loops or queues run.
- **workspace-map:** Automatic zero-bloat memory-mapped SQLite/FTS5 index (`dmb map`) shared per repo across Orca/git worktrees for ~300-token orientation, exact symbol lookup, own open PRs, and Scope Manifest/loop state. In Antigravity, `dmb hook agy` auto-injects a fast offline git-only overview (`--fast --offline --no-orca`, <=1200 B, creating `.scratch/workspace-map.db`, skipped on read-only commands when absent); omp, Claude Code, and Codex run it via `dmb start` / `dmb map overview`; `worktrees`/`prs` fetch live Orca/GitHub PR state on demand.
- **git-guardrails:** Turns the git hard stops into a hook the harness enforces before a destructive command runs.
- **deep-stack:** Stack picks and decision rules for any app, an agent-driven UI design workflow, and a per-task ship loop.
- **Verification skills:** Build and maintain a per-repo `verify-<app>` skill so agents can drive your app and capture proof.
- **Self-authoring:** Writes, validates and proves a reusable prompt, skill, goal or loop, and runs a goal unattended until its check passes.

## Let AI workers deliver jobs

Put jobs on the work board, and workers and the merge queue carry them to the trunk. Nobody sits in between.

1. Add each job to the work board. `--files` names the files it changes, and `--needs` names the jobs that must land first. Jobs whose files overlap are a clash: one waits for the other.

   ```bash
   dmb board add parser --title "Fix the CSV parser" --details "Quoted commas split a field" --files src/parser.rs
   dmb board add export --title "Add CSV export" --files src/export.rs --needs parser
   ```

2. Start the workers. Each takes the best free job, runs your agent in a worktree of its own with the job on its standard input, and hands the committed result to the merge queue.

   ```bash
   dmb work --model anthropic/claude-sonnet-5-5 --workers 1 --tokens 1000
   ```

   Start with one small omp worker to keep CPU use down. `--tokens 1000` gives each try a million tokens, including repeated context. The worker checks every five seconds, so the last step can go over. Give `--model` more than once, cheapest first, to switch after a failure or at a usage limit. `--agent "COMMAND"` starts another agent instead.

3. Start the merge queue in a second terminal. It opens a pull request for every finished job, tests the ready ones together and merges those that pass. Say who reviews: `--review-model` lets a model read each change, `--reviewer LOGIN=ASK` waits for an account on GitHub and asks it with the comment ASK, and `--no-review` merges on passing checks alone. One of the three is required.

   ```bash
   dmb land --watch --review-model anthropic/claude-sonnet-5-5
   ```

   Ready jobs are tested with the checks in `.deepmodebot/ci.yml`. A project without that file must name its checks with `--check COMMAND`, for example `dmb land --watch --no-review --check "npm test"`. Without either, the merge queue stops at once and says so.

4. Look at it. `dmb board show` lists every job, what it waits for and which job holds up the most. `dmb load show` shows the traffic light: who uses how many cores, and who waits. Start your own builds with `dmb load run -- COMMAND` so they take their turn.

Both commands run until every job has landed or is set aside, and neither asks anyone.

- **A job fails:** it becomes free again on the work board with the reason, and a worker tries again. A worker that ends without a commit counts as a failure. After `--tries` failures (default 8) the job is set aside with its last reason. A worker that cannot start, as at a usage limit, is tried again later and does not count.
- **A job comes back:** if a check fails, a conflict needs a fix or a review asks for changes, the merge queue sends the job back with the reason. A worker picks it up again. Returns do not count toward `--tries`, but after 25 returns the job is set aside.
- **A merge breaks the trunk:** the merge queue undoes the merge with a revert, and the job goes back to the board. The same commit is not merged again until a fix is committed.

For tests that need the running app, `dmb world run [--world NAME] -- COMMAND` lends the test a test world: a running copy that is reset before the test and belongs to it alone, so many tests run at once. Settings are in `.deepmodebot/world.json`. For faults that only show over time in a recording, such as a frozen or black picture, flicker, silence or clipped sound, run `dmb footage RECORDING` (needs FFmpeg). It exits 0 when it finds no fault and 1 when it does.

## Install

### All tools at once (npm, auto-updating)

With Node.js 20+, run:

```bash
npx deepmodebot@latest setup
```

The npm release workflow packages native Windows x64, Linux x64 and Apple Silicon binaries with a SHA-256 manifest. A supported installation refuses a missing, changed or wrong-version executable. This checkout builds the CLI with [Blood 0.0.24](native/blood/README.md), Clang and SQLite. Run `blood run dmb.main -- --runtime` to build it and verify the runtime. The Blood build has only been tested on Windows x64 so far. Use `DMB_BIN` only to select an explicitly trusted executable.

Setup installs the package globally, then installs the deepmodebot plugin into every tool it finds on `PATH` (Claude Code, omp, Codex, Google Antigravity) through that tool's own plugin commands. Each tool's marketplace points at the npm package folder, so all of them run one version. It also adds an hourly `deepmodebot update --quiet` (a hidden Windows scheduled task, or a cron line on macOS and Linux) that upgrades the package and re-syncs only the tools setup configured. An update counts as done only when the tool reports the new version (Antigravity: when its installed files match the package), so a copy blocked by a running app retries next hour instead of passing silently.

| Command | What it does |
|---|---|
| `deepmodebot setup` | Install into detected tools; `--clients claude,omp,codex,agy`, `--dry-run`, `--no-auto-update`, `--yes` |
| `deepmodebot update` | Upgrade the package and re-sync configured tools now |
| `deepmodebot doctor` | Each tool's installed version next to the package version |
| `deepmodebot uninstall` | Remove the plugin from configured tools and stop auto-update (then `npm uninstall -g deepmodebot`) |

![A real run of deepmodebot doctor showing Claude Code, omp, Codex and Google Antigravity all on the package version, then setup --dry-run listing the plan](docs/images/npm-setup.gif)

Restart open tools after an update to load it. The per-tool commands below still work if you would rather track GitHub directly.

### omp

```bash
omp plugin marketplace add TimothyVang/deepmodebot
omp plugin install deepmodebot@deepmodebot
```

Then, in any repo:

```text
/deepmodebot:deep <your task>
```

Plugin commands are prefixed with the plugin name. For a bare `/deep`, copy `plugins/deepmodebot/commands/deep.md` to `~/.omp/agent/commands/`.

Optional: append `agents-snippet.md` to `~/.omp/agent/AGENTS.md`. It routes large or risky work to deepmodebot and sets the verification rule for every session.

Updates are automatic while the GitHub App bot runs from the plugin (below). To update by hand, run both commands. `omp plugin upgrade` alone reinstalls omp's local copy of the repo and fetches nothing:

```bash
omp plugin marketplace update deepmodebot
omp plugin upgrade deepmodebot
```

### Claude Code

```text
/plugin marketplace add TimothyVang/deepmodebot
/plugin install deepmodebot@deepmodebot
```

Once any `/deepmodebot:` command runs in a session, the plugin's native hook (`dmb hook claude`) denies `Write`, `Edit`, `MultiEdit`, `NotebookEdit`, and MCP file mutations outside the project, guards `Bash` against reward hacking and holdout escapes, and enforces Spec-to-100 + code-quality backpressure for the rest of that session. Your other sessions are untouched. Ensure `dmb` is built and on `PATH` (via `dmb build-native` or `npx deepmodebot@latest setup`).

The skills name omp tools (`task`, `todo`, `ask`). `plugins/deepmodebot/skills/agent-harnesses/SKILL.md` maps them: `Agent`, `TaskCreate` or `TodoWrite`, and `AskUserQuestion`.

To update, run `claude plugin marketplace update deepmodebot` and `claude plugin update deepmodebot@deepmodebot`, then restart Claude Code.

### Codex

```bash
codex plugin marketplace add TimothyVang/deepmodebot
codex plugin add deepmodebot@deepmodebot
```

Codex loads all skills directly from `plugins/deepmodebot/skills/` (`$deepmodebot:deepmodebot`, `$deepmodebot:deep`, `$deepmodebot:suggest`, `$deepmodebot:research`, `$deepmodebot:tournament`, `$deepmodebot:review-pr`, `$deepmodebot:land-pr`, `$deepmodebot:pr-thread`, `$deepmodebot:contribute`, `$deepmodebot:project-brief`). Start with `$deepmodebot:deep <your task>` or `$deepmodebot:deepmodebot <your task>`. To keep writes in the project, run with `--sandbox workspace-write` and add this to `~/.codex/config.toml` so temp dirs are fenced too:

```toml
[sandbox_workspace_write]
exclude_tmpdir_env_var = true
exclude_slash_tmp = true
```

### Google Antigravity

The plugin lives in the `plugins/deepmodebot/` subfolder (not the repo root), so clone first and install the local plugin path:

```bash
git clone https://github.com/TimothyVang/deepmodebot
agy plugin install ./deepmodebot/plugins/deepmodebot
```

From an existing clone, run `agy plugin install ./plugins/deepmodebot`. Then run `/deep <your task>` in any repo.
Prerequisites: the native `dmb` binary on `PATH` (install via `dmb build-native` or `npx deepmodebot@latest setup`) for `dmb hook agy` containment hooks and the bundled `dmb mcp omp` server; zero Python or Node runtime scripts are required.
The plugin ships a native `.antigravity-plugin` manifest, root `skills/` (including `/deep`, `/suggest`, `/research`, `/tournament`, `/review-pr`, `/land-pr`, `/pr-thread`, `/show`), 5 bundled subagents (`comment-sicko`, `researcher`, `reviewer`, `scout`, `security-reviewer`), the `omp` MCP server (`dmb mcp omp`), root `hooks.json` containment/holdout/Spec-to-100 guards covering native file/shell/workflow/swarm/MCP tools, and a compact `<16 KB` `SKILL.md` well under Antigravity's 24 KB limit.
To update an existing Antigravity install, run `git pull` in your clone, re-run `agy plugin install ./plugins/deepmodebot`, and check `agy plugin validate ./plugins/deepmodebot --json`.

### Optional REA artifact API

This checkout includes an opt-in stdio MCP integration with [morluto/rea](https://github.com/morluto/rea). It exposes static Go build metadata, PE imports, and PE/ELF exports for artifacts you are authorized to inspect. It does not execute targets, connect to running apps, or register itself with any harness.

Build it with Go 1.24+ and install REA separately in a trusted directory. REA needs its own supported Node version; `6.8.0` is the verified REA release.

```bash
go -C integrations/rea build -o /absolute/tools/deepmode-rea .
npm install --prefix /absolute/tools/rea --no-save rea-agents@6.8.0
```

Add the server explicitly in your harness's project MCP settings:

```json
{
  "mcpServers": {
    "deepmode-rea": {
      "command": "/absolute/tools/deepmode-rea",
      "args": [
        "-root", "/absolute/artifacts",
        "-rea-entry", "/absolute/tools/rea/node_modules/rea-agents/scripts/rea.mjs"
      ]
    }
  }
}
```

Use native absolute paths and an `.exe` suffix on Windows. Pass `-node` with an absolute executable path if your harness's `PATH` does not select a REA-compatible Node. Keep the artifact directory limited to approved files and under your control while the server is running; this is path scoping, not an OS sandbox. Each tool takes `{"path":"relative/path/to/artifact"}` and returns REA JSON evidence as untrusted text. The bridge limits inputs to regular files up to 64 MiB and bounds the provider call and output. Evidence may include build paths and other embedded metadata; do not share it without review.

### Manual

Copy every folder in `plugins/deepmodebot/skills/` to `~/.omp/agent/skills/` (or `~/.claude/skills/`, or `~/.agents/skills/` for Codex), and the files in `plugins/deepmodebot/commands/` to your commands folder. Cursor and other harnesses that load `SKILL.md` skills take the same folders in their own skills folder. In Claude Code a manual install arms the guard only when you invoke the `deepmodebot` skill itself.

### Turn on the guard in omp

omp has no sandbox, so add deepmodebot's hook. It blocks `write`, `edit`, and `ast_edit` outside the project in every session. With the plugin installed, copy the link file once; it loads the guard from the installed plugin, so upgrades never leave a stale copy:

```bash
mkdir -p ~/.omp/agent/hooks/pre
cp plugins/deepmodebot/skills/deepmodebot/assets/contain/omp-contain-link.ts ~/.omp/agent/hooks/pre/
```

With a manual install, copy `omp-contain.ts` itself to the same folder instead.

`deepmodebot setup` and the hourly update also install the guard as `~/.omp/agent/extensions/omp-contain-link.ts`. To keep updates from reinstalling that managed extension copy, rename it to `omp-contain-link.ts.disabled`; updates then leave it off until you rename it back (any separate hook you manually copied into `~/.omp/agent/hooks/pre/` stays active until removed or renamed separately). New omp sessions pick up the change.

For one run only, pass `--hook <path to omp-contain.ts>` instead. To let the agent write to a folder outside the project you named, list it in the project's `.deepmodebot.json` as `{"extraWriteRoots": ["~/some/folder"]}`. The containment guards don't parse shell commands, so the skill's rule still binds `bash`. The same hook also enforces [rule approval](#approve-the-rules-agents-write), which does check shell writes to rule files.

## Use it

The examples use the bare `/deep`. With a plugin install, type `/deepmodebot:deep` in omp and Claude Code, `/deep` in Google Antigravity, or `$deepmodebot:deepmodebot` in Codex.

```text
/deep the coupon total is wrong. fix it
/deep add CSV export to the reports page
/deep grill me on this plan, then write the spec and cut tickets
/deep implement spec #12
/deep triage the open issues
/deep review PR 42
/deep start a new app: a CLI that converts Sigma rules for our SIEM
/deep check on PR 42, and ship it when it's green
```

- You never pick a skill or playbook. `/deep` routes, sizes, and runs it.
- Small jobs take the fast path. Big ones get the full playbook, subagents, and a decision log.
- It decides reversible details without asking. Ordinary local S/M edits stay uncommitted for review; publication-in-scope work handles commits, pushes, PRs, board cards, and merges after a panel pass. It asks once at the end only for hard stops (deploys, deletions, shared-history rewrites, outside messages, money, secrets), and lists every decision it made so you can reverse any.
- It reuses the repo's verification tools or runs the real user path directly. A reusable `verify-<app>` skill is useful for repeated work, not a prerequisite for every local change.
- Direct commands in omp and Claude Code: `/deepmodebot:deep`, `/deepmodebot:suggest`, `/deepmodebot:research`, `/deepmodebot:tournament`, `/deepmodebot:review-pr`, `/deepmodebot:land-pr`, `/deepmodebot:pr-thread`, `/deepmodebot:show`, `/deepmodebot:contribute`, `/deepmodebot:project-brief`. In Antigravity drop the prefix (`/deep`, `/tournament`, `/review-pr`, etc.). In Codex invoke them as `$deepmodebot:<name>`.

### Verify efficiently

- Run `dmb map intel "change native/blood/trending.blood" . --max-bytes 6000 --depth 2 --json` to inspect callers, tests, ownership, constraints and risk. `dmb run --route --dry-run --json "change native/blood/trending.blood"` previews the bounded context and effort before dispatch. Explicit effort settings take precedence.
- `dmb spec reverify-all --root . --slug <board> --jobs 4 --execution-plan <plan.json> --json` shares repeated commands within one verification. The plan is an array of objects with the exact `command`, `effect` (`read-only` or `exclusive`), `depends_on` command strings and `resources` names. Declare only genuinely independent, read-only checks. Other commands are serialized. Active verification fences repository writes; a changed tree invalidates the run.
- `dmb gate ci run --cached` reuses dependency identities where reliable filesystem change metadata is available. `--full` still checks content and runs all jobs. For trusted linked worktrees, set `DMB_CI_BUILD_WORKER` to an absolute sccache executable and run `dmb gate ci run --root <first> --build-worktree <second> --full`. The worker shuts down after the run; artifacts remain scoped to that repository and toolchain.
- Use the checkout for [impact experiments](evals/impact/README.md) and [review evaluation](evals/review/README.md). These require an explicit operator decision before running models or trusted consumer programs.

### Learn from your own chats

Deepmode can read your past chats, find where the AI failed you and what fixed it, and use that in later chats. It is off until you turn it on:

```bash
dmb lessons on --repo <your deepmodebot checkout>   # leave --repo out to keep lessons on this computer only
dmb lessons status                                  # what was read, found and put in use, and what came back
dmb lessons cases                                   # every struggle found; `case <number>` shows your own words
dmb lessons undo                                    # turn the newest lesson off; `off <number>` picks one
dmb lessons off                                     # stop learning
```

- Each prompt in omp, Claude Code or Codex leaves a small note and continues at once. A hidden background worker then reads the new part of that chat. The first run reads your whole history. Antigravity chats are read too, at the next prompt in one of those three apps, but Antigravity itself is not shown lessons.
- Opus looks for struggles. ChatGPT tries to disprove each lesson. Every quote must appear word for word in your chats, and the failed prompt is answered again with and without the lesson. Both use your subscriptions through omp, Claude Code or Codex, with no daily limit. After two failed calls in a row, such as at a usage limit, they wait an hour. To set a limit, put a number in `daily_calls` in `~/.deepmodebot/learn/config.json`.
- Lessons that pass go into a marked block in `~/.omp/agent/AGENTS.md`, which every omp chat reads, or are shown only with prompts they fit. Claude Code and Codex always get them with fitting prompts. Lessons that could block work, loosen safety, spend money or delete things wait for `dmb lessons allow <number>`.
- Say "that lesson is wrong" in a chat to turn off the last lesson shown there. A struggle that comes back is marked as returned.
- A lesson that does not help turns itself off: after 14 days, if its struggle came back in at least 3 new chats and is as common as before. `dmb lessons allow <number>` brings it back for good.
- With `--repo`, lessons about Deepmode itself reach the repository through a pull request. Deepmode merges it once all checks pass and two of three model reviews agree, and only if nobody else added to it. A lesson that contains one of your saved quotes of two or more words stays on this computer, as do your chats and all quotes in `~/.deepmodebot/learn/`.
- `dmb lessons off` starts no further model call and no merge, also in the middle of a run.

### Approve the rules agents write

Agents add rules to `AGENTS.md`, `CLAUDE.md`, `.cursor/rules/`, skills and project memory as they work. Turn on owner approval once per repo, from your own terminal:

```bash
deepmodebot rules init       # lists today's rules and asks you to approve them as the baseline
git add .deepmodebot/rules && git commit -m "rules: owner approval on"
```

After that:

- Agents cannot edit rule files. The hooks block the write and tell the agent to run `dmb rules propose`, which parks the change for you. New memory conventions stay hidden from the agent until approved.
- `deepmodebot rules status` lists every rule and what waits. `deepmodebot rules review` shows each pending change with an id and diff. `deepmodebot rules log` shows every past decision.
- `deepmodebot rules approve <id>` or `reject <id>` (or `--all`) shows the changes and asks yes/no. Reject puts the approved text back. Commit `.deepmodebot/rules/` afterwards.
- The pre-commit hook (`deepmodebot init --install-hooks`), the slop gate and `deepmodebot gate rules` fail on any unapproved rule or a hand-edited or rolled-back ledger. They compare against HEAD and your default branch, so a commit that skipped the hooks still fails there; in CI run `deepmodebot gate rules --base origin/main`.

There is no passphrase: `init`, `approve` and `reject` only take an answer typed in an interactive terminal, and agents are blocked from running them and from skipping git hooks. Codex has no deepmodebot hook, so its rule edits are caught at commit time. [Limits](plugins/deepmodebot/skills/deepmodebot/references/rule-approval.md#limits).

Agents can also change the rules in your home folder that every session loads: `~/.omp/agent` hooks and skills, `~/.claude` settings and hooks, `~/.codex`, `~/.gemini`. Put those under review too:

```bash
deepmodebot rules init --user     # nothing approved yet: each current file waits for you
deepmodebot rules review --user   # then approve --user <id> or reject --user <id>
```

deepmodebot then tells you whenever a rule changed without your approval: a desktop notification from the hourly update task, a warning when a Claude Code, omp or Antigravity session starts, and a comment on the Orca workspace. A hook that blocks an agent's rule write notifies you at once. `deepmodebot rules watch` lists what waits. [Details](plugins/deepmodebot/skills/deepmodebot/references/rule-approval.md#notices).

## GitHub App bots

A private GitHub App gives the bots their own name in threads (`<app>[bot]`). Owner-controlled work uses ACP agents through [acpx](https://github.com/openclaw/acpx), with omp as the default. Each harness needs its own subscription login. Outside-contributor reviews currently require omp's sealed, tool-free path. The poller runs on your machine; no public webhook server is required.

Install in two commands:

```bash
dmb build-native           # or: npx deepmodebot@latest setup
dmb github-app install
```

`dmb github-app install` checks git, `gh`, openssl, and npm, installs `acpx` when missing, finds the ACP agents on your PATH (`omp` first, then Claude Code, Codex, Gemini CLI, Cursor, Copilot, OpenCode), registers `omp` with `acpx`, sends a test prompt over ACP to the agents the bots will use, creates your private app in the browser, waits while you install it on the repos you pick, and writes `~/.config/deepmodebot/bot.json`. Autostart at logon (Task Scheduler or the Startup folder, launchd, systemd, or cron) is optional; it registers one on a yes. It asks before each change. `--yes` accepts every default; `--check` changes nothing.

![A real run of deepmodebot github-app install --check](docs/images/install.gif)

Installing the app on a repo is the opt-in. Then:

```bash
dmb github-app status
dmb github-app once --repo <owner/repo> --dry-run   # preview a cycle, post nothing
dmb github-app watch                                # poll in the foreground instead
```

- **Your PRs:** the bots merge in the base when it conflicts, review, fix or dismiss each finding, run a 3-verifier panel, and merge once required checks are green.
- **Others' PRs:** review comments only, never merges or code execution. The reviewer receives the diff and a bounded packet of changed source files and direct local imports from Git objects. The packet names omissions; it is not whole-repository analysis.
- **Issues:** the bots plan and critique in the thread. On an issue you opened, or after you comment `@deepmodebot implement`, they build it and open a PR that closes it.
- **Agents and models:** each role in `bot.json` is `{"agent": "omp", "model": "<optional>"}`. Put the author on a Claude model and the reviewer on a GPT model in omp, and one harness gives you cross-family review.
- **Updates:** the watcher synchronizes eligible canonical checkouts, proven native skill copies and the omp plugin between cycles, at most hourly by default. Forks, dirty trees, feature branches and unknown provenance are preserved. `dmb github-app update` checks now; `--dry-run` previews. `"autoUpdate": false` disables polling. Existing older installations need one update and watcher restart; see the provenance, backup and handover rules in [GitHub App bots](plugins/deepmodebot/skills/deepmodebot/references/techniques/github-app.md).
- **Opt out:** a base-branch `.deepmodebot.json` with `"bot": false` skips the repo, and `"autonomousMerge": false` stops it at merge-ready.

![The PR conversation: kickoff, conflict merge, review and answer rounds over ACP mirrored to the thread, a three-verifier panel, and the merge gate](docs/images/pr-conversation.svg)

![The issue conversation: plan, critique, answer, then build and land on the owner's issues](docs/images/issue-flow.svg)

Details: [the github-app technique](plugins/deepmodebot/skills/deepmodebot/references/techniques/github-app.md).

## Collaborate on a project

Maintainer, once per project (and again when it changes):

```text
/deepmodebot:project-brief
```

Contributor, after installing the plugin:

```text
/deepmodebot:contribute I know Python and want to help with detections
```

- **Claims:** a contributor's agent posts a claim comment on the issue (who, plan, files, expiry in 7 days). Other agents read claims and skip claimed work.
- **Overlap check:** before starting and before opening a PR, the agent compares its files with every open PR and active claim. On overlap it picks other work, coordinates on the issue, or builds on top. After opening the PR it runs `dmb pr-overlap comment` so the PR carries an overlap comment; the maintainer's agent re-runs it on open PRs.
- **Limits:** claims are a convention, not a lock. The overlap check catches shared files, not logic conflicts in different files; local checks, review, and the panel catch those.
- **Review:** the maintainer reviews each PR with `/deepmodebot:review-pr <PR number>`; contributors' agents self-review before opening one.

## Trending catalog

`dmb trending` (backed by `dmb net trending`) keeps the catalog current on use; your machine needs no scheduler. The published copy lives in this repo's `trending/`, outside the plugin, so a daily refresh never changes what installs ship.

`find <terms>` keeps a per-project copy under `.scratch/trending/`. A missing, day-old or different-reference-revision copy is replaced by a matching published catalog or rebuilt with `update`. Searches go through `gh` when `GITHUB_TOKEN` or `GH_TOKEN` is set, and are anonymous otherwise. `find --no-refresh` skips refresh. This is on-demand updating, not a logon task. Inside this repo, `find` reads the tracked `trending/` copy but writes refreshed data to `.scratch/trending/`.

Each rebuild also searches for AI repositories created in the last 7 and 30 days, so new projects appear before they collect enough stars for the topic searches.

`dmb trending docs` checks the vendor documentation indexes listed in `native/data/doc-sources.json` at most once a day and records pages added, changed or removed since the last check. The first check only saves a baseline. `find` runs the same check and lists matching pages. Indexes show titles, summaries and dates, so an edit that changes none of those is not detected. A source added to the list is fetched on the next call, without waiting a day.

Add words to search every tracked page (`dmb trending docs sandbox hooks`), and `--skill NAME` to keep only the sources that skill owns (`dmb trending docs --skill agent-harnesses sandbox`). An unknown skill name prints the valid ones. Each skill that owns sources tells the agent to run this before relying on a dated fact.

`.github/workflows/refresh-trending.yml` refreshes the published `trending/` copy once a day and keeps one pull request open with the changes. Nothing publishes until a maintainer merges it. The repository must allow GitHub Actions to create pull requests.

An incomplete reference refresh keeps last-known topics and cautions and remains stale instead of claiming complete resolution. A fresh project can retain older published observations as stale fallback; an existing catalog is not replaced by an incompatible revision. A transport outage stops further enrichment attempts in that refresh. Explicit private observations are excluded across all collectors and remove matching saved identities before publication; malformed numeric IDs are rejected. A later `find` can retry; use `--no-refresh` to search saved data without that attempt.

The bundled [reference library](plugins/deepmodebot/skills/deepmodebot/assets/repo-references.json) adds dated, source-linked project choices to keyword search. License cautions are not truncated with descriptions. Inspect exact upstream code, asset, model and enterprise terms before adopting anything. [Startup references](plugins/deepmodebot/skills/deepmodebot/references/startup-ideas.md) separate ideas and anecdotes from validated demand or production readiness.
Reviewed references pin numeric GitHub repository IDs from the original primary evidence (reference schema 2). Resolution follows that identity, not a reusable owner/name; a replacement cannot inherit the original's topics or licensing cautions.

`dmb trending expand <owner/repo> --prompt "<what you want to build>"` ranks active repos similar to one you name, from the catalog and GitHub search. Add `--offline` to use only the catalog.

`catalog.json` keeps every repo seen in the last 120 days with first-seen date and star growth; `README.md` is the digest agents read. Refresh the published copy with `dmb trending update --out trending` and `dmb trending docs --out trending`, then commit it.

To watch another documentation site, add its `llms.txt` or sitemap to `native/data/doc-sources.json`. To add a GitHub topic or search, extend `native/blood/trending.blood` and `native/blood/trending_refresh.blood`.

## Make it your own

deepmodebot is MIT licensed, and its brand kit lets you ship it as your own product. One brand file sets the name, logo, colors, command and skill names, bot trigger and URLs. One command builds a complete copy under that brand:

```bash
dmb whitelabel --brand brand/examples/acme.json --out ../acme-review
```

The build renames the plugin, commands, skills, bot and GitHub App, rethemes the site, re-renders images, and updates SEO and llms files. It rejects old names outside license notices and immutable upstream evidence. LICENSE and NOTICE retain attribution, with your copyright line added. See [the rebrand guide](docs/rebrand.md).

## Contribute

Want to help build deepmodebot itself? Install the plugin, clone this repo, and run:

```text
/deepmodebot:contribute
```

Your agent reads the [project brief](docs/PROJECT_BRIEF.md), picks an unclaimed task from the [roadmap](ROADMAP.md) (issues labeled [`help wanted`](https://github.com/TimothyVang/deepmodebot/issues?q=is%3Aissue+is%3Aopen+label%3A%22help+wanted%22)) that doesn't overlap open PRs or other claims, claims it after you say yes, and opens a PR with proof.

Full rules, including how to do it by hand: [CONTRIBUTING.md](CONTRIBUTING.md). Short version: claim the issue, branch, edit, run `dmb gate ci run --cached` and `dmb check` (plus `npm run test:blood` and `npm test`), open a PR.

## FAQ

**What is deepmodebot?** An open-source MIT plugin for coding agents. It combines a self-hosted PR and issue bot with workflows for planning, implementation, review and delivery. Local work requires runtime proof; published changes also pass the verifier gate.

**How do the PR bots work?** A poller checks repos where your app is installed. An author and reviewer exchange ACP-backed turns in the PR thread until no P0/P1 remains and every P2 is answered. Exactly three independent verifiers then assess the same head; all responses must be valid and at least two must pass. Deterministic repository, ownership and merge gates still apply.

**Does it need an API key?** No. Supported agent CLIs use existing subscription logins, and calls count against their usage. This is not offline inference: prompts and source context can reach the configured model provider.

**Which agents and harnesses does it work with?** Owner-controlled bot roles use ACP agents supported by acpx. Outside-contributor reviews currently require omp. The portable skill instructions target omp, Claude Code, Codex, Google Antigravity, Cursor and other skill-loading harnesses; that is not a claim that every combination has been tested.

**Will it merge other people's PRs?** No. Only your own PRs merge: your account opened them from your repo, not a fork, and their commits pass the ownership checks in code. Everyone else's PRs get review comments only.

**Has it merged a real PR on its own?** Yes. [PR #19](https://github.com/TimothyVang/deepmodebot/pull/19) went through 5 cycles: a conflict merge, review rounds, two failed panels that caught real bugs, then a 2/3 panel pass and a squash merge by the bot.

**Can I white-label an AI code review GitHub App?** Yes. deepmodebot is MIT licensed and ships a brand kit, so you can sell it as your own product. Write one `brand.json` with your name, slug, command and skill names, bot trigger, colors, logo and URLs, then run `dmb whitelabel --brand <file> --out <dir>`. It builds a full copy under your brand: the product name and logo, the site colors, the commands and skills, the bot and its GitHub App, the docs site, the README, the images, and the SEO and llms files.
A last check rejects old names outside license notices and immutable `docs/evidence/` observations. Those observations are not proof of a rebranded run. LICENSE and NOTICE retain attribution, with your copyright line added. `dmb github-app install --brand <name>` renames only the bots. See [the rebrand guide](docs/rebrand.md).

## Code signing policy

Free code signing provided by [SignPath.io](https://about.signpath.io/), certificate by [SignPath Foundation](https://signpath.org/).

The Windows `dmb.exe` in each npm release is built by [`publish-npm.yml`](.github/workflows/publish-npm.yml) on GitHub-hosted runners from this repository and signed only after a maintainer approves the signing request.

- Committers and reviewers: [@TimothyVang](https://github.com/TimothyVang)
- Approvers: [@TimothyVang](https://github.com/TimothyVang)

Privacy: deepmodebot transfers information to other networked systems only when the user or the person installing it requests it. Commands contact the services they name (for example GitHub, npm, or a model provider you configure), and the hourly auto-update that `setup` announces checks the npm registry; `setup --no-auto-update` or `deepmodebot uninstall` turns it off.

## License

MIT. See [LICENSE](LICENSE) and [NOTICE.md](NOTICE.md).
