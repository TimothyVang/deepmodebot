# Reference library

Read when a task touches one of these areas and you need to know which reference file to open. Each entry names the files and when to read them. Read only the file the task touches, before designing or reviewing in that area. SKILL.md's gates and playbooks still govern.

**Stack and UI design** come from `skill://deep-stack` (stack picks and the decision rules behind them); its "With deepmodebot" section sets the split.
- Greenfield web, SaaS, or AI-app framework, backend, auth, payments, or deploy choice → `skill://deep-stack/references/stack.md`.
- Any other kind of app (CLI, desktop, mobile, agent, data/ML, security tooling), or "build the stack for me" → `skill://deep-stack/references/any-app-stack.md`, which writes a cited `STACK.md`.
- Designing a UI with an agent → `skill://deep-stack/references/design-workflow.md`; rebuilding to the standard of a named reference app → the Reference rebuild playbook.
- Recording UI proof with no `verify-<app>` skill → `skill://deep-stack/references/prove.md`.
- Your gates and playbooks still govern.

**Harnesses, protocols, and AI-native tooling** (using, configuring, or scripting omp, Claude Code, Codex, or Antigravity; MCP, ACP, A2A, WebMCP; skills, plugins, `AGENTS.md`, hooks, sandboxes, headless runs) → read `skill://agent-harnesses`, then only the file the task touches. Those files carry the cited, dated facts (paths, flags, tool names) and the traps for deepmodebot in each harness.

**LangChain ecosystem** (LangChain agents, LangGraph state and durable execution, Deep Agents skills/subagents, LangSmith evaluation and tracing) → `skill://agent-harnesses/references/langchain-ecosystem.md`.
For automatic tool or skill selection, use `references/techniques/tool-routing.md`; domain references support the selected playbook rather than replacing its intent.
**AI SDK selection** (which SDK fits the application, not a universal ranking) → `skill://agent-harnesses/references/ai-sdk-selection.md`.
For vague intent, quantitative milestones and independent two-of-three goal review, use `references/techniques/goal-review.md` before authoring or launching a loop.

**Agent collaboration and self-authoring** → `references/techniques/agent-collaboration.md` for actual native messages, recipient identity and bounded handoffs; `references/playbooks/self-authoring.md` for authored-skill proof and three-reviewer promotion.
**Visual E2E recording and replay** → `references/techniques/visual-e2e.md` for pinned scenarios, per-step screenshots, video samples and three independent image reviewers. Visual majority does not replace runtime acceptance.
**Editable workflow design** → `references/techniques/open-design-evidence.md` for portable SVG/Mermaid/HTML evidence and a real Penpot import/edit/export proof. Recorded workflow and proposed design remain separate.
**Primary research sources & university studies** (162 curated sources across 12 domains, 28 flagship university repositories, 35 live zero-key Blood adapters via `dmb research search` and `dmb research sources`, OpenAlex/ROR university lineage filters, peer-reviewed vs preprint tiers, retraction/clinical/OpenReview disconfirmation) → `references/research-sources.md` and `references/techniques/research.md`.

**Credentials and agent authentication** (sharing secrets and `.env` safely, password managers, logins and MFA for agents, credential brokers, protecting MCP servers and agent APIs, OAuth delegation, CI OIDC, secret scanning, leak response) → `skill://secrets-and-auth`. It holds the free-first picks, the rules, and the cited research, checked 2026-11-11.

**API engineering** (HTTP/REST/GraphQL/gRPC contracts, OpenAPI 3.1/3.2 and TypeSpec, RFC 9745/8594 versioning, RFC 9457 Problem Details, signed keyset cursors, 202 async jobs, multi-provider failover gateways, Standard Webhooks, outbound SSRF IP-pinning, scoped idempotency, OWASP API Top 10, Schemathesis/Pact/oasdiff testing, and unified SDK/CLI/MCP distribution) → read `skill://api-engineering`, then only the reference file the task touches (`contracts-versioning-and-errors.md`, `async-gateways-and-webhooks.md`, `security-idempotency-and-testing.md`, or `multi-surface-sdk-cli-mcp.md`).

**Rule approval** (which agent rule files and memory conventions the owner has approved, proposing a rule change, owner-only `deepmodebot rules` commands, the ledger and its gate) → `references/rule-approval.md`.

