# Eval

Use when: measuring whether a variant (skill, prompt, rule) changes agent behavior. You own the experiment design: plan, blind, run, synthesize. Scale the design to the change: skip full evals for mechanical fixes and use only controls that can change the merge decision.

## Steps

1. **Frame and preregister:** freeze variants, tasks, deterministic checks, exclusion rule, and promote threshold before running. Pair the variant against an unmodified control arm on identical `(task, model)` cells; add a negative-control task when edits could over-trigger or bloat unrelated work; ablate multi-part edits (minimal subset or leave-one-out) so dead clauses do not ride along. Define deterministic behavioral checks first; write a 3-6 criterion judge rubric only for subjective dimensions, and hold both back from candidates.
   Done when variants, controls, deterministic checks, promote threshold, and rubric are frozen outside every candidate dir.
2. **Set up sanitized environments:** create one sanitized working dir per candidate with the variant installed under its harness skills dir (`.omp/skills/`, `.claude/skills/`, or `.agents/skills/`). Plant organic task context (project skeleton and natural skills). **NEVER DO:** run candidates as `task` children (they inherit this session's skills, rules, and cwd).
   Keep containment and blinding intact (`SKILL.md` Contain the work): isolate each candidate in a non-nested folder (via `extraWriteRoots` or a user-approved sandbox dir) or pass flags disabling upward context/skill discovery (`--no-context`/`--no-skills` where supported) so harnesses do not walk into `<root>/AGENTS.md`, skills, or `.git`.
   Done when each candidate dir has the variant installed, cannot inherit parent rules/skills, and a search finds zero Gates blocklist words in any path or file.
3. **Author organic prompts and pilot:** write what a user would type (goal, not meta). Pilot the baseline once to rule out ceiling or floor effects before scaling up.
   Done when the prompt has zero Gates blocklist words, zero chain-eliciting cues, and a baseline pilot confirms non-ceiling/non-floor signal.
4. **Run isolated candidates:** run N parallel candidates (`references/techniques/arena.md` step 3) as isolated headless processes (`omp -p`, `claude -p`, `codex exec`, or `agy -p`) with `cwd` set to each candidate's sanitized dir, identical prompt per `(task, model)` cell, and API-key env vars unset. Run `k >= 2` independent trials per cell when stochastic variance could flip the verdict (report spread or `pass^k`; mark gaps inside noise inconclusive). Capture output and transcript per process.
   Done when all candidate trials exit with outputs and transcripts saved.
5. **Grade deterministically first, then cross-judge:** run deterministic behavioral checks first; skip the judge when deterministic checks decide the outcome. Otherwise spawn one blinded judge via `task` on a different model family than the candidates (arena step 4) with sanitized labels and the rubric only.
   Done when deterministic pass/fail results are recorded and (if needed) the judge scores every label on every criterion with pairwise A/B order swap.
6. **Verify manipulation adherence and zero contamination:** read each candidate's saved transcript from its sanitized run dir only; **NEVER DO:** glob across unrelated user project transcripts. Confirm treatment opened the variant and control never read sibling variants, git history, or other runs. Grade chain-following from actual file reads plus output shape, never self-report. When dropouts or non-adherence occur, report intention-to-treat totals over all assigned runs before any per-protocol slice.
   Done when every run has its transcript-verified file-open list, contamination check, and intention-to-treat count.
7. **Read outputs and synthesize:** read every candidate output end to end and compare against the judge verdict (disagreement signals model bias or rubric ambiguity). For human-read prose or judgment, include blinded baseline-vs-variant pairs for direct operator review.
   Done when synthesis names judge disagreements (or none), includes blinded pairs where prose/judgment matters, and recommends promote, trim, or reject.

## Gates

Blinding non-negotiables; any breach invalidates the run:
- No `eval`, `test`, `judge`, `experiment`, `rubric`, `score`, `compare`, `benchmark`, `candidate`, or `arena` in any directory, file, or prompt a candidate sees.
- Prompt reads as an organic user request.
- No chain-eliciting cues: never ask candidates to list skills, principles, or files applied; ask for design notes generally.
- Directory and slug names are project-shaped, as a user would pick.
- Candidates are not told other candidates exist.
- The judge may know it is judging but sees outputs by sanitized label only, never model name.
- Two variants: one judge scores both sets in a single pass on one scale, blind to set origin. For pairwise judging, **MUST DO:** swap A/B order across two passes (count order flips as ties) to cancel position bias, and check whether winners are simply longer (verbosity bias).

## Evidence

- Preregistered variant, controls, deterministic checks, promote threshold, and subjective rubric (if used).
- Per-candidate notes: transcript-verified files opened, contamination audit, and intention-to-treat vs per-protocol counts.
- Deterministic pass rates (`pass^k` / spread) and blinded judge verdict (with order-swap tie count and verbosity check).
- Synthesis, judge disagreements, and blinded baseline-vs-variant pairs when prose/judgment matters.
- Recommendation: promote, trim, or reject.
