# Paired impact benchmark

Use this to compare two pinned Deepmodebot skill snapshots with the same explicit omp model, runtime and per-attempt caps. It measures skill delivery on coding tasks, not a comparison of native binaries or a guarantee of speedup.

## Check the apparatus without model calls

Use the `dmb` CLI, Docker with a local Linux `node:24-slim` image and Git. The image tag is resolved to a local immutable ID at planning time; the verifier never pulls a replacement. From the repo root:

```sh
dmb verify-control run --id dry-one-plan impact -- plan --id dry-one --controls
dmb verify-control run --id dry-one-preflight impact -- preflight --id dry-one
dmb verify-control run --id dry-one-run impact -- run --id dry-one --limit 2
dmb verify-control run --id dry-one-report impact -- report --id dry-one
```

`preflight` runs the original and reference for every scheduled task in separate offline containers without calling a model. It requires complete, unique, executed matching test identities, passing maintenance and failing repair on the original, and all checks passing on the reference. Timeouts, skipped or malformed checks, and inconsistent exit codes fail closed. Evidence, TAP output and elapsed times are retained under `.scratch/impact/<id>/preflight/`. Live `run` repeats this preflight before any agent call, including resumed or limited runs; a failed preflight dispatches nothing. `--controls` remains a diagnostic run, independent of this gate.

The original should fail and the reference should pass. Reporting a partial plan deliberately exits 1. `run` without a limit takes the remaining assignments; started attempts are never overwritten. A blocked verifier or model mismatch stops dispatch with exit 2. Interrupted attempts remain abandoned. Keep the `.scratch/impact/<id>/` directory. To capture a command separately use `dmb verify-control run --id <fresh-evidence-id> impact -- report --id dry-one`.

Run `go test ./internal/dmb -run Impact` for the evaluation suite. For the live Docker checks, have a local `node:24-slim` image ready, set `DMB_IMPACT_DOCKER=1` and `DMB_SCHEDULER_BIN` to the absolute path of a built `dmb`, and run `go test ./internal/dmb -run Impact -timeout 10m`. The scheduler test launches two real control jobs.

## Freeze and run a live comparison

The bundled 30 public tasks are controls. Six each cover repair, feature, code review, UI state and multi-step workflows. The model sees only the prompt and starter files. For an unseen evaluation supply a **private** `--corpus` in the same format and every development corpus with `--exclude`. Public control overlap is rejected for private agent runs. IDs, normalized prompts and oracle hashes detect exact reuse, not semantic duplication or pretraining exposure. Keep the corpus outside the candidate folders, never use it for tuning, and retire exposed tasks. Live omp workers are not OS-sandboxed; use a dedicated host, review outside-path flags, and never expose sensitive data. Only the independent Node verifier runs inside the restricted container.

```sh
dmb verify-control run --id trial-one-plan impact -- plan --id trial-one --baseline <old-sha> --candidate <new-sha> --model <provider/model> --max-cost 1 --max-time 5m --corpus <holdout.json> --exclude <development.json>
dmb verify-control run --id trial-one-run impact -- run --id trial-one --allow-model-runs --limit 2
dmb verify-control run --id trial-one-effort impact -- effort --id trial-one --attempt a001 --active-seconds 14 --review-seconds 45 --rework-seconds 9 --correction-turns 1 --interventions 1
dmb verify-control run --id trial-one-report impact -- report --id trial-one
```

Confirm subscription access and the total allowance first. A full live run dispatches 180 attempts: 30 tasks × 3 repetitions × 2 arms. `--max-cost` is a per-process accounting cap, not an invoice guarantee. The seed determines shuffled pairs and order within each pair. Distinct task IDs and uniquely named top-level literal `test('name', ...)` cases are required. Name at least one maintenance test with the suffix ` preserves existing behavior` and one independent repair test with the suffix ` meets requested behavior`; all maintenance tests must pass and at least one repair test must fail on the original. Hidden checks import the candidate's files from `../`.

## Run a private campaign

Run each command below with `dmb verify-control run --id <fresh-id> impact -- <command>`. The outer ID identifies the evidence directory for that invocation. Use an explicitly authorized subscription, private input and a dedicated worker host. Nothing runs on a schedule unless you start it.

