# Local delivery

A developer requests a feature in a local project and receives working changes in the starting tree, not a stranded worktree or an unfinished review.

## Sub-features

- In `.deepmodebot/ci.yml`, put `proof-command: blood test` on each independent job supplying workspace test inputs. Verify a plain `cmd:blood test` spec, edit a file owned only by another job and confirm `spec reverify-all --stale-only` executes zero commands. Changing any declared input, workflow or unowned file must stale it. Undeclared commands, subchecks and artifact approvals remain whole-tree.

- Local medium edits avoid remote publishing while retaining behavior verification and diff review.
- Independent ready branches publish without waiting for sibling PRs. Each merge still requires green checks and two evidence-backed votes out of three at its own head.
- Active goals handle reversible decisions without human prompts after kickoff; blocked slices do not stop independent work.
- Separate run IDs preserve previous evidence; explicit models prevent silently changing the comparison.
- Blind packs exclude supplied instructions but retain candidate-authored helpers needed to exercise delivered code.
- Attempt reuse is refused for model runs and judges; raw failed or interrupted attempts remain evidence.
- Complete test output retains partial credit when a check fails. Partial credit never approves delivery; incomplete reports or unexplained runner failures earn no credit.

## How to get to it (user POV)

Install the plugin and invoke `/deep` in a local project, or reproduce a controlled task via `dmb verify-control run` against the `outcome` suite (`evals/outcome/README.md`).

## Driving it with dmb verify-control

Preconditions: `dmb verify-control doctor` passes; the selected model has a subscription login; the candidate and comparison commits exist.

Run `dmb verify-control run --id delivery-prepare outcome -- setup --task kitty --run-id delivery --ref <candidate-commit> --compare-ref <previous-commit> --per-variant 5`.
Run the printed workspaces with `dmb verify-control run --id delivery-agents outcome -- run --task kitty --run-id delivery --model <authorized-model> --max-cost 4 --max-time 20m`, then `dmb verify-control run --id delivery-results outcome -- collect --task kitty --run-id delivery`.
Inspect every completed tree, final reply, hidden-check result, exit and contamination hit. A successful result passes the requested behavior and leaves it in the starting tree. Compare revisions and plain agent only under the same settings. The judge command requires two explicit `--judge-model` options.

Use `dmb verify-control outcome-run` for direct candidate launch and `dmb verify-control outcome-judge` for live scoring. For captured live scoring, use `dmb verify-control run --id delivery-judges outcome -- judge …`. Run, collect, and judge no longer need Python. Collection needs no model login. Compare measurements, contamination flags, and the blinded pack against the raw evidence. For impact attempts, check that `command.json` names the installed skill paths, the raw streams remain intact, and OAuth refusal or timeout cannot produce a successful attempt. Impact planning and reporting still have a Python entry point.

Run `dmb verify-control outcome-selftest --task kitty` and verify the original scores 3/19 and the reference scores 19/19. Recollect a saved candidate with a failed assertion: its `measurements.json` must keep the passing count and the failing check name while leaving approval false.

Preview a collected run with `dmb verify-control outcome-judge-preview --task kitty --run-id delivery`. Check stdout and the saved `judge-prompt.txt` against the rubric and lettered pack. The preview needs neither Python nor a model login.

Render a scored run with `dmb verify-control outcome-judge-report kitty-delivery`. Compare the judge order, scores, and contamination diagnostics with `judges.json` and `measurements.json`. This reads saved evidence without starting a judge.

Reparse saved judge replies with `dmb verify-control outcome-judge-reparse --task kitty --run-id delivery`. Check that the recorded replies are unchanged, contaminated scores stay ineligible, and no judge starts.

## Verification integrity and impact

Run the native seal and replay commands from `evals/outcome/README.md` with an installed local Linux Docker image. Check that seal refuses existing receipts and replay rejects changed inputs. Neither command needs Python or a model login.

Run `cd native/blood && DMB_REPLAY_DOCKER=1 blood test -k outcome --timeout 120` for missing tests, frozen checks, judge isolation and Docker replay with a local `node:24-slim` image. Run `dmb verify-control run --id impact-plan impact -- plan --id example --controls` and `dmb verify-control run --id example-run impact -- run --id example --limit 2`. Check that the original fails, the reference passes and `report --id example` still counts all 180 assignments. Controls are not measured agent uplift.

