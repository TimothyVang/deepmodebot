# no-prose

**Use when:** auditing unstructured agent-facing prose (`AGENTS.md`, `CLAUDE.md`, `.omp/RULES.md`, `.agents/`, `.claude/`, skills, architecture or spec docs) to replace enforceable rules with executable code, types, lints, or tests and prune surviving prose by blinded ablation.

Scope defaults to the repository root, or the directories and files named by the caller.

## 1. Inventory and classify

- `MUST DO:` List every unstructured agent-facing file in scope and record each file's byte size and total bytes before and after edits when auditing multiple files.
- `MUST DO:` Classify each individual claim (not just whole files) into one of three buckets: (a) restates existing code, types, scripts, or checks, (b) mechanically enforceable, or (c) irreducible judgment call.

## 2. Enforce first and delete dead prose

Apply `encode-lessons-in-structure` (`references/principles/encode-lessons-in-structure.md`) before ablating surviving prose.

1. `MUST DO:` Delete every claim that restates code, types, scripts, or rules an existing compiler, linter, or test already enforces.
2. `MUST DO:` Convert remaining mechanically enforceable claims in scope into types, typed APIs, lints whose error message names the replacement, or tests; verify each new check fails on a real violation, then delete the replaced prose completely. `NEVER DO:` leave duplicate prose beside an active check.
3. `NEVER DO:` Delete an operational, runtime, or security guardrail based on a speculative sketch for uninspected code; keep operational and policy guardrails until real enforcing code exists and passes verification.
4. `MUST DO:` Shrink always-on root files (`AGENTS.md`, `CLAUDE.md`, `.omp/RULES.md`) to concise unencodable survivors; move task-specific judgment calls into on-demand skills or path-scoped rules.

If zero prose survives Step 2 — or a single short file retains only concise unencodable operational guardrails — stop here and reply concisely without ablation ceremony. If auditing multiple files without running ablation yet, close with a one-line pointer to Step 3 for the surviving prose.

## 3. Run a blinded ablation eval on surviving prose

Follow the Eval playbook (`references/playbooks/eval.md`) for blinding, isolation, and grading hygiene whenever surviving prose remains to justify.

1. `MUST DO:` Pick 1–2 representative real repository tasks, each with an objective rubric and automated stress or probe tests.
2. `MUST DO:` Pre-register the prune rule before running any arm (e.g., drop the larger text set unless its median beats the smaller set by `>= 2` points with zero probe regressions).
3. `MUST DO:` Run 3 fresh isolated replicates per condition on clean commits differing only in the text under test:
   - **Condition A:** full current instructions and skills.
   - **Condition B:** domain-only instructions.
   - **Condition C:** minimal root instructions only (zero skills, zero extra docs).
4. `MUST DO:` Audit every run's raw transcript for actual file opens vs system-prompt presence, and flag any cross-condition read of git history, sibling branches, or other runs.
5. `MUST DO:` Grade blinded diffs and built artifacts only (strip branch names, commit SHAs, and agent notes) using automated probe tests plus a separate cross-vendor judge with counterbalanced A/B order.

## 4. Report, prune by the rule, and encode failures

1. Report the A/B/C scorecard: medians, replicate spreads, probe pass rates, and byte sizes before and after.
2. List every doc/skill never opened, every transcript/artifact leak or blinding defect, and every case where extra text helped or hurt.
3. `MUST DO:` Delete every doc, rule, or skill failing the pre-registered prune rule. `NEVER DO:` rationalize keeping prose that missed the bar.
4. `MUST DO:` Convert every recurring failure mode across replicates into a test, type, or lint instead of adding new prose.

**Done when** every mechanically enforceable claim in scope is encoded in verified code/checks with duplicate prose deleted, byte totals are recorded, and any surviving prose either stops at unencodable operational guardrails or passes its pre-registered blinded ablation.
