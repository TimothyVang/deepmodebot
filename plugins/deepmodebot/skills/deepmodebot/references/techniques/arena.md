# arena

**Use when:** one attempt at a non-trivial artifact would lock in the wrong shape.

1. **Phases.** If you have `todo`, open one item per phase; otherwise list the phases in your report: Frame, Fan out, Cross-judge, Pick, Graft, Verify. Done when the six phases exist as `todo` items or a report list.
2. **Frame.** State the artifact. Derive a 3 to 6 criterion gradeable rubric (picker-only; candidates see only the task). Pick N runners, ≥2, mixing model families when available (default 3-seat lineup: `claude-fable-5-2-high`, `claude-opus-5-5-high-fast`, and `gemini-4-neon-xhigh`; fall back to the nearest valid slug of the same family while keeping ≥2 runners if a harness rejects a slug).
   Give each its own output location inside the project root (a git worktree under `.worktrees/` or its own folder under `.scratch/`, per SKILL.md "Contain the work"). Never shared files, never a temp dir outside the repo.
   Done when the rubric is written and each runner has its own existing output location.
3. **Fan out** in rate-limit-safe `task` waves (3-5 runners per wave by default; set a per-runner timeout and back off or rotate model families on HTTP 429s): start each brief with `Read <this installed skill>/worker.md before anything else.`, then task, grounding path, own output path; produce the artifact plus a short rationale naming alternatives considered and rejected. A dropout → proceed with N-1, note it.
   Done when every runner has returned an artifact and rationale, or is recorded as a dropout.
4. **Cross-judge.** One read-only judge from a different model family than yours, when one is available (`claude-opus-5-5-high-fast`, `gemini-4-neon-xhigh`, or `gpt-6.1-sol`; Fable counts as Claude for the vendor check); skip and say so otherwise. Never your own family.
   The judge also writes ONE discriminating test from the task spec alone, never from reading candidates, saved inside the project root (for example `.scratch/arena/test_judge.py`). Judge skipped → you write it from the spec before reading any candidate.
   Run `deepmodebot gate arena run --root R --base BASE_REF --candidates DIR_OR_REF... --test FILE` (or `arena_discriminate.py run`). It copies only that file into BASE and each candidate, runs it, and prints a pass/fail/error/timeout/no-tests matrix plus the ranking and the failing candidates.
   A generated test can be toxic, so it is validated, not trusted: exit non-zero means `test-passes-everywhere`, `test-fails-everywhere`, `test-errors-on-all`, `no-tests-executed`, `base-passes` (BASE must fail cleanly), or `test-edited-candidate-files`. The judge rewrites an invalid test once; still invalid → record that and judge by rubric alone.
   Done when the judge's verdict and a valid discriminating-test matrix are in hand, or the skip and any rubric-only fallback are recorded.
5. **Pick a base.** Read every candidate end to end. Passing the discriminating test is a precondition for base; the rubric still picks among the candidates that pass (no valid test → all candidates). Score per rubric criterion, not holistic feel; compare with the judge. Disagreement → bias or ambiguous rubric; read both rationales. Pick what a future maintainer extends most easily without breaking invariants; ties → cleaner boundary or smaller API.
   Done when every candidate has a score per criterion and one base is named.
6. **Graft.** Walk each loser once for 1 or 2 portable strengths; fold in by hand so one mental model holds (redesign-from-first-principles). Convergence = strong agreement, ship it. Wild divergence = under-specified frame: reframe and re-run, never average.
   Done when each loser is either grafted from (with its source named) or recorded as having nothing portable.
7. **Verify and clean up** per prove-it-works. A miss means the frame was wrong (re-run) or a graft was skipped (back to 6). Once the merged artifact is verified (or on abort), remove every losing runner's worktree (`git worktree remove <path>` + `git worktree prune`) and temporary `.scratch/` candidate folder.

**Output:** one artifact plus a synthesis note: base and why, judge verdict or skip, each graft with source, rejections and why, convergence/dropouts, verification result.

**Done when** the merged artifact passes its verification run, losing worktrees/candidate folders are removed, and the synthesis note covers every output item above.