**Architecture: monorepos, ontology systems, databases, backend infrastructure** (repo layout, domain models, executable agent ontologies with RDF/SHACL, operational action gates, context budgets, and output validators, knowledge graphs, databases, queues, APIs, observability, IaC) → `skill://software-architecture` (ontology refs checked 2026-12-06; remaining refs checked 2026-11-11). Builds on `skill://domain-rules/references/backend-system-design.md`, `references/techniques/ontology-systems.md`, and the model-the-domain principle.

**Folder structure as agent context** (one folder one job, entry map, stage contracts, checks, note schemas, five workspace forms) → `references/techniques/folder-structure.md`, templates in `assets/structure/`, enforced by `dmb gate structure`.

**Agent-assisted language rewrites** (assessing a Rust migration, choosing incremental replacement versus an all-at-once port, or preserving behavior during a rewrite) → `references/rust-migration-case-studies.md`. Cited accounts from the GitHub Copilot runtime and Bun; reported outcomes are separate from transferable guidance.

**Agent tooling** (browser automation, agent sandboxes, coding-agent harnesses or multi-agent orchestrators, autoresearch loops) → read the cited landscape in `research/README.md` of a local checkout of `TimothyVang/automation-tools` before picking a tool. No checkout: shallow-clone read-only into gitignored `.scratch/refs/automation-tools` (reference-only exception to the no-nested-project-repos rule; private, skip if inaccessible, never commit from it). It is a 2026-11-11 snapshot tuned for omp + Orca on Windows, so recheck release dates and licenses of the tool you pick.

**Software factories** (choosing a backlog-to-PR runner, comparing agent fleets, or improving dispatch, holdouts, merge gates, and recovery) → `references/factory-landscape.md`. It maps 61 GitHub projects to concrete mechanisms, license caveats, and acceptance experiments. The Work a queue playbook still owns execution and merge policy.

**Engineering domain rules** come from `skill://domain-rules` (its `SKILL.md` lists sources). Read only the file the task touches, before designing or reviewing in that area:

- AI agent, agent harness, multi-agent system, MCP or WebMCP, or an agent instruction file (CLAUDE.md, AGENTS.md, a skill) → `skill://domain-rules/references/agent-engineering.md`. Audit agents against all seven of its laws.
- LLM fundamentals, RAG or retrieval, fine-tuning, inference cost or hardware, local models, or model choice → `skill://domain-rules/references/ai-concepts.md`.
- AWS, VPC, cloud connectivity failure, IAM, or cloud cost → `skill://domain-rules/references/aws-networking.md`. A "can't connect" bug starts with its four-step packet check and flow-log table.
- Backend code, API, database, cache, queue, scaling, resilience, observability, security, or language choice → `skill://domain-rules/references/backend-system-design.md`; a specific language's runtime, tooling, or traps → `skill://domain-rules/references/language-ecosystems.md`.
- Linux, shell tools, git, containers, Kubernetes, Terraform, CI/CD, deploy strategy, secrets, or a bug rooted in data structures, complexity, memory, floats, concurrency, or network protocols → `skill://domain-rules/references/devops-and-fundamentals.md`.
- Unfamiliar codebase, stuck on an error, slowness, memory, or race debugging, legacy code, PR or commit text, production incident, estimates, or pushing back on scope → `skill://domain-rules/references/engineering-practice.md`.

**Frontend UI/UX** (building, restyling, or reviewing UI; components; motion and animation; motion graphics or rendered video; color; accessibility; chat or agent UI) → before writing UI code, read `skill://frontend-ui` (always-apply rules, routing, section index), then the `skill://frontend-ui/references/playbook/` section it routes to. `skill://frontend-ui/references/patterns/` holds what the reference images and clips taught, as text: shipped-app layouts, popular pins, 193 animation techniques, the motion-graphics stack. These files are bundled, so they work anywhere deepmodebot is installed.

Frontend evidence and media live in the private `TimothyVang/frontend` (skip if inaccessible). When you need them, shallow-clone read-only to gitignored `.scratch/refs/frontend` (reference-only exception to the no-nested-project-repos rule) and never commit from it.


**Motion graphics & code-rendered video** (launch/promo films, Remotion, HyperFrames, Three.js 3D motion, baked `react-three-rapier` physics, `react-postprocessing`, `pixelfx` pixel VFX, `p5.brush` hand-painted cartoons, Blender MCP, `librosa` beat-synced edits) -> before coding any composition, read `skill://motion-graphics`, lock `STORYBOARD.md` (`dmb gate motion init`), and pass `dmb gate motion --fail-on-p1` plus 3-zoom visual QA (`dmb gate motion-diff` on remakes).