Check `dmb spec` with a `test:` proof and a distinct per-subcheck command. Empty test selection, missing evidence or changing checkouts must invalidate success. Repeat a blocked stop without changing inputs: the adapter should pause with an incomplete notice, not authorize a push. A changed failure must request fresh recovery.

For omp automatic recovery, bind and prove a command-backed board, then change the tree without breaking its check. Hold the check past the stop response window. A second stop must report verification in progress without starting another command. Release the check; confirm the board becomes fresh and the next stop does no work. Break the check with exit 124: the stop must surface the real failure, and another unchanged stop must block without rerunning it. A different session must not run that board's proof.

For the edit lock, prove a slow spec in a checkout that has a linked worktree under `.worktrees/`. While the proof runs, a write hook must deny edits in that checkout and allow them in the worktree. A proof in the worktree must lock the worktree itself.

Also exercise an outer session checking its own setup board after a child edited the checkout. The outer stop must refresh that board even when its turn flags are unset. The child session must not refresh the outer board.

With spec verification disabled in a disposable fixture, record a passing quality receipt, then make another clean production edit. Before stopping, pre-ship must reject the stale receipt. omp stop must refresh it on the same checkout. Repeat with a blocking wrapper or a corrupted receipt: the stop must still fail and leave the old receipt intact.

## Responsive omp guard

Time `dmb hook omp before-agent-start` against a repository with a saved unfinished board and a fresh isolated session ID. The first prompt should show a saved board without claiming proof freshness. Check that terminal input can be processed while a native verdict is pending and that a denied operation still waits for that verdict. Explicit proof status and shipping checks must still reject stale proofs.

## Requested pushes in omp

Use a disposable local bare origin. Leave unrelated files dirty in the session checkout and verify the intended commit in a clean detached worktree under `.scratch` with the same session ID. Ask “Sync completed assets to master” or “push everything” on `master`. Run `git -C .scratch/ship push origin HEAD:refs/heads/master` as a single command. Both hooks must allow it. Compare the remote ref with the verified HEAD and check the unrelated files stayed untouched. A dirty or unverified shipping checkout, a different origin or destination, force flags, or a later turn without a push request must not inherit that permission.

For an ordinary review branch, pause the parent board and verify a registered `.worktrees/topic` checkout on `review/topic` in the same session. `git -C .worktrees/topic push origin <full-HEAD-sha>:refs/heads/review/topic` and its `--dry-run` form must check that checkout, not the parent. Change the branch, SHA or shipping files and confirm rejection. The parent must remain paused.

Before the push, trigger a recoverable stop refusal and prove the exact checkout in its automatic continuation. Check the original push proceeds only with fresh proof, while retargeted pushes remain blocked. Confirm a repeated stop refusal leaves the grant in place.

## Persistent Codex hooks

Register `dmb hook codex` for `SessionStart`, `UserPromptSubmit`, `PreToolUse` and `Stop` in a trusted `.codex/hooks.json` of a disposable fixture. Without a mode the hook dispatches on `hook_event_name` and keeps session marks under `$CODEX_HOME/deepmodebot-guard`. Before activation an `apply_patch` outside the root passes. After a prompt naming `$deepmodebot` or `$deepmodebot:deepmodebot`, the injected context names the Codex Spec-to-100 gate and the session stays active on later turns.

Check that `apply_patch` rejects outside-root paths, `*** Move to:` destinations outside the root, Python runtime files under a `no-python` policy, `.scratch/spec-rubric/` edits and patches without a parseable file header. Ordinary repository and `.scratch/tmp/` edits must pass. `Bash` must reject reward-hack flags and a `git push` with stale proof. A nested `spawn_agent` must be rejected unless the request carries `ALLOW_NESTED_SUBAGENTS`.

At stop, a stale proof that still passes must refresh without a prompt. A broken proof returns a `block` decision so Codex keeps working. Repeating the unchanged failure returns `block` again and never `continue` set to false. A session that edited files but owns no board stops without a prompt.

## Verified autonomy

