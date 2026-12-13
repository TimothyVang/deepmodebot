# Eval

Use when: measuring whether a variant (skill, prompt, rule) changes agent behavior. You own the experiment design: plan, blind, run, synthesize. Scale the design to the change: skip full evals for mechanical fixes, and use only controls that can change the merge decision.

## Steps

1. Frame and preregister: freeze variants, tasks, deterministic behavioral checks, exclusion rule, and promote threshold before running. Pair the variant against an unmodified control arm on identical `(task, model)` cells; add a negative-control task when over-triggering or bloat is plausible, and run leave-one-out ablation for multi-part edits. Write a 3 to 6 criterion rubric only for subjective dimensions deterministic checks cannot decide; hold checks and rubric back from candidates.
   Done when variants, cells, checks, rubric, exclusion rule, and promote threshold are frozen outside every candidate dir.
2. Set up one sanitized working dir per candidate with the variant installed under its harness skills dir (`.omp/skills/`, `.claude/skills/`, or `.agents/skills/`). Plant the context an organic task would have (project skeleton, skills the candidate would naturally read). Never run candidates as `task` children: they inherit this session's skills, rules, and cwd.
   Keep containment and blinding intact (`SKILL.md` Contain the work): placing a candidate inside `<root>/.scratch/` lets harnesses walk upward into the parent repo's `AGENTS.md`, skills, and `.git`, so isolate each candidate in its own non-nested project folder (authorized via `extraWriteRoots` or a separate user-approved sandbox dir) or pass harness flags that disable upward context/skill discovery (`--no-context`/`--no-skills` where supported).
   Done when each candidate dir exists with the variant installed, cannot inherit parent rules/skills, and a search finds no Gates blocklist word in any path or file.
3. Author one organic prompt: what a user would type, goal not meta. Pilot the baseline once to rule out ceiling or floor effects before scaling up. Done when the prompt contains no Gates blocklist word or chain-eliciting cue and baseline pilot confirms room to separate.
4. Run N parallel candidates (the **arena** technique's step 3, `references/techniques/arena.md`), each as an isolated headless process (`omp -p`, `claude -p`, `codex exec`, or `agy -p`) in its sanitized dir with the same prompt per `(task, model)` cell, varied `--model` where available, and API keys unset (`SKILL.md`). Run `k >= 2` trials per cell when variance could flip the verdict (report spread or `pass^k`; call noise-band gaps inconclusive). Save every output and transcript.
   Done when every candidate process has exited and its output and session/transcript file are saved.
5. Grade deterministically first, then spawn one blinded judge via `task` on a different model family than the candidates (arena step 4, Cross-judge); skip the judge when deterministic checks decide the outcome. Judge gets outputs by sanitized label plus the subjective rubric only, never a model name.
   Done when deterministic checks ran on every arm and any required judge verdict scores every label on every rubric criterion.
6. Verify manipulation adherence and zero contamination from transcripts, not self-report: read each candidate's saved session transcript for its sanitized dir, confirm treatment opened the variant and control never read sibling variants, git history, or other runs, and grade from real file reads plus code shape. Never read transcripts outside this experiment's candidates. Report intention-to-treat totals over all assigned runs before any per-protocol slice when dropouts or non-adherence occur.
   Done when each candidate has its transcript-verified file-open list and contamination check recorded.
7. Read every candidate output end to end yourself. Compare with the judge's verdict; disagreement means model bias or an ambiguous rubric. Include blinded baseline-vs-variant pairs when human-read prose or judgment matters. Synthesize.
   Done when the synthesis names each judge disagreement (or states none), includes any blinded prose pairs, and gives a promote, trim, or reject recommendation.

## Gates

Blinding non-negotiables; any breach invalidates the run:
- No `eval`, `test`, `judge`, `experiment`, `rubric`, `score`, `compare`, `benchmark`, `candidate`, or `arena` in any directory, file, or prompt a candidate sees.
- Prompt reads as an organic user request.
- No chain-eliciting cues: never ask candidates to list skills, principles, or files applied; ask for design notes generally.
- Directory and slug names are project-shaped, as a user would pick.
- Candidates are not told other candidates exist.
- The judge may know it is judging but sees outputs by sanitized label only, never model name.
- Two variants: one judge scores both sets in a single pass on one scale, blind to set origin. For pairwise judging, swap A/B order across two passes (count order flips as ties) to cancel position bias, and check whether winners are simply longer (verbosity bias).

## Evidence

- Variant under test, deterministic checks, and subjective rubric.
- Per-candidate notes, transcript-verified file reads, contamination audit, and intention-to-treat totals.
- Deterministic scores and judge verdict (if run), plus blinded baseline-vs-variant pairs when prose or judgment matters.
- Your synthesis, including any judge disagreement.
- Recommendation: promote, trim, or reject the variant.