**Technical SEO, GEO/AEO, Schema.org & Agentic Web readiness** (auditing or shipping indexable HTML, Core Web Vitals, JSON-LD, `robots.txt` AI crawler rules, `sitemap.xml`, `/llms.txt`, and browser-agent-ready forms) -> `skill://seo-and-geo` (`dmb gate seo`).

**Office & document engineering** (creating, editing, extracting, or verifying `.xlsx` financial/formula spreadsheets, `.pptx` widescreen decks, `.docx` reports/redlines, and `.pdf` documents/forms) -> `skill://office-documents` (`dmb gate docs`).

**Deep learning, RL, neural networks & weight-space programming** (non-LLM neural architectures, reinforcement learning, world models, geometric/scientific ML, training optimization, and gradient-free `READ`/`FIX`/`WRITE` weight-space edits via `dmb dl wsp`) -> `skill://deep-learning`, then only the reference file the task touches (`weight-space-programming.md`, `reinforcement-learning.md`, `neural-architectures.md`, `training-optimization.md`, `papers-and-repos.md`).

**App automation relay:** for revision-checked `observe → act → wait` over native app interfaces, see `skill://app-automation-relay` (run `dmb relay --self-test` to exercise both Blood transports and `dmb relay --adapter-source` to inspect the adapter).

**Reverse API engineering:** to turn authorized browser traffic or a HAR into a typed API client, see `skill://reverse-api-engineer` (`dmb har sanitize` removes private values first).

**Cloud security and DevSecOps rules** come from `skill://cloud-devsecops` (cited reports in `TimothyVang/cloud-devsecops`, private — skip direct repo cloning if inaccessible; its `SKILL.md` lists them). They cover securing and wiring up a cloud, where `skill://domain-rules/references/aws-networking.md` covers how AWS networking works. Read the file the task touches before designing, reviewing, or changing cloud access, policy, or pipelines:

- AWS accounts, Organizations, SCP/RCP, IAM, GuardDuty or Security Hub, KMS, or CI access to AWS → `skill://cloud-devsecops/references/aws.md`.
- Azure subscriptions, management groups, Entra ID, RBAC, Azure Policy, Defender for Cloud, Key Vault, Private Endpoints, AKS, or CI access to Azure → `skill://cloud-devsecops/references/azure.md`.
- Google Cloud orgs or projects, IAM or service accounts, org policy, VPC Service Controls, Security Command Center, Binary Authorization, GKE, or CI access to GCP → `skill://cloud-devsecops/references/gcp.md`.
- A CI/CD pipeline's security stages, supply chain (SBOM, signing, SLSA provenance), scanners, policy as code, container or Kubernetes hardening, or GitHub Actions hardening → `skill://cloud-devsecops/references/devsecops-pipeline.md`.
- Docker, Compose, image builds, OCI runtimes, Podman, Testcontainers or devcontainers → `skill://cloud-devsecops/references/containers.md`.
- Kubernetes workload operations, Helm/Kustomize, cluster-local development or GitOps → `skill://cloud-devsecops/references/kubernetes.md`.
- Testing cloud or IaC code without a real account (Floci, LocalStack, moto, Azurite, Google emulators) → `skill://cloud-devsecops/references/local-emulators.md`. Run infra changes there first when the emulator covers the service.
- Choosing terminal, container, Kubernetes, Terraform, or code-review tooling → `skill://cloud-devsecops/references/devops-tools.md`.

**Verification and contributor sibling skills** bundled alongside deepmodebot:
- Creating a repo `verify-<app>` skill when repeated journeys justify one → `skill://create-verification-skill`.
- Auditing or updating an existing `verify-<app>` skill as features drift → `skill://maintain-verification-skill`.
- Creating a project-local formal verification skill (TLA+, proof assistant, SMT, or bounded code verifier) → `skill://create-formal-verification-skill`.
- Bringing formal models/harnesses back in sync after code changes without weakening properties → `skill://maintain-formal-verification-skill`.
- Checking a TLA+ state model and rendering shortest-counterexample Mermaid statecharts → `skill://statechart`.
- Picking unclaimed non-overlapping work in someone else's repo → `skill://contribute`.
- Publishing a newcomer `PROJECT_BRIEF.md`, task board, and overlap guardrails for contributors → `skill://project-brief`.
