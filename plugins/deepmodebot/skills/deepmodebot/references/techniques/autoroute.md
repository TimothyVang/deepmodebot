# autoroute

**Use when:** starting any non-trivial task (automatically on model invocation or `/deep`), whenever a prompt is messy, compound, or spans multiple domains, or mid-task when new code evidence invalidates the original route. Never rely on regex matching alone to choose a workflow.

Regex cannot understand human phrasing, tone, frustration, skepticism, or compound goals. Instead, **deepmodebot uses the LLM itself** to read what the user typed against the live disk catalog (zero regex-prior anchoring in the prompt), then enforces **checks and balances** in code plus a bounded Round-2 LLM critic before executing.

## 3-stage LLM semantic auto-routing loop

1. **Stage 1: Build the live disk catalog & repo facts packet (zero regex bias).** Run:
   ```bash
   dmb autoroute menu --root "<project-root>" --stdin --json <<'EOF'
   <raw user prompt>
   EOF
   ```
   *(Headless / CLI callers without an active chat LLM can run `dmb autoroute route --root "<project-root>" --stdin --harness auto --json` to invoke the user's logged-in subscription LLM `agy`/`claude`/`codex` directly through Stages 1–3, stripping API keys and never spending `omp` tokens.)*
   `menu` discovers playbooks, techniques, routable references, plugin sibling skills, and project-local skills from disk. It collects live repo facts plus `pre_flight_clarification` (`dmb prompt clarify`) and emits `llm_router_prompt` with **no regex mode guess**.
   Use the main skill's Route Step 0 to resolve intent. Treat `pre_flight_clarification` as advisory: inspect available facts before asking and never treat a headless default as authorization.
   Done when the actor, outcome, success evidence, and requested delivery boundary are clear enough to route.

2. **Stage 2: Ask the LLM to decide semantically.** Using the full menu and repo facts (inline structured reasoning, or a fast read-only `scout` subagent on large/ambiguous asks), output a single JSON route decision:
   - `decoded_intent`: restate the user's objective, observable success, and delivery boundary before choosing a mode. `deliverables`: enumerate every requested output or action without turning a proxy into a goal.
   - `candidate_seeds`: each repo, URL, example product, or suggested mechanism the user offered, with its exact `quote`, `kind`, and `pinned: true` only when the user requires it. `underlying_job`: the outcome without the unpinned ones.
   - `primary_mode` and exact `route_file` from the live menu. Deepmode route files are relative to this skill's root, e.g. `references/techniques/visual-e2e.md`. Sibling and project skills use `skill://<name>` and can name a file within that skill. If both exist, `research` selects the Deepmode technique by default; `skill://research` selects the separate skill.
   - `secondary_techniques` (e.g., `self-grill`, `no-comments`, `security-audit`, `why`, `how`, `formal-verification`) and `reference_skills` (`skill://frontend-ui`, `skill://api-engineering`, `skill://secrets-and-auth`, `skill://software-architecture`, `skill://cloud-devsecops`, `skill://agent-harnesses`, `skill://domain-rules`, `skill://deep-stack`)
  - `size` (`S`/`M`/`L`/`none`), `self_grill` (`none`/`plan`/`checks`/`both`), `hardcore_mode` (default `true`; `false` only on explicit minimal/prototype opt-out), `hardcore_ceiling` (1-sentence first-principles engineering target), `confidence` (`0.0`–`1.0`), `runner_up`, `why_not_runner_up`, `needs_prompt_upgrade`, and `hard_stops`.
   Done when the JSON decision covers every deliverable and names why the runner-up lost.

3. **Stage 3: Enforce checks and balances (code gate + bounded critic).** Pipe the LLM's JSON decision into the deterministic verifier:
   ```bash
   dmb autoroute verify --root "<project-root>" --prompt "<raw prompt>" --decision-stdin --strict --json <<'EOF'
   <decision JSON>
   EOF
   ```
   The verifier enforces five gates:
   - **Disk & containment existence:** rejects any hallucinated `primary_mode`, `route_file`, `secondary_technique`, or `reference_skill` (including `skill://` subpaths or `..` escapes) not present on disk.
   - **Size & safety floor:** read-only/discovery modes must be `none`; any prompt or diff touching auth, secrets, permissions, migrations, payments, CI workflows, or agent config cannot be `S` and requires `self_grill` + security companions.
   - **Anti-blunder & Hardcore anti-sandbagging guards:** blocks lazy `tournament` dumping on concrete anchors without justification, flags shallow `feature`/`bug-fix` collapse when specialized playbooks fit (`perf-issue`, `runtime-forensics`, `trace-forensics`, `hillclimb`, `visual-parity`, `reference-rebuild`, `formal-verification`, `gen-ui`, `video-forensics`, `suggest`, `prompt-upgrade`, `no-comments`), and blocks disabling `hardcore_mode` or under-sizing multi-part/systems work to `S`.
   - **Required companions:** flags missing `reference_skills` or `self-grill`/`no-comments` on M/L code work (plus `architect` on multi-part hardcore L builds). If a required technique is absent from the live catalog, the decision is rejected.
   - **Unpinned references:** rejects a `candidate_seeds` quote that is not in the prompt and rejects size `S` when an outside repo or URL is offered as a reference. Otherwise it adds `prior-art` (plus `architect` on M/L), raises `self_grill` to include the plan, and records `locked_plan.seed_ledger` with a `seed_blind_prompt` for subagents that should propose alternatives independently. It never changes `deliverables`. Pinned references, bug fixes, and minimal-scope opt-outs are exempt.
   - **Bounded critic pass (`--critic-round 2`):** if `status` is `CRITIC_REQUIRED` (confidence `< 0.80` or specialized-signal mismatch) or `REJECTED`, run one fresh adversarial critic pass using `critic_prompt`, revise the JSON with `"critic_reviewed": true`, and re-verify with `--critic-round 2` until `APPROVED` (exit 0). Round-1 `critic_reviewed: true` without `--critic-round 2` is rejected.
   On `APPROVED`, use `locked_plan.read_targets` as the read list: primary route, companion techniques, then reference skills, with duplicates removed. Do not infer paths from `primary_mode` or technique names.
   In omp, pass each URI verbatim to `read`. Elsewhere, resolve `skill://<name>` to the selected skill's `SKILL.md`; resolve `skill://<name>/<path>` relative to that skill's root.

## Mid-flight re-route (Stage 4)

Routing is not a one-shot guess. Whenever real code inspection contradicts the initial route (diff grows past S, touches a sensitive path, hits 2 failed attempts sharing a premise, or reveals 2+ competing architectural shapes), run:
```bash
dmb autoroute reroute --root "<project-root>" --current-mode "<mode>" --current-size "<size>" --failed-attempts <n> --json
```
Apply the recommended escalation (`S -> M/L`, `M -> L`, `architect`, `arena`, `attack-the-premise`, `security-audit`, `self-grill`, `no-comments`) and log one row in the decision trail; add `sme-review` when domain rules are unverified.

**Done when** `dmb autoroute verify --strict --json` returns `APPROVED` (exit 0), every `locked_plan.read_targets` entry is loaded, and any mid-flight scope or premise shift triggers `reroute`.
