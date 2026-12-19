# no-prose

**Use when:** user asks to audit unstructured agent-facing prose, replace enforceable instruction rules with code/types/lints/tests, or prune `AGENTS.md`, `CLAUDE.md`, rules, and skills via blinded ablation.

Scope defaults to the repository root, or to the directories and files the caller names.

## Steps

1. **Inventory and classify.** List every unstructured agent-facing file in scope (`AGENTS.md`, `CLAUDE.md`, `.omp/RULES.md`, `.agents/skills/**`, `.claude/skills/**`, `.omp/skills/**`, architecture/spec docs). For multi-file audits, record each file's byte size and total bytes before and after edits. Classify each individual claim—not just whole files—into: restates code/types, mechanically enforceable, or irreducible judgment call.
   - Done when every file and claim in scope is inventoried with byte counts.
2. **Enforce first and delete dead prose.** Apply `references/principles/encode-lessons-in-structure.md` before ablating any prose:
   - MUST DO: delete claims that restate code, types, package scripts, or rules an existing linter or compiler already enforces.
   - MUST DO: convert mechanically enforceable claims in scope into types, typed APIs, lints whose error messages name the replacement, or tests; verify each new check fails on a real violation, then delete the replaced prose completely (NEVER leave duplicate prose beside the check).
   - NEVER DO: delete an operational, runtime, or security rule based on a speculative sketch for uninspected code; keep operational, risk, and policy guardrails until real enforcing code exists and passes verification.
   - MUST DO: shrink always-on root files (`AGENTS.md`, `CLAUDE.md`) to concise survivors checks cannot catch; keep task-specific judgment calls in on-demand skills or path-scoped rules.
   - Stop here and reply concisely if zero prose survives Step 2, or if a single short file contains only unencodable operational/policy guardrails. If the caller only asked for an audit, close with a brief pointer to Step 3 instead of padding with an unrun plan.
   - Done when all enforceable claims are encoded and verified failing on real violations, and dead prose is deleted.
3. **Run a blinded ablation eval on surviving prose.** Follow `references/playbooks/eval.md` whenever surviving prose remains to justify:
   - Pick 1-2 representative real tasks from the repo, each with an objective rubric and automated probe tests.
   - Pre-register the prune rule before running any arm (e.g., drop the larger text set unless its median beats the smaller set by >=2 points with zero probe regressions).
   - Run 3 fresh isolated replicates per condition on clean commits differing only in the text under test: Condition A (full current instructions + skills), Condition B (domain-only instructions), Condition C (minimal root instructions, zero skills/extra docs).
   - Audit every raw transcript for actual file opens vs system-prompt presence, and flag cross-condition leaks (git history, sibling branches, other runs).
   - Grade blinded diffs and built artifacts only (strip branch names, commit SHAs, and agent notes) using automated probes plus a cross-vendor judge with counterbalanced A/B order.
   - Done when all 3 conditions have audited transcripts and blinded scorecards.
4. **Report, prune by the rule, and encode failures.**
   - Report the scorecard across Conditions A, B, and C (medians, replicate spreads, probe pass rates, before/after byte sizes), list unopened docs/skills and any leaks, and note where extra text helped or hurt.
   - MUST DO: delete every doc, rule, or skill that fails the pre-registered prune rule; NEVER rationalize keeping prose that missed the bar.
   - MUST DO: convert recurring failure modes observed across replicates into tests, types, or lints rather than adding new prose.
   - Done when failing prose is deleted and recurring failures are encoded as checks.

## Gates

- NEVER delete operational, runtime, or security guardrails without verified enforcing code in place.
- NEVER leave duplicate prose beside a newly added type, lint, or test check.
- NEVER keep surviving prose that fails the pre-registered blinded ablation rule.

## Provenance

- Adapted from MIT-licensed upstream workflow patterns attributed in `NOTICE.md` (synced 2026-12-17).

**Output:** before/after byte table, encoded checks with verified violation failures, blinded ablation scorecard (when Step 3 ran), pruned files, and recurring failures converted to checks.

**Done when** dead and failing prose is deleted, enforceable rules live in code/checks, and surviving prose is either an irreducible operational guardrail or justified by blinded ablation.
