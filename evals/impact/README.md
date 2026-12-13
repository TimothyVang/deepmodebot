# Paired impact benchmark

Use this to compare two pinned Deepmodebot skill snapshots with the same explicit omp model, runtime and per-attempt caps. It measures skill delivery on coding tasks, not a comparison of native binaries or a guarantee of speedup.

## Check the apparatus without model calls

Use Python 3.12+, Docker with a local Linux `node:24-slim` image and Git. The image tag is resolved to a local immutable ID at planning time; the verifier never pulls a replacement. From the repo root:

```sh
python -B evals/impact/run.py plan --id dry-one --controls
python -B evals/impact/run.py preflight --id dry-one
python -B evals/impact/run.py run --id dry-one --limit 2
python -B evals/impact/run.py report --id dry-one
```

`preflight` runs the original and reference for every scheduled task in separate offline containers without calling a model. It requires complete, unique, executed matching test identities, passing maintenance and failing repair on the original, and all checks passing on the reference. Timeouts, skipped or malformed checks, and inconsistent exit codes fail closed. Evidence, TAP output and elapsed times are retained under `.scratch/impact/<id>/preflight/`. Live `run` repeats this preflight before any agent call, including resumed or limited runs; a failed preflight dispatches nothing. `--controls` remains a diagnostic run, independent of this gate.

The original should fail and the reference should pass. Reporting a partial plan deliberately exits 1. `run` without a limit takes the remaining assignments; started attempts are never overwritten. A blocked verifier or model mismatch stops dispatch with exit 2. Interrupted attempts remain abandoned. Keep the `.scratch/impact/<id>/` directory. To capture a command separately use `dmb verify-control run --id <fresh-evidence-id> impact -- report --id dry-one`.

## Freeze and run a live comparison

The bundled 30 public tasks are controls. Six each cover repair, feature, code review, UI state and multi-step workflows. The model sees only the prompt and starter files. For an unseen evaluation supply a **private** `--corpus` in the same format and every development corpus with `--exclude`. Public control overlap is rejected for private agent runs. IDs, normalized prompts and oracle hashes detect exact reuse, not semantic duplication or pretraining exposure. Keep the corpus outside the candidate folders, never use it for tuning, and retire exposed tasks. Live omp workers are not OS-sandboxed; use a dedicated host, review outside-path flags, and never expose sensitive data. Only the independent Node verifier runs inside the restricted container.

```sh
python -B evals/impact/run.py plan --id trial-one --baseline <old-sha> --candidate <new-sha> --model <provider/model> --max-cost 1 --max-time 5m --corpus <holdout.json> --exclude <development.json>
python -B evals/impact/run.py run --id trial-one --allow-model-runs --limit 2
python -B evals/impact/run.py effort --id trial-one --attempt a001 --active-seconds 14 --review-seconds 45 --rework-seconds 9 --correction-turns 1 --interventions 1
python -B evals/impact/run.py report --id trial-one
```

Confirm subscription access and the total allowance first. A full live run dispatches 180 attempts: 30 tasks × 3 repetitions × 2 arms. `--max-cost` is a per-process accounting cap, not an invoice guarantee. The seed determines shuffled pairs and order within each pair. Distinct task IDs and uniquely named top-level literal `test('name', ...)` cases are required. Name at least one maintenance test with the suffix ` preserves existing behavior` and one independent repair test with the suffix ` meets requested behavior`; all maintenance tests must pass and at least one repair test must fail on the original. Hidden checks import the candidate's files from `../`.

## Read the results

The denominator is all assigned attempts, including errors, contamination, missing results and abandoned work. The report gives first-trial success and success in all three runs. The paired interval resamples tasks, not individual repeats. Missing pairs, abandoned attempts or model drift suppress the comparison. A 30-task pilot is not a rare-failure estimate. Control results are never model performance.

`elapsed_seconds` is the experiment span including gaps. `worker_seconds` sums timed attempts including preparation and verification. Retry and denial counts use explicit events, not an inference from similar text. Report nonoverlapping human time for active intervention, review and rework once per started attempt. Record genuine zeroes; do not invent data for unknown intervals. Operator throughput remains null until every assignment has a record and total operator time is positive. Estimates based on accounting events are not provider bills. Stored hashes detect drift; they are not signatures against an operator rewriting every record.