Set `DMB_PLAYWRIGHT_DRIVER` to an absolute path containing the Playwright Node binary and `package/cli.js`. Use `tclsh` with Tk 8.6 for the desktop checks.

Then run `cd native/blood && DMB_IMPACT_DOCKER=1 blood test -k impact --timeout 120` with Chrome/Edge, Tk and Docker available. Drive the live loopback dashboard on a partial control run at desktop and phone sizes: counts include unstarted work, observed costs are distinct from totals and controls cannot dispatch. Verify a private plan-only campaign refuses dispatch, a second lease rejects overlap, and a seeded browser and desktop replay reproduces the recorded invariant. Use only disposable local targets for regression intake, executable checks, deployment and rollback. Never count synthetic pairs as performance evidence.

Run `node --test test/verification-reuse.test.mjs` for scoped retries, parallel jobs, duplicate tests, and mid-run edits. Use `dmb gate ci run --cached --jobs blood-runtime` for the native suite, `blood-cli` for CLI comparisons, or `blood-fixtures` for offline tools. Follow with `dmb gate ci run --cached` rather than repeating the same commands manually. Only identical direct test jobs share execution. If inputs change mid-run, retry with `--cached`; unaffected successes survive. A cached run never grants a full merge receipt.

Run `npm run test:blood` for native regression checks. Exercise `dmb gate ci run --cached` twice in a disposable DAG, then edit a parent input. Check that independent jobs remain cached but the child reruns. The merge hook requires a workflow and an unchanged successful `--full` run. Removing its pre-merge event or deleting the workflow cannot authorize publication. Invalid gate options must exit 2 without mutation. In Studio, start Arena without a server verifier and check that the prompt remains available and the error appears. With a trusted independent verifier configured via `DMB_ARENA_ACCEPTANCE_JSON`, only a verified winner at the unchanged base may merge.

For a worktree merge from the session checkout, run `cd .worktrees/<topic> && gh pr merge <N> -R <owner/repo> --squash --match-head-commit <sha>`. Only that worktree's board and `--full` receipt count, so a session checkout without its own `--full` run does not block it. A wrong SHA, a subdirectory of the worktree, a worktree without its own `--full` run, a separate clone, a missing directory or extra shell syntax in the directory must stay blocked.
## Efficient delivery

Run `node --test --test-concurrency=1 test/world.test.mjs test/work.test.mjs test/delivery.test.mjs` against the freshly built `dmb`. On Unix, kill only the wrapper after the test or worker has started a descendant. Both processes must be gone before a new test or worker takes over. In a direct `dmb gate ci run`, compare the step's Cargo jobs to its running entry in `dmb load show --json`. Check automatic, oversized and smaller explicit job counts.

Repeat the Cargo checks through `dmb-gate ci run`. In a project outside Git with `reset` configured, run two tests against unchanged sources and check that the server PID stays the same. Edit a nested source file without changing its size. The next test must see the new version from a new process.

Run two independent builds after a short first job. While they overlap, their combined `CARGO_BUILD_JOBS` must not exceed the cores shown for the gate. With one core they must run in sequence. A final build that depends on both can use the full allocation again.

Check `dmb map intel` and `dmb run --route --dry-run --json` on a small repository with a reverse caller and CODEOWNERS. Compare a bounded read-only proof plan against sequential execution and verify the edit fence releases after cancellation. Repeat with an altered source, a changed installed dependency with restored mtime, and an invalid prebuilt digest. With a trusted sccache executable, run CI across two registered worktrees; check separate targets, a shared worker and shutdown.

Exercise `cd native/blood && blood test`. Offline controls must not authorize model runs. Verify decisions cannot reuse tasks, retirement cannot break dependencies, and shadow results never stand in for delivery. Test portable packaged invocation separately from checkout fallback.

After preparing a disposable schedule, run `dmb verify-control impact-schedule status --id ID`, then `dmb verify-control impact-schedule cancel --id ID`. Confirm the marker blocks dispatch and a second cancellation does not overwrite it.

## Gotchas

The corpus is small and known during development. Concurrent host/provider load prevents a reliable speed claim from one batch. `process_finished` does not itself mean the feature is correct. Publishing gates need their own PR-head evidence; local task success does not prove them.
