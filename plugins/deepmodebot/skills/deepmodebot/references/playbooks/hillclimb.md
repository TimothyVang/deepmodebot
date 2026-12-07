# Hillclimb

Use when: sustained, iterative improvement of one measurable thing against a target (a one-off fix is `references/playbooks/bug-fix.md` or `references/playbooks/perf-issue.md`). You own the metric and the experiment's integrity: supervise and review, delegate the attempts.

Core discipline: one change, one measurement, keep or revert. Never stack untested changes; never claim a win from code inspection (`references/principles/prove-it-works.md`).

## Steps
1. Ground workload and architecture with the **how** technique (`references/techniques/how.md`): name the workload dimensions that move the result (data size, history, state, concurrency) and pick a case that reproduces the user's complaint.
   Done when the dimensions are listed and the chosen case is named.
   - **Compute the hardware/algorithmic roofline ceiling first:** for throughput/latency hillclimbs (LLM decode/prefill `tok/s`, `TTFT`, GPU kernels, DB/IO scans), measure real device copy bandwidth and compute throughput on the machine (never spec-sheet peaks) and calculate the theoretical ceiling (`measured_bandwidth / bytes_per_step` when memory-bound; `measured_flops / flops_per_step` when compute-bound). Log baseline and every iteration as `% of ceiling` so you switch from kernel/scheduling tuning to byte/op reduction (quantization, speculative decoding, caching) once near the roofline.
2. Fix one metric, the better direction, and a checkable stop predicate pairing a target with a minimum attempt count (e.g. "≥50% better than baseline and ≥10 iterations"). Use the user's numbers, else pick them yourself and log why.
   Done when the metric, direction, and predicate are written down; they become the first rows of the decision log (step 6).
3. Build the harness (`references/principles/build-the-lever.md`): run contrasting realistic workloads; confirm the target case shows the symptom and easier cases separate. Can't distinguish → revise workload or metric.
   Done when harness output shows the target case's metric separated from the easier cases beyond noise.
4. Vet the harness with the **benchmark-checklist** technique (`references/techniques/benchmark-checklist.md`); make it print its error count and a work-done count. Freeze it: one repeatable command, median of N samples to clear noise.
   Done when the frozen command passes configured checks with error count 0, a nonzero work-done count, and a median.
5. Record the baseline metric and a green run of the regression gate before any change. Done when both are written down with the commands that produced them; they go into `decisions.tsv` once step 6 creates it.
6. Keep the decision log per the **show-me-your-work** technique (`references/techniques/show-me-your-work.md`): its gitignored `decisions.tsv` with header `ts\tphase\tdecision\twhy\tevidence\tresult`, plus metric columns after `result` (`before\tafter\tdelta\ttests`).
   One row per attempt: `decision` = hypothesis and change, `result` = kept/reverted. Read it before each attempt.
   Done when the file exists with that header and `git check-ignore` reports it ignored.
7. Ground each hypothesis in a specific mechanism from step 1 ("defer X off boot path because it blocks first paint"), not "try memoizing something". Perf metric → order by the mantras in `references/playbooks/perf-issue.md` step 2 (order only, not its stop rule).
   Done when each queued hypothesis names its mechanism.
8. Loop, one hypothesis per iteration:
   - Delegate the change to a default `task` agent with tight scope; review the diff rather than typing it (`references/principles/guard-the-context-window.md`). Independent live hypotheses may fan out in parallel, each with exclusive file ownership (`references/principles/separate-before-serializing-shared-state.md`).
   - Measure before/after with the frozen harness; run the regression gate.
   - Keep only if the metric moves past noise and the gate stays green; else revert fully.
   - Kept → keep a patch per kept change (diff ready); commit each kept change, only changed files (`git add <files>`, never `-A`). Log the row either way.
   - Unattended run → borrow only the wake mechanism from **Run a goal** (`references/playbooks/run-a-goal.md`), not its stop rule.
   - Done when the stop predicate is met (see Gates), with one `decisions.tsv` row per attempt.
9. On a plateau (several rejects in a row): pivot category, combine near-misses, re-read the source, or try something more radical.
   Done when the next logged attempt comes from a different category or approach than the rejected run.
10. Deliver per SKILL.md's delivery-target rule: for local review or a repo with no remote, keep the verified kept commits on a non-default working branch (or leave a single S/M win uncommitted when requested) without pushing or committing directly to the default branch. For publication, stack the kept commits in landing order, run **Opening a PR** (`references/playbooks/opening-a-pr.md`), and land them through `references/playbooks/shipping.md` on a panel pass.
    Done when the requested delivery target holds (verified local branch/tree or every kept commit merged).

## Gates
- No reproducing case → fix the repro, don't hillclimb.
- Harness frozen after vetting: no edits mid-run.
- Anti-reward-hacking (Goodhart / CoastRunners gate, `references/principles/no-reward-hacking.md`): lock gate scripts, reference hashes, and positive similarity floors via `dmb gate reward lock-contract` before iterating; immediately revert any metric gain achieved by relaxing thresholds (`--min-iou 0`), skipping reference checks, or substituting procedural primitives for real outputs.
- Held-out rubric check: when using an agent-authored evaluation rubric or scorer, validate it against held-out cases before hillclimbing so the loop cannot overfit ("benchmax") to one tuning example (`https://www.youtube.com/watch?v=6TjFjHPjVH0`, 16:36).
- Print-mode `/autoresearch` caveat: observed on `omp 18.22.2`, invoking `/autoresearch` in `-p` print mode creates a branch and exits 0 before running a turn; for headless or scripted experiment loops, drive this Hillclimb playbook directly instead of assuming `/autoresearch` executes in print mode.
- Every iteration ends in a check before the next begins (`references/principles/sequence-verifiable-units.md`).
- Harness hillclimbs (prompts, skills, hooks, gates, loop) also run **sim** (`references/techniques/sim.md`): read the Self-Improvement Memory before each hypothesis, `propose` it with predicted fixes before measuring, and `record` the kept change's measured outcome, misses included. Reverted candidates use `record --no-accepted`.
- A "might help" tweak is never kept. Correctness and simplicity outrank the number: revert a win that breaks behavior; keep a simplification that holds the number (`references/principles/laziness-protocol.md`).
- Stop only when the predicate is met, or remaining ideas are marginal and not worth their cost. Never relax the predicate; never quit while cheap untried hypotheses remain. Stuck → surface it, don't spin.

## Evidence
- Metric and target; baseline → final with % delta.
- Iterations run (kept vs reverted); each accepted fix on one line.
- `decisions.tsv` path; the best next idea if pushed further.
