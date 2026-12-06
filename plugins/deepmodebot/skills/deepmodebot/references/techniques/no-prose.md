# no-prose

**Use when:** auditing unstructured agent-facing prose (`AGENTS.md`, `CLAUDE.md`, `.omp/RULES.md`, `.cursor/rules/**`, skills, architecture/spec docs), replacing enforceable prose rules with code/types/lints/tests, and pruning surviving text via blinded ablation ("no-prose", "prune agent instructions", "ablate rules"). Scope defaults to the repo root or caller-named paths.

1. **Inventory and classify.** List every unstructured agent-facing file in scope. For multi-file audits, record each file's byte size and total bytes before and after edits. Classify each individual claim (not just whole files) as:
   - *Restates code/types/scripts*: already truth in code or existing checks.
   - *Mechanically enforceable*: expressible as a type, typed API, lint, hook, or test.
   - *Irreducible judgment call*: cannot be checked mechanically.
   Done when every file in scope has a baseline byte count and every claim is classified.
2. **Enforce first, then delete dead prose.** Apply `references/principles/encode-lessons-in-structure.md` and `references/techniques/correct.md` before ablating any surviving prose:
   - Delete claims that restate code, types, package scripts, or rules an existing compiler/linter already enforces.
   - Convert remaining mechanically enforceable claims into types, typed APIs, lints whose error messages name the supported replacement, or behavioral tests. Prove each new check fails on a real violation, then delete the replaced prose completely; never leave duplicate prose beside the check.
   - Never delete an operational, runtime, or security guardrail based on an unverified sketch; keep risk/policy rules until real enforcing code exists and passes verification.
   - Shrink always-on root files (`AGENTS.md`, `CLAUDE.md`, `.omp/RULES.md`) to concise survivors checks cannot catch; move task-specific judgment calls into on-demand skills or path-scoped rules (`references/techniques/writing-for-agents.md`).
   - Stop here if zero prose survives, or if auditing one short file whose only survivors are concise unencodable guardrails (no ablation ceremony). If the caller asked for an audit only across multiple files, report pruned bytes and point to Step 3 for surviving prose.
   Done when every replaceable claim is either enforced in code and deleted from prose or explicitly retained as an unencodable guardrail.
3. **Run a blinded ablation eval on surviving prose.** Follow the Eval playbook (`references/playbooks/eval.md`) for isolation, blinding, and transcript checks:
   - Pick 1 to 2 representative real tasks from the repo, each with an objective rubric and automated stress/probe tests.
   - Pre-register the prune rule before running any arm (e.g., drop the larger text set unless its median beats the smaller set by at least 2 points with zero probe regressions).
   - Run 3 fresh isolated replicates per condition on clean commits differing only in the text under test: Condition A = full current instructions + skills; Condition B = domain-only instructions; Condition C = minimal root instructions only (zero skills, zero extra docs).
   - Audit every run's raw transcript for actual file opens and contamination: separate files actually opened from files merely listed in the system prompt, and flag any cross-condition read of git history, sibling branches, or other runs.
   - Grade blinded diffs and built artifacts only (strip branch names, SHAs, and agent notes). Score with automated probe tests plus an independent cross-vendor judge, swapping pairwise A/B order to cancel position bias.
   Done when all 3 conditions have completed replicates, transcripts are audited for opens and leaks, and blinded scores exist.
4. **Report, prune by the rule, and encode failures.**
   - Report the A/B/C scorecard with medians, replicate spreads, probe pass rates, and byte sizes before and after.
   - List every doc/skill never opened, every transcript leak or blinding defect, and every case where extra prose helped or hurt.
   - Delete every doc, rule, or skill that misses the pre-registered prune bar; never rationalize keeping text that failed ablation.
   - Encode every recurring failure mode observed across replicates as a test, type, or lint instead of adding new prose.
   Done when every failing prose artifact is deleted by the pre-registered rule and recurring failures are encoded or logged as follow-ups.

**Done when** every mechanically enforceable claim in scope is replaced by a verified check and deleted from prose, always-on root instruction files hold only concise survivors, and any remaining contested prose has either passed a pre-registered blinded ablation or been deleted.

**Output:** before/after byte table, replaced rules with their new enforcers, surviving guardrails, and (when Step 3 ran) the blinded A/B/C scorecard, never-opened list, contamination findings, and pruned files.
