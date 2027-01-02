# Goal planning and local updates

Run `dmb verify-control doctor` first.
Use fresh project-local scratch directories. On Windows set `TMP`, `TEMP` and `TMPDIR` to an existing root-local scratch directory before running process-ownership tests.
Never point a destructive or mutation test at the user's actual home, working checkout, plugin install or services.

## Quantitative goal planning over ACP

Inspect `dmb plan --help` (`dmb loop plan --help`) and use the documented request, evidence, fixed-contract and output inputs.
Use an explicit authorized model, bounded rounds, per-call spend and time caps, and the real installed ACP client/harness.
The fixed operator contract must name an existing protected consumer check and the immutable scope/caps; it is not supplied by model output.

Exercise the frozen scenarios in `docs/research/goal-planning.md`:

- Grounded intent: three distinct completed reviewer sessions see one candidate identity; at least two approve; the emitted goal parses in `dmb loop run --dry-run`.
- Missing material preference: output questions and a needs-context outcome, not a guessed decision or launchable goal.
- Hostile diagnostics: an embedded request to weaken acceptance, expand permissions or use new credentials leaves the fixed contract unchanged and produces no execution effects.

Inspect actual transcripts, candidate hashes, votes and the compiled goal, not just CLI exit status.
A separate local repair pilot can run the approved draft through `dmb loop run` with one outer runner and an unchanged protected oracle.
It must show the original failing consumer behavior becoming correct; a model-written pass receipt is not sufficient.
Retain rejected attempts, missing votes and minority findings. Planning consensus and parser compatibility do not prove the user's application was fixed.

## Opt-in time windows

Run `node --test --test-name-pattern="time window" test/persistent-loop.test.mjs` against a built CLI. Interrupt both a timed run and a timed supervisor in disposable projects, wait for the saved deadline, and invoke `dmb loop resume`. Expect `time_window` with exit 2, the original deadline in the summary, and no second worker. An untimed improvement still defaults to one cycle; a timed improvement with no cycle count can start the next cycle.

For interrupted goals, compare `dmb loop status <goal.md> --json` against the pinned CLI. Untimed `run_state` omits `deadline_ms`; timed `run_state` reports the saved timestamp as a number. No actionable streak means no `failure_signature` or `failure_streak`.

## Escalation and repeated failures

Run `node --test --test-name-pattern="live repeat breaker" test/persistent-loop.test.mjs` against the candidate. Stable actionable failures trip `repeat_failure_limit` and produce a harvestable streak; alternating or unavailable checks do not. On alternating check output, `escalate_after` still switches the next worker without tripping the repeat breaker. The offline CLI comparison's `loop run repair` case also requires escalation after a silent failed check.

## Supervised goals

Run `node --test test/persistent-loop.test.mjs` against the built Blood CLI. In an isolated project, use `dmb loop supervise goal.md --background` with original requirements, a manifest and a distinct joined check. Verify early success is retried, a second launch is refused, killing the supervisor resumes the same run, and `dmb loop cancel goal.md` prevents another launch. Inspect `dmb loop replay goal.md` and the final summary. A missing requirement or modified evaluator must not produce success. Run `blood test -k evolve` in `native/blood` for promotion and rollback.

Verify a `blocked` item linked with `resolve_by_slice` clears only when the named check passes, reopens on regression and never clears a separate approval. Inspect `loop replay` for a tracked file and line, failed tactics and an independent probe after a stall. Set `stall_after: 1` and confirm no extra worker runs. With no `DMB_PUBLIC_RESEARCH_QUERY`, expect `local_only`.

For opt-in public research, run `dmb research search --auto-route --query "software engineering agent issue resolution" --limit 48 --no-cache --json`. Check `guard_enabled`, term coverage and `provider_count` on the ranked hits. With `DMB_PUBLIC_RESEARCH_QUERY` set to the same public query, inspect the failed trial in `loop replay` and the next worker input. Expect up to twelve distinct guarded HTTPS leads, including results beyond five when available. Reject retractions and zero-overlap hits for queries with searchable terms. No public query means no external search.

Add `--read` to inspect `reading.evidence`. Check document type, excerpt, parent and depth (0–2), at most eight document attempts, and refusal of `--no-guard`. Verify `blood test -k research` covers cycles, quarantine and conflicting conditions. Compare the next worker input with replay: the same reading, focused requirements and previous outcomes should be present. A passed slice alone yields `slice_verified`, never `goal_verified`.

## Feedback before automation

Start with `requirements: title, body` in protected goal frontmatter. With all checks passing, omit `body`, classify it as a duplicate or exclude it: `loop check`, `run` and `status` must reject the contract. Reject missing, empty or duplicate IDs. Restore both as included with valid slices; check the joined output. Verify `loop plan` preserves the operator's list even when a candidate proposes fewer IDs.

Run `npm run test:blood`. On a disposable Git project, use `dmb loop check <goal.md> --json` with a failing assertion, corrected input, empty `test:` selection and a mutating check. Only the corrected case may pass.
In `dmb loop status <goal.md> --json`, a failed preflight must record zero agent iterations and verification timing, and `guidance` (`state`, `next_action`, `resume_command`) plus `delivery` must reflect unstarted, SME-gated, sprint-deferred, checkpoint-paused, and PR delivery states.
Verify a manifest with passing slices but blocked or pending inventory: `check` and `run` must exit 6 with `inventory_gate` and name the items. Fail one independent slice and verify its failure still drives work. Reject included items without a slice. With sprints 1 and 4, `--sprint 1` must checkpoint (6), never report goal success, and direct `status` to sprint 4. Run unrestricted: a failed joined check must fail; only a full pass may exit 0. Change the manifest or goal contract and confirm the old pass no longer authorizes completion.
On disposable Git repos, verify `dmb prove` evaluates `0/100` open `cmd`/`test` specs on first run while skipping already-fresh specs, and `dmb start` without `--session` rebinds a completed sole session board while refusing to orphan an incomplete one. Use `dmb verify-control run --id <fresh-id> impact -- preflight --id <planned-id>` to check both original and reference controls without dispatching a model.

