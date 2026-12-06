# Eval

Use when: measuring whether a variant (skill, prompt, rule) changes agent behavior. You own the experiment design: plan, blind, run, synthesize. Scale design to the change: skip full evals for mechanical fixes, and use only controls that can change the merge decision.

## Steps

1. Frame and preregister: freeze variants, tasks, deterministic grading checks, exclusion rule, and promote threshold before running.
   Pair the variant against an unmodified control arm on identical `(task, model)` cells. Add a negative-control task when the edit could over-trigger or bloat unrelated work; for multi-part edits, run an ablation (minimal subset or leave-one-out) so dead clauses do not ride along.
   Write a 3 to 6 criterion rubric only for subjective dimensions deterministic checks cannot score; hold both checks and rubric back from candidates.
   Done when variants, tasks, deterministic checks, rubric, exclusion rule, and promote threshold are written outside every candidate dir.
2. Set up one sanitized working dir per candidate with the variant installed under its harness skills dir (`.omp/skills/`, `.claude/skills/`, or `.agents/skills/`). Plant the context an organic task would have (project skeleton, skills the candidate would naturally read). Never run candidates as `task` children: they inherit this session's skills, rules, and cwd.
   Keep containment and blinding intact (`SKILL.md` Contain the work): placing a candidate inside `<root>/.scratch/` lets harnesses walk upward into the parent repo's `AGENTS.md`, skills, and `.git`, so isolate each candidate in its own non-nested project folder (authorized via `extraWriteRoots` or a separate user-approved sandbox dir) or pass harness flags that disable upward context/skill discovery (`--no-context`/`--no-skills` where supported).
   Done when each candidate dir exists with the variant installed, cannot inherit parent rules/skills, and a search finds no Gates blocklist word in any path or file.
3. Author organic prompts: what a user would type, goal not meta, with no leakage of what is measured. Pilot the baseline once to rule out ceiling or floor effects before scaling up.
   Done when the prompt passes the Gates blocklist, has no chain-eliciting cue, and the baseline pilot confirms non-degenerate signal.
4. Run N candidates in parallel (the **arena** technique's step 3, Fan out, `references/techniques/arena.md`), each as an isolated headless process (`omp -p "<prompt>"`, `claude -p "<prompt>"`, `codex exec "<prompt>"`, or `agy -p "<prompt>"`) with `cwd` set to that candidate's sanitized dir, same prompt per `(task, model)` cell, different models where available (`--model`), and API-key env vars unset (`SKILL.md`).
   Run `k >= 2` independent trials per cell when stochastic variance could flip the verdict (report spread or `pass^k`, and call gaps inside noise inconclusive). Capture each process's output and session/transcript file.
   Done when every candidate process has exited and its output and session/transcript file are saved.
5. Grade deterministically first, then spawn one blinded judge via `task` on a different model family than the candidates when subjective judgment is needed (arena step 4, Cross-judge; skip the judge when deterministic checks decide the outcome).
   Judge gets outputs by sanitized label plus the subjective rubric only. For pairwise judging, swap A/B order across two passes (counting order flips as ties) to cancel position bias, and check whether winners are merely longer (verbosity bias).
   Done when deterministic checks have run and, if needed, the blinded judge returns scores for every label on every rubric criterion with pairwise swap results.
6. Verify manipulation adherence and zero contamination from transcripts, not self-report: read each candidate's saved session transcript (`omp -p`, `claude -p`, `codex exec`, or `agy -p` transcript for its sanitized dir).
   Confirm treatment opened the variant and control never read sibling variants, git history, or other runs; grade chain-following from actual reads plus output shape. Never glob across unrelated workspace transcripts.
   When dropouts or non-adherence occur, report intention-to-treat totals over all assigned runs before any per-protocol slice.
   Done when each candidate has an audited list of files opened from its transcript, contamination status, and intention-to-treat totals.
7. Read every candidate output end to end yourself. Compare with the judge's verdict; disagreement means model bias or an ambiguous rubric. When output quality is human-read prose or judgment, include blinded baseline-vs-variant pairs so the operator can judge directly. Synthesize.
   Done when the synthesis names each point where you and the judge disagree (or states none), includes blinded pairs when relevant, and gives a promote, trim, or reject recommendation.

## Gates

Blinding non-negotiables; any breach invalidates the run:
- No `eval`, `test`, `judge`, `experiment`, `rubric`, `score`, `compare`, `benchmark`, `candidate`, or `arena` in any directory, file, or prompt a candidate sees.
- Prompt reads as an organic user request.
- No chain-eliciting cues: never ask candidates to list skills, principles, or files applied; ask for design notes generally.
- Directory and slug names are project-shaped, as a user would pick.
- Candidates are not told other candidates exist.
- The judge may know it is judging but sees outputs by sanitized label only, never model name.
- Two variants: one judge scores both sets in a single pass on one scale, blind to set origin; pairwise comparisons swap A/B order across two passes (order flips = ties) and check verbosity bias.

## Evidence

- Variant under test, preregistered checks/threshold, and subjective rubric (if used).
- Per-candidate notes: files actually read (from transcripts), contamination check, spread/`pass^k`, and intention-to-treat totals.
- Deterministic check results and judge verdict (if run), plus blinded baseline-vs-variant pairs when prose/judgment matters.
- Your synthesis, including any judge disagreement.
- Recommendation: promote, trim, or reject the variant.
