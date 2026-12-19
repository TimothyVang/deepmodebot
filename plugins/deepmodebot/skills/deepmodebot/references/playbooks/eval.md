# Eval

Use when: measuring whether a variant (skill, prompt, rule) changes agent behavior. You own the experiment design: plan, blind, run, synthesize.

## Steps

1. Frame and preregister: freeze the variants, tasks, deterministic checks, exclusion rule, and promote threshold before running. Pair the variant against an unmodified control arm on identical `(task, model)` cells; add a negative-control task when edits could over-trigger and leave-one-out ablation for multi-part edits. Write a 3 to 6 criterion rubric only for subjective dimensions the judge scores; hold checks and rubric back from candidates.
   Done when the variant, preregistered thresholds, deterministic checks, and rubric are written down outside every candidate dir.
2. Set up one sanitized working dir per candidate with the variant installed under its harness skills dir (`.omp/skills/`, `.claude/skills/`, or `.agents/skills/`). Plant the context an organic task would have (project skeleton, skills the candidate would naturally read). Never run candidates as `task` children: they inherit this session's skills, rules, and cwd.
   Keep containment and blinding intact (`SKILL.md` Contain the work): placing a candidate inside `<root>/.scratch/` lets harnesses walk upward into the parent repo's `AGENTS.md`, skills, and `.git`, so isolate each candidate in its own non-nested project folder (authorized via `extraWriteRoots` or a separate user-approved sandbox dir) or pass harness flags that disable upward context/skill discovery (`--no-context`/`--no-skills` where supported).
   Done when each candidate dir exists with the variant installed, cannot inherit parent rules/skills, and a search finds no Gates blocklist word in any path or file.
3. Author one organic prompt: what a user would type, goal not meta. Done when the prompt contains no Gates blocklist word and no chain-eliciting cue.
4. Run N candidates in parallel (the **arena** technique's step 3, Fan out, `references/techniques/arena.md`), each as an isolated headless process (`omp -p "<prompt>"`, `claude -p "<prompt>"`, `codex exec "<prompt>"`, or `agy -p "<prompt>"`) with `cwd` set to that candidate's sanitized dir, same prompt per `(task, model)` cell, and API-key env vars unset (`SKILL.md`). Run `k >= 2` independent trials per cell when stochastic variance could flip the verdict (report spread or `pass^k`, calling noise-band gaps inconclusive). Capture each process's output and session/transcript file.
   Done when every candidate process has exited and its output and session/transcript file are saved.
5. Grade deterministically first, then spawn one blinded judge via `task` on a different model family than the candidates (arena step 4, Cross-judge; skip the judge when deterministic checks decide the outcome). Judge gets outputs by sanitized label plus the subjective rubric only. For pairwise comparisons, swap A/B order across two passes (counting order flips as ties) to cancel position bias, and check whether winners are simply longer (verbosity bias).
   Done when deterministic checks are recorded and (if needed) the judge returns a counterbalanced verdict scoring every label on every rubric criterion.
6. Verify adherence and zero contamination from transcripts, not self-report: read each candidate's saved session transcript for its sanitized dir (never glob across unrelated workspaces), confirm treatment opened the variant and control never read sibling variants, git history, or other runs, and grade chain-following from actual reads plus output shape. Report intention-to-treat totals over all assigned runs before any per-protocol slice when dropouts or non-adherence occur.
   Done when each candidate has a list of files opened and contamination/adherence counts taken from its transcript.
7. Read every candidate output end to end yourself. Compare with the judge's verdict; disagreement means model bias or an ambiguous rubric. Synthesize.
   Done when the synthesis names each point where you and the judge disagree, or states there were none, and gives a promote or reject recommendation.

## Gates

Blinding non-negotiables; any breach invalidates the run:
- No `eval`, `test`, `judge`, `experiment`, `rubric`, `score`, `compare`, `benchmark`, `candidate`, or `arena` in any directory, file, or prompt a candidate sees.
- Prompt reads as an organic user request.
- No chain-eliciting cues: never ask candidates to list skills, principles, or files applied; ask for design notes generally.
- Directory and slug names are project-shaped, as a user would pick.
- Candidates are not told other candidates exist.
- The judge may know it is judging but sees outputs by sanitized label only, never model name.
- Two variants: one judge scores both sets in a single pass on one scale, blind to set origin; pairwise judging swaps A/B order across two passes (order flips count as ties) and checks verbosity bias.

## Evidence

- Variant under test and the rubric.
- Per-candidate notes, including files actually read (from transcripts).
- The judge's verdict.
- Your synthesis, including any judge disagreement.
- Recommendation: promote the variant or not.
