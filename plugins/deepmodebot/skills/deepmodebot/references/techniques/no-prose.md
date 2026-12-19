# no-prose

**Use when:** auditing unstructured agent-facing prose (`AGENTS.md`, `CLAUDE.md`, `.omp/RULES.md`, `.agents/skills/**`, architecture/spec docs) to replace enforceable rules with code, types, lints, or tests and prune surviving text via blinded ablation.

## 1. Inventory and classify

- MUST DO: List every unstructured agent-facing file in scope (default: repo root, or caller-named paths) and record each file's byte size and total bytes before and after multi-file audits.
- MUST DO: Classify each individual claim—not just whole files—into (a) restates code/types/scripts, (b) mechanically enforceable, or (c) irreducible judgment call.

## 2. Enforce first and delete dead prose

Apply `references/principles/encode-lessons-in-structure.md` before ablating any surviving text.

- MUST DO: Delete claims that restate code, types, package scripts, or rules an existing compiler or linter already enforces.
- MUST DO: Convert mechanically enforceable claims into types, typed APIs, lints whose errors name the replacement, or tests; verify each new check fails on a real violation, then delete the replaced prose completely.
- NEVER DO: Leave duplicate prose beside an enforcing check, or delete an operational, runtime, or security guardrail based on a speculative sketch for uninspected code (keep guardrails until real enforcing code exists and passes verification).
- MUST DO: Shrink always-on root files (`AGENTS.md`, `CLAUDE.md`) to concise unencodable survivors; move task-specific judgment calls into on-demand skills or path-scoped rules.
- MUST DO: Stop after Step 2 without ablation ceremony if zero prose survives or if a single short file retains only concise operational/policy guardrails.

## 3. Run a blinded ablation eval on surviving prose

Follow `references/playbooks/eval.md` for blinding and grading hygiene whenever surviving prose remains to justify.

- MUST DO: Pick 1-2 representative real tasks from the repo with an objective rubric and automated probe/stress tests, and pre-register the prune rule before running any arm (e.g., drop the larger text set unless its median beats the smaller set by >= 2 points with zero probe regressions).
- MUST DO: Run 3 fresh isolated replicates per condition on clean commits differing only in the text under test: Condition A (full instructions + skills), Condition B (domain-only instructions), Condition C (minimal root instructions, zero skills/extra docs).
- MUST DO: Audit every run's raw transcript to distinguish files actually opened from system-prompt listings, and flag any cross-condition read of git history, sibling branches, or other runs.
- MUST DO: Grade blinded diffs and built artifacts only (strip branch names, commit SHAs, agent notes) using automated probes plus a cross-vendor judge with A/B order counterbalancing.

## 4. Report, prune by rule, and encode failures

- MUST DO: Report the A/B/C scorecard with medians, replicate spreads, probe pass rates, and before/after byte sizes; list every unopened doc/skill, blinding defect, and case where extra text helped or hurt.
- MUST DO: Delete every doc, rule, or skill that misses the pre-registered prune bar; NEVER DO: rationalize keeping prose that failed ablation.
- MUST DO: Convert recurring failure modes observed across replicates into a test, type, or lint instead of adding new prose.

**Done when** enforceable claims are backed by verified failing-then-passing checks with replaced prose deleted, and surviving prose either passed pre-registered blinded ablation or was pruned.
