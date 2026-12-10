# no-prose

**Use when:** auditing unstructured agent-facing prose (`AGENTS.md`, `CLAUDE.md`, `.omp/`, `.agents/`, `.claude/rules/`, skills, or architecture/spec docs), pruning instruction bloat, or turning prose rules into executable checks. Scope defaults to repo root or caller-named paths.

## 1. Inventory and classify

- **MUST DO:** List every unstructured agent-facing file in scope and record each file's byte size plus total bytes before edits (for multi-file audits).
- **MUST DO:** Classify each individual claim, not whole files, into one of three buckets:
  1. **Restates truth:** repeats code, types, scripts, or an active lint/compiler/gate check.
  2. **Mechanically enforceable:** expressible as a type, typed API, lint/gate (`dmb gate slop`, `dmb check`), or test.
  3. **Irreducible judgment call:** requires contextual trade-offs no deterministic check can capture.
- **Done when** every claim in scope is classified and baseline byte counts are recorded.

## 2. Enforce first and delete dead prose

Apply `references/principles/encode-lessons-in-structure.md` and `references/techniques/correct.md` before ablating any surviving text.

- **MUST DO:** Delete every claim in bucket 1 (restated code, types, scripts, or active checks).
- **MUST DO:** Convert bucket 2 claims into types, typed APIs, lints whose error names the replacement, or tests; verify each check fails on a real violation, then delete the replaced prose completely.
- **NEVER DO:** Leave duplicate prose beside an active check, or delete an operational, runtime, or security guardrail based on a speculative sketch for uninspected code (keep guardrails until real enforcing code passes verification).
- **MUST DO:** Shrink always-on root files (`AGENTS.md`, `CLAUDE.md`, `.omp/RULES.md`) to concise unencodable survivors; move task-specific judgment into on-demand skills or path-scoped rules (`references/techniques/writing-for-agents.md`).
- **Early stop:** If zero prose survives Step 2, or a single short file leaves only concise unencodable operational/policy guardrails, stop here and reply concisely without ablation ceremony. If the caller requested audit-only across multiple docs, end with a one-line pointer to Step 3 for survivors.
- **Done when** all bucket 1 prose is deleted, every bucket 2 check is verified failing on a real violation before deleting its prose, and post-Step-2 byte counts are recorded.

## 3. Run blinded ablation on surviving prose

Follow `references/playbooks/eval.md` for blinding, containment, and cross-vendor grading whenever surviving prose remains.

- **MUST DO:** Pick 1-2 representative real repo tasks with objective rubrics and automated stress/probe tests, and pre-register the prune rule before running (e.g., drop larger text unless its median beats the smaller arm by >= 2 points with zero probe regressions).
- **MUST DO:** Run 3 fresh isolated replicates per arm on clean commits differing only in the tested text:
  - **Arm A (Full):** current instructions and skills.
  - **Arm B (Domain-only):** domain rules only.
  - **Arm C (Minimal root):** minimal root instructions, zero skills, zero extra docs.
- **MUST DO:** Audit every raw transcript for actual file opens versus system-prompt presence, and flag any leak (git history, sibling branches, other runs).
- **MUST DO:** Grade blinded diffs and built artifacts only (strip branch names, SHAs, agent notes) using automated probes plus a cross-vendor judge with A/B order swap.
- **Done when** all arms finish with transcript leak audits, probe pass rates, and blinded judge verdicts.

## 4. Report, prune by the rule, and encode failures

- **MUST DO:** Report the Arm A/B/C scorecard: medians, replicate spreads, probe pass rates, and before/after byte sizes, plus unopened docs/skills, transcript leaks, and cases where extra text helped or hurt.
- **MUST DO:** Delete every doc, rule, or skill that misses the pre-registered prune bar; **NEVER DO:** rationalize keeping prose that failed the bar.
- **MUST DO:** Convert every recurring failure mode observed across replicates into a type, lint, or test rather than adding new prose.
- **Done when** every failing prose artifact is deleted, recurring replicate failures are encoded structurally, and final byte totals are verified.