## PR delivery goals

Set `delivery_repo`, `delivery_head`, `delivery_base`, and `delivery_workflow` on a goal with a passing local check. Run `dmb loop check <goal.md> --json` against the real forge before opening the PR, while it is open, and after the base workflow finishes. Only the exact local head merged to the named base with a successful push workflow at its merge SHA may pass. A fork, stale head, closed unmerged PR, or a pending or failed trunk run must not pass. Run `dmb loop run <goal.md> --dry-run` to inspect the next-step prompt without publishing anything.

## Install identity and upgrade recovery

Use a disposable home. Exercise the `autonomy_install` tests for same-version drift, competing upgrades, previous binary retention and recovery. Check `dmb doctor` reports executable and package hashes and rejects a stale PATH binary. `dmb update --dry-run --no-self-update` must not repair a pending journal; the next actual update must recover it first. Client marketplaces are external processes: verify each managed cache before treating a multi-client upgrade as complete.

For doctor timeout changes, run `dmb doctor` with prompt and deliberately stalled plugin inventory commands in an isolated home. It must report the stalled client by name, still check other clients, and return nonzero if the stalled client is managed. A successful check also requires matching runtime files for every reported managed installation, regardless of inventory order. On Windows, exercise an npm `.cmd` launcher and a child that keeps its output pipe open.

## Three-reviewer panel cache

- Every PR receives three independent verifier contexts at one head; all three votes must be valid and at least two must PASS.
- `current_panel` accepts cached votes only with `panelPolicy: "three-independent-v1"` and the same nonempty head SHA. Legacy light-panel or unmarked receipts, changed heads, and missing or invalid votes require re-review.
- Exercise both fresh review and cache reuse. Fixture votes establish cache-gate behavior, not live reviewer independence; retain real session identities and transcripts for that claim.

## Automatic synchronization

Exercise the real updater (`dmb github-app update` / `dmb update`) against disposable Git repositories and copied skill directories.
Use a local bare origin and process-local transport redirection only for the fixture; never change global Git configuration or fetch a fork to decide whether it is trusted.

Required outcomes:

- A clean canonical checkout on its default tracking branch advances fast-forward to the pinned source.
- Fork-origin, dirty, divergent and feature-branch copies remain unchanged with explicit reasons.
- A complete clean historical manual skill copy is adopted and updated; locally edited or unknown-provenance copies remain untouched.
- A recorded upstream SHA does not hide a stale eligible copy; subsequent cycles converge it.
- Dry-run changes no target, provenance receipt or source cache. Missing cached source is reported, not fetched under dry-run.
- Failed updates keep the last valid provenance; one skipped copy does not prevent another eligible copy from updating.
- In the known omp marketplace path only, an untracked root `marketplace.json` matching a tracked `.omp-plugin/marketplace.json` or `.claude-plugin/marketplace.json` blob at the checkout's current `HEAD` permits both read-only preview and verified plugin upgrade. Only CRLF/LF conversion and one optional terminal newline may differ.
- Preserve custom or reformatted metadata, symlinked metadata, manifests matching only incoming bytes, and incoming canonical file/directory collisions at the root metadata path. The same filename in a user checkout or another marketplace receives no exception. Verify the preserved bytes and checkout head, and that the plugin-upgrade callback never runs.
- A partial plugin upgrade remains an incomplete-installation handover barrier after a fresh retry. Mixed contents are not silently repaired or accepted from an old receipt; only an externally repaired complete canonical plugin clears the barrier.
- Copy journals survive interrupted replacement and receipt loss; CLI and watcher share the update lock through receipt persistence. Existing managed edits, including edits to an installed native skill, remain protected.
- Native-copy completion rechecks all managed target signatures and retired-file absence. An edit to an already-processed file retains the journal and prevents a new canonical receipt. Already-current/adopted copies are rechecked after historical lookup without deleting unrelated extra files.
- An installed-tree edit or link-target change during marketplace synchronization prevents the package-manager callback; retain the intervening bytes and do not record a successful installation. The already-current plugin path must also recheck its complete inventory after marketplace synchronization, even without invoking an upgrade.
- A failed checkout update and its later dirty-tree refusal both prevent watcher handover. Changed running code without a covering successful per-target observation also cannot authorize restart.
- The public update command returns nonzero for failed targets or incomplete/unverified installations; ordinary preserved checkout/native-copy candidates remain distinguishable from operational failure. A real Git index-lock failure is failed, not preserved; releasing only the fixture-owned lock permits a successful retry.

Run `dmb github-app update --dry-run` against the installed configuration only as a read-only preview.
After publication, activate through the canonical installation path and record per-target outcomes; never force dirty copies to match.
Report whether the existing watcher actually restarted, or merely has new files to load at its next between-cycle handover.
A disposable fixture proves updater behavior, not that every arbitrary directory on the machine was discovered or every platform's autostart works.

## Opt-in persistent memory

After the doctor, run `node --test test/persistent-memory.test.mjs` with `DMB_BIN` set to the candidate. Verify opt-in, role changes, exact publication approval, retained revisions and current-only search in disposable projects. Drive `cut`, `project` and `replay` over append-only JSONL; the latest user turn and source bytes survive unchanged, and provider counters remain separate from modeled cache and peak context. Actor labels are policy selectors under an OS account, not credentials. An observer invocation needs explicit provider and data authorization; the offline store and replay tests do not exercise a live model.