```sh
campaign --id trial --baseline <sha> --candidate <sha> --model <provider/model> --max-cost 1 --max-time 5m --cycles 2 --interval 3600 --pool <private-inbox> --history <private.db> --exclude <development.json> --plan-only
strategy rank --run trial-c1-m0 --arm baseline --lane review
strategy dispatch --campaign trial --allow-model <provider/model> --lane review --repo <path> --id review-one --prompt 'Review the change' --dry-run
dashboard --id trial-c1-m0 --port 8768
```

Repeat `--model` to compare models on the same tasks. Each cycle permanently reserves 30 new cases from JSON arrays in the inbox. Keep one history DB outside the inbox; it contains private material. Keep the hidden `.lease-history` markers in the pool and beside its files. They pin the database path, identity and committed lease prefix. Restoring an older database alone fails closed. Preserve these files together: restoring or deleting both database and markers destroys local exposure evidence. Reservations survive crashes and **plan-only consumes them too**.

For a real comparison use a fresh ID and replace `--plan-only` with `--allow-model-runs` (180 attempts per model per cycle). A plan is not dispatch authority. Dispatch also requires an explicit model allowlist and either a dry run or live authorization. It selects the most reliable eligible model on the requested lane of the latest matched cycle. It checks each cycle's records again and uses isolated pinned skills for a guarded Studio worktree turn.

The candidate must gain at least five percentage points without a lane loss. Each paired task gets one vote in an exact one-sided sign test, with 0.05 divided across planned cycles and models. Every comparison must pass. For retirement use the same SHA for both arms and `--retire-skill <optional-name>`. The candidate omits that skill; retirement requires significant mean relative token savings of at least 5% and every attempt passing in both arms. Only that campaign's active set changes; the installation is untouched. No controls, missing outcomes, malformed test runs, or model errors confer promotion. Do not restart campaigns to search for a favorable seed.

## Compare and route across experiments

Dispatch replays every cycle. Pass repeatable `--history-campaign NAME` to include other completed campaigns with matching models, runtime, variants and caps. Tasks must be disjoint. Earlier evidence affects model ranking, never the primary campaign's approval. Each model reports lane reliability and explicit probability coverage. The confidence protocol asks for a final `DMB_CONFIDENCE=0.85` line before verification. The report shows Brier score and expected calibration error over measured outcomes; a missing prediction isn't a zero.

Run `strategy shadow --dispatch <delivery-id> --campaign <proposed-campaign> --allow-model <provider/model>` against a recorded delivery. It compares decisions, historical scores and the observed production gate result. It never dispatches the proposal or claims a result for an unexecuted alternative. Keep delivery files private. Add `--lessons <store> --lesson-lane backend` to dispatch for approved, unexpired recommendations bound to the selected project. `transfer --help` covers receipt issuance, export and independently authorized import. Share only the closed taxonomy bundle, not the private signing key or failure store.

Inspect dependencies via `skills inspect --ref HEAD --skill tournament`. A required skill cannot be retired. Preview conservative Markdown compression via `skills preview --ref HEAD --skill app-automation-relay`. Use `--compress-skill NAME` instead of retirement on identical pinned revisions. Zero-reduction variants are rejected. Both arms must pass every task and meet the same significant 5% token saving threshold before activating the smaller variant. Byte savings alone are not model performance.

Each routed delivery permits one Studio attempt with the selected per-process accounting cap. Delivery keeps the project's rules and extensions. The estimate covers isolated trial conditions, not the success probability of a live project turn.

A transferable regression must assert `/engineering/lane` and its matching metric on the original and repaired artifacts. Boundary validation, state invariants and regression oracles require `invalid_inputs_rejected`, `invalid_transitions_rejected` or `counterexamples_detected` to become 1. Resource lifecycle and deterministic replay require `resources_outstanding` or `replay_mismatches` to reach 0. A generic green check cannot establish a lesson.

## Schedule bounded experiments

Use a JSON request such as `{"mode":"controls","limit":2}` for offline execution. Run these through `dmb verify-control run --id <fresh-id> impact --`:

```sh
scheduler prepare --id nightly --request controls.json --count 2 --interval 30 --max-attempts 4 --budget 0 --wall-seconds 300
scheduler run --id nightly --approve <printed-digest>
```

Inspect or request cancellation without Python:

```sh
dmb verify-control impact-schedule status --id nightly
dmb verify-control impact-schedule cancel --id nightly
```

Cancellation records a request; it does not guarantee that a run finishing at the same time will stop. Check `status` for the final state. The schedule directory must be on a filesystem that supports hard links, so the cancellation receipt is published without replacing an existing request.

Model requests use keys `model` (array of exact provider/model names), `baseline`, `candidate`, `pool`, `history`, `max_cost` and `max_time`. Each scheduled experiment reserves 180 attempts per model and the sum of their accounting caps up front. Run requires both the plan digest and `--allow-model-runs`. Keep the scheduler process running. It executes one experiment at a time, stops on errors, low disk, cancellation or expiry, and refuses an already claimed ID. No daemon, new subscription or billing guarantee is implied.

## Check a consumer independently

`contracts --root DIR --base COMMIT --spec contract.json --trust-programs` generates an oracle from an independent JSON contract and checks a disposable copy with the real mutation gate. Supply a trusted `command` argv that reads one JSON value on stdin and emits one JSON value, `examples` and `assumptions` arrays of input/output pairs, and `properties` such as `{"kind":"integer_range","min":1,"max":3,"invalid":[null]}` or `{"kind":"idempotent","inputs":[1,2]}`. Empty checks, surviving mutations and invalid observations do not pass. The local copy is not a hostile-code sandbox.

## Reproduce and contain regressions

- `failures --store <shared.db> ingest --authorize --project <dir> --event <file>` accepts a data-only event such as `{"source":"failed_build","source_id":"build-70","component":"cli","error_code":"E_CHECK","artifact":{"accepted":false}}`. Save the task ID. Use the same store across approved projects. `confirm` takes an independent JSON oracle such as `[{"pointer":"/accepted","op":"equals","expected":true}]`. Use `register-runner` with a separate trusted argv file and pinned harness, then `confirm --live` and `replay --live` to check real output.
  `export` writes a standalone Go program. In its directory, run `go run main.go baseline.json` or supply a fresh artifact path. `link-escape` binds a confirmed task to a commit on a local merged ref. Add `--store` to the dashboard for summary counts. Keep the database private.
- `fuzz --target browser --seed 17 --steps 100 --allow-disposable-targets --output .scratch/browser.json` runs real Playwright actions. Set `DMB_PLAYWRIGHT_DRIVER` to a local Playwright driver directory with a Node binary and `package/cli.js`. See the [CLI guide](../../cmd/dmb/README.md) for desktop entrypoints and driver setup. Use `desktop` for Tk, `--subject-format` for custom disposable apps and `--replay` for a saved sequence. Use a trusted local target, never a borrowed session.
- `recovery approve --help` describes the local file deployment adapter. The approval binds target, replacement, known-good rollback bytes, trusted compiled health probe, expiry and monitoring window. Higher measurements are worse. Run once via `recovery run --approval <file> --digest <approved-hash>`. Inspect the receipt before any recovery action after interruption. No remote deployment credentials or services are implied.

Inspect an existing failure store without Python using `dmb verify-control impact-failures --store FILE summary` or `dmb verify-control impact-failures --store FILE task --task ID`. These commands return counts and identities, not feedback text or producer data. They do not create a missing database or migrate its schema. A live SQLite database in WAL mode still uses SQLite's normal sidecar coordination. To retain a command receipt, use `dmb verify-control run --id ID impact -- failures --store FILE summary`.

## Read the results

The denominator is all assigned attempts, including errors, contamination, missing results and abandoned work. The report gives first-trial success and success in all three runs. The paired interval resamples tasks, not individual repeats. Missing pairs, abandoned attempts or model drift suppress the comparison. A 30-task pilot is not a rare-failure estimate. Control results are never model performance.

`elapsed_seconds` is the experiment span including gaps. `worker_seconds` sums timed attempts including preparation and verification. Retry and denial counts use explicit events, not an inference from similar text. Report nonoverlapping human time for active intervention, review and rework once per started attempt. Record genuine zeroes; do not invent data for unknown intervals. Operator throughput remains null until every assignment has a record and total operator time is positive. Estimates based on accounting events are not provider bills. Stored hashes detect drift; they are not signatures against an operator rewriting every record.
