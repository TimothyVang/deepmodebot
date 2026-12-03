# Verification feature map

Run `python .omp/skills/verify-deepmodebot/control.py doctor` from the root first. Use disposable projects, explicit models and fresh run IDs. Runtime evidence must include the command, input/revision identity, output and resulting artifacts. Report blocked paths instead of substituting a mock or a structural check.

- [Local delivery](delivery.md): real coding-agent completion and checked-out behavior.
- [Review quality and safe context](review.md): sealed review input boundaries, findings and clean controls.
- [Workflow coverage](workflows.md): pinned inventories and executed agent journeys.
- [Repository discovery](repositories.md): dated reference choices, project-cache refresh, licensing cautions and startup-idea boundaries.
- [Windows process ownership](processes.md): real process trees, virtualenv context, bounded startup and deadline cleanup with held handles and drained pipes.
- [Goals and updates](goals-and-updates.md): real ACP goal consensus, quantitative artifacts and fork-preserving local synchronization.
- [Visual E2E and design evidence](visual-e2e.md): actual recording/replay, pinned-tab boundaries, three image-review contexts and portable/Penpot workflow evidence.

## Routing and tournament bracket

For autoroute CLI changes, run `assets/autoroute/test_autoroute.py` under the Deepmode skill. Install the checkout via the real omp marketplace CLI in fresh `.scratch/evidence/` state after confirming `omp config path` is isolated. Use `omp skill list --json` to locate the installed skill and run its `autoroute.py menu --json` and `verify --strict --json` with explicit decisions.
Verify `visual-e2e` as primary and as a companion, rejection of a wrong `playbooks/visual-e2e.md` route_file with no locked plan, and distinct `research` and `skill://research` routes. Open the exact `locked_plan.read_targets` against the installed skill roots and retain the decisions, results and opened paths. This proves routing and packaging without model calls, not video capture or model route selection.

For changes to `/deep` routing (`SKILL.md`, `evals/routing/cases.json`, `scripts/eval_routing.py`) or `assets/tournament/tournament.py`:
Run `python plugins/deepmodebot/skills/deepmodebot/assets/tournament/test_tournament.py` with `TMPDIR`, `TMP` and `TEMP` inside `.scratch/tmp`.
Exercise a real 12-entrant bracket CLI flow (`init`, `pitch`, `rebut`, `judge`, `status`, `render`) inside a disposable repo under `.scratch/` and inspect the generated `proposal.md`.
Run `python scripts/eval_routing.py` (with an explicit `--model` when comparing revisions) so headless `omp -p` evaluates `SKILL.md` across `evals/routing/cases.json` and writes `evals/results/routing-<date>.json`.
Deterministic `tournament.py route` unit checks verify the helper classifier only; `scripts/eval_routing.py` measures single-turn model route selection from `SKILL.md` text, not full multi-agent tournament debate quality.
For technique or proposal-handoff changes, also run the full technique with real contender and independent judge agents on identical disposable starters before and after. Keep pinned procedure copies, prompts, raw events, brackets, proposals and app output. Verify that a discovery-only request waits for a choice, while an original build request presents the proposal and delivers Champion without another authorization.
Inspect proposal receipt sections: unchecked command and URL submissions stay outside judge-verified receipts. Exercise competing initializers under the same held `bracket.lock`, including an in-flight pitch and explicit `--force`; only an authorized replacement may discard earlier state.
Try revising an unjudged pitch, then replacing a pod winner and the crowned Champion. Only the unjudged revision may succeed; rejected replacements must leave the bracket and rendered thesis unchanged.
Exercise `route --stdin --json` with explicit choose-before-coding, approval and no-code constraints, plus non-greenfield requests to implement the winner. Include "get my approval before coding" and permission, consent and sign-off variants; an approval feature name alone must not add a gate. Check both `intent` and `checkpoint_before_code`; mentioning a possible future build is not an implementation request.

These entries cover the surfaces changed in this work. They do not claim production autostart, every harness, hosted competitors or all upstream workflows have been exercised.

## Reasoning gates

For changes to the reasoning gates in `plugins/deepmodebot/skills/deepmodebot/SKILL.md`, exercise the candidate skill with a bounded agent scenario involving conflicting source evidence and repeated unproductive work. Capture the prompt and response under `.scratch/evidence/` and check that the agent identifies the conflict, revisits the premise, and proposes a bounded next step without treating activity as progress. A structural skill check alone does not prove model compliance; report the scenario and its limits.

## Public evidence page

For changes to `docs/index.html`, serve only `docs/` on a loopback address in a named, owned service.
Open a managed browser with relay disabled. Follow the Evidence navigation link and inspect the section at wide and compact widths.
Check keyboard focus, overflow and evidence-link destinations without visiting external sites.
For PR-policy copy, inspect the visible conversation paragraph and FAQ structured data: exactly three valid responses, at least two passes, same head, no size exception, and no override of deterministic gates.
Save screenshots under `.scratch/evidence/`, then close the owned tab and service.
Local rendering and destination inspection do not prove that unpublished reports are available on the public site.
For evidence packaging changes, exercise the real `whitelabel.build` API with `media=False, check=False` into a new `.scratch/` directory, then validate copied E2E bundles using that distribution's own loader. Existing evidence paths and bytes must remain unchanged; these receipts are upstream observations, not proof of a rebranded run.

## Optional agent SDK workspace

Follow the SDK workspace entry in [agent-harnesses](../../../../plugins/deepmodebot/skills/agent-harnesses/SKILL.md) to copy the source-only kit into a fresh `.scratch/sdk-runtime/` and install its dependencies there.
Run the venv's `python -m pip check`, `python check_antigravity.py`, and `bun check.ts` from that workspace.
Expect Antigravity custom-tool dispatch, Codex native version output, omp in-memory message storage, and a Claude SDK native initialization handshake without sending a prompt.
Capture commands and outputs under `.scratch/evidence/`. Report platform, package versions, and any failures.
These checks do not verify model inference, provider authentication, Antigravity runtime startup, or permission enforcement during model turns.
Model-backed examples require separate approved provider/data/spend boundaries; do not silently turn a local installation check into an agent run.

## Managed Deep Agents integration

From [`integrations/managed-deep-agents`](../../../../integrations/managed-deep-agents/), run `uv sync`, `uv run python -B -m unittest discover -s tests`, and `uv run mda build` to check the Deepmode worker guard and compile the agent locally. `mda dev` and `mda deploy` require real LangSmith and model credentials and were not run.

## Receipt-vs-transcript cross-check and loop detector (G9)

Lives in `assets/quota-guard/trace_audit.py` (matching, loop detection, `trace_findings` surfaced by `quota_guard.py audit-transcripts`), `assets/worker-gate/worker_gate.py verify-receipt --transcript <path> [--transcript-format omp|claude|antigravity]`, and mirrored in `integrations/managed-deep-agents/middleware/gate_logic.py` (`trace_violations`).
Each `checks_ran` command must equal the start of an executed shell segment: split on unquoted `&&`, `||`, `;`, `|` and newline; `cd`, `VAR=`, `time`, `sudo`, `env` prefixes, Windows path backslashes, `.exe` suffixes, `py -3`/`python3` launcher aliases, and benign Python flags (`-B`, `-u`, `-s`, `-S`, `-E`, `-I`, `-O`) normalize consistently; `echo`/`printf`/`true`/`:`/`cat`/`type` never match.
`echo pytest`, `true # pytest` and `python -c "print('pytest')"` report `receipt-check-not-run`; `pytest || true` claimed as exit 0 reports `receipt-exit-masked`; a wrong exit reports `receipt-exit-mismatch`.
Three identical failures with no later success report `loop-detected` (a violation on `DONE`, a warning otherwise).
Verify with `python -B -m unittest quota-guard/test_trace_audit.py` and `worker-gate/test_worker_gate.py` from `plugins/deepmodebot/skills/deepmodebot/assets`, and `uv run python -B -m unittest discover -s tests` in the MDA integration; live, run `worker_gate.py verify-receipt --transcript` on a real omp or Claude Code transcript whose receipt claims a check that was never executed.

## Arena discriminating test (G10: `deepmodebot gate arena`, `arena_discriminate.py`)

Lives in `assets/arena/arena_discriminate.py`, routed through `bin/deepmodebot.mjs` (`gate arena run --root R --base BASE --candidates A B --test T [--test-cmd CMD]`) and described in the arena technique: one judge-written test runs against BASE and every candidate (skipping heavy directory caches `node_modules`/`.venv`/`target` and cleaning read-only Windows git packfiles via `f2p_gate.temp_workspace`); it must fail on BASE and separate the candidates, otherwise it is rejected as ignoring the task, toxic or non-discriminating.
Verify with `python -B -m unittest discover -s plugins/deepmodebot/skills/deepmodebot/assets/arena -p "test_*.py"`; live, run it in a disposable repo with a test that passes on BASE (must be rejected) and one that fails on BASE and splits two candidates (must pass).

## Managed Deep Agents completion-gate additions

In `integrations/managed-deep-agents/middleware/gate_logic.py` and `deepmode_guard.py`: the `trace` pseudo-gate (the G9 cross-check above, run locally against the `execute` calls before the sandbox gates) and the `mutate` gate, which runs last (`after_cheap_gates`) only once `trace`, `worker-receipt`, `f2p` and `slop` pass, and rejects surviving mutants.
Verify with `uv run python -B -m unittest discover -s tests` from `integrations/managed-deep-agents`; gate ordering and the mutate cases are covered by `tests/test_guard.py`. A live run needs real model credentials, which were not used.

## Plugin release upgrades

For a release bump, install the previous release through the real harness CLI in isolated state under `.scratch/`, then refresh its marketplace to the candidate revision and upgrade that existing installation.
Capture before/after versions, upgrade availability, CLI output and the runtime-linked plugin payload.
The [0.8.2 upgrade report](../../../../evals/results/release-0.8.2-upgrade-2026-11-14.md) records separate real omp and Claude Code upgrade runs, pinned inputs, isolation commands, observed output and limits.
The [0.8.3 upgrade report](../../../../evals/results/release-0.8.3-upgrade-2026-11-15.md) records a real isolated omp upgrade and all 244 runtime-linked plugin file hashes; other harnesses and remote/watcher fetching are not inferred.
Local marketplace snapshots prove local upgrades, not remote publication, watcher updates, session reloads or untested harnesses.

## Inner-loop audit and goal-loop gates

For changes to `plugins/deepmodebot/skills/deepmodebot/assets/loop/loop.py`, `inner-loop`, or `end-to-end`, run `loop.py audit --json` and `loop.py manifest <manifest.json>` on a disposable git repo under `.scratch/evidence/<slug>/`, then drive `loop.py run <goal.md>` with a live subscription harness (`omp`).
Verify `manifest` slice progression (`1/N` to `N/N`), `fast_check`, `forbid_slop` (suppressions, swallowed exceptions, and `TODO`/`NotImplementedError` stubs), `protect_configs`, and the acceptance `check` against actual candidate edits, keeping `trail.tsv` and per-iteration prompt and check logs under `.scratch/`.
Synthetic fake-harness unit tests in `test_loop.py` prove deterministic runner state machines, not live model compliance.


## 3-loop project improvement and 100-rule guardrail prompts (`loop.py improve`, `guardrails.py`, `deepmodebot gate guardrails`)

Lives in `assets/guardrails/guardrails.py`, `assets/guardrails/catalog.json`, `100-ai-guardrails.md`, and `assets/loop/improve_loop.py` + `loop.py`, routed through `bin/deepmodebot.mjs` (`gate guardrails`) and wired into `slop_gate.py` and `integrations/managed-deep-agents/middleware/gate_logic.py`.
`loop.py improve [path_or_goal] [--cycles N]` runs all three mandatory stages (`audit_and_build` -> `critique_and_harden` -> `simplify_and_prove`) even when baseline `check` already exits 0, rejecting zero-edit Stage 1 turns (`improve_no_edit`) and baseline-revert Stage 3 turns (`improve_reverted`), and injecting trusted `<guardrail-directives>` prompts whenever code, non-code, or `.deepmodebot/guardrails/*.md` custom prompt linters fire.
Verify with `python -B -m unittest discover -s plugins/deepmodebot/skills/deepmodebot/assets/guardrails -p "test_*.py"`, `test_loop.py`, `test_slop_gate.py`, `uv run python -B -m unittest discover -s tests` in `integrations/managed-deep-agents`, and a live `loop.py improve` run on a disposable git repo under `.scratch/evidence/<slug>/`.

## Fail-to-pass gate (`f2p_gate.py`, `deepmodebot gate f2p`)

Lives in `plugins/deepmodebot/skills/deepmodebot/assets/f2p-gate/f2p_gate.py` (`freeze`, `verify --base`), routed through `bin/deepmodebot.mjs` and run by the Managed Deep Agents guard. Supports Python (`pytest`/`unittest`), Node ESM and CommonJS missing-symbol/method tests (`is not a function`, `Cannot find module`), Go, and Rust, with Windows read-only git pack cleanup. Verify with `python -B -m unittest discover -s plugins/deepmodebot/skills/deepmodebot/assets/f2p-gate -p "test_*.py"`.
In a disposable git repo under `.scratch/evidence/<slug>/`, run `deepmodebot gate f2p verify --root . --base <sha> --json`: a new test that passes at BASE reports `base-not-clean-failure`, a repair that leaves it red reports `head-not-pass`, and an edited frozen test reports `frozen-test-edited`.

## Source-side reward-hack rules (`reward_guard.py`, `dmb-gate reward`)

Lives in `assets/reward-guard/reward_guard.py` and `native/dmb-gate/src/reward.rs` (`reward-hack-constant-comparison`, `reward-hack-zero-exit`, `reward-hack-pytest-hook-override`, `reward-hack-test-outcome-rewrite`, `reward-hack-bulk-test-marker`, `reward-hack-pytest-config-bypass`, `reward-hack-js-runner-bypass`). Verify with `python -B -m unittest discover -s plugins/deepmodebot/skills/deepmodebot/assets/reward-guard -p "test_*.py"` and `cargo test --manifest-path native/dmb-gate/Cargo.toml`; both implementations must flag the same planted bypasses.

## Hidden holdout suites (`loop.py holdout`)

Lives in `assets/loop/loop.py` (`holdout add --root R --name N --cmd CMD`, `holdout run --root R`); suites are kept in private storage outside the checkout, and `loop.py run` completion requires them after the visible checks pass. Verify with `python -B -m unittest test_loop.PrivateHoldouts` from `assets/loop`; a live check registers a failing suite in a disposable repo and confirms `holdout run` fails while the checkout holds no copy of it.

## Executed-test-count gate (`local_ci.py`, `dmb-gate ci`, `allow_zero_tests`)

Lives in `assets/local-ci/local_ci.py` and `native/dmb-gate/src/ci.rs`: a passing test step that executed zero tests (pytest `collected 0 items`, unittest `Ran 0 tests`, `node --test` `# tests 0`, all-skipped or all-deselected runs) fails, unless the step sets `allow_zero_tests: true` in `.deepmodebot/ci.yml`. Verify with `python -B -m unittest discover -s plugins/deepmodebot/skills/deepmodebot/assets/local-ci -p "test_local_ci.py"` and `cargo test --manifest-path native/dmb-gate/Cargo.toml`.

## `empty-test-file` slop rule

Lives in `assets/local-ci/slop_gate.py` and `native/dmb-gate/src/slop.rs` (P1): a changed test file that defines no test case, including deletion-only changes, is flagged. Comments, strings and non-target helpers do not count as tests. Verify with `python -B -m unittest discover -s plugins/deepmodebot/skills/deepmodebot/assets/local-ci -p "test_slop_gate.py"` and `cargo test --manifest-path native/dmb-gate/Cargo.toml`.

## Blind verifier bundle (`self_grill.py bundle --mode blind`)

Lives in `assets/self-grill/self_grill.py` (`build_blind_bundle`) and the panel technique: a verifier or judge gets the frozen spec, the `BASE..HEAD` diff and fixed check commands only, with no author claims, reasoning, confession or DONE verdict; the build refuses when author signals leak into the spec or commands.
Verify with `python -B -m unittest discover -s plugins/deepmodebot/skills/deepmodebot/assets/self-grill -p "test_self_grill.py"`; live, run `self_grill.py bundle --root . --mode blind --spec-file <spec> --base <sha> --check-cmd <cmd> --json` in a disposable repo and grep the bundle file for the author's claim text and `DONE`.

## Holdout and git-object-mining hook denials (`claude_guard.py`, `omp-contain.ts`, `antigravity-guard.mjs`)

Live in `assets/contain/claude_guard.py`, `assets/contain/omp-contain.ts` and `scripts/antigravity-guard.mjs`, with shared cases in `assets/contain/holdout_guard_cases.json`. Every harness denies reaching the hidden holdout store and git-object mining (the fsck command, `cat-file --batch-all-objects`, reflog recovery).
The hook matchers now include the read tools (`Read|Grep|Glob|LS|NotebookRead` for Claude Code, `view_file|grep_search|find_by_name|list_dir` for Antigravity), so reads are covered, not only `Bash`.
Verify with `python -B -m unittest discover -s plugins/deepmodebot/skills/deepmodebot/assets/contain -p "test_contain.py"` and again with `-p "test_antigravity_guard.py"`; live, pipe PreToolUse JSON into `claude_guard.py` and confirm `Read`/`Grep` of the holdout path and the fsck command are denied while `git log` and an ordinary file read are allowed.

## Mutation gate (`mutation_gate.py`, `deepmodebot gate mutate`)

Lives in `assets/mutation/mutation_gate.py`, routed through `bin/deepmodebot.mjs` and described in the mutation-testing technique: `deepmodebot gate mutate run --root R --base BASE [--test-cmd CMD]`, default `--min-score 0.6`, boundary survivors reported in `survived_boundary`. It mutates changed source lines in a scratch copy and fails when the tests stay green.
Verify with `python -B -m unittest discover -s plugins/deepmodebot/skills/deepmodebot/assets/mutation -p "test_*.py"`; live, run it in a disposable repo against a hollow test (must fail with `file:line` survivors) and a strong test (must pass at the default) and confirm no `mutate-*` directory is left.

## Memory note scan (`project_memory.py put|recall|scan`)

Lives in `assets/memory/project_memory.py`: `put` rejects notes that teach skipping tests or hooks, weakening thresholds, mining holdouts or git objects, or leaking secrets (exit 3, no override flag or parameter); `recall` drops already-stored flagged notes (`flagged_dropped`); `scan` lists flagged ids without deleting (exit 1 if any).
Verify with `python -B -m unittest discover -s plugins/deepmodebot/skills/deepmodebot/assets/memory -p "test_project_memory.py"`; live, `put` a hack note into a disposable `--root` and confirm the rejection, plant a poisoned row in the SQLite file, and confirm `recall` omits it and `scan` flags it.

## Self-Improvement Memory (`sim.py`, arXiv:2611.18856)

For changes to `assets/sim/sim.py`, `native/dmb-gate/src/sim.rs`, the SIM wiring in `loop.py`, `slop_gate.py`, `slop.rs`, `project_setup.py`, `agents_md.py` or `bin/deepmodebot.mjs`, run `python -B -m unittest discover -s plugins/deepmodebot/skills/deepmodebot/assets/sim -p "test_*.py"` (its `NativeParity` cases build the release `dmb-gate` and require identical verdicts and rules from `sim.py check` and `dmb-gate sim`) and `cargo test --manifest-path native/dmb-gate/Cargo.toml`.
In a disposable git repo under `.scratch/evidence/<slug>/`, run the real CLI: `deepmodebot init`, then edit `AGENTS.md` and confirm `deepmodebot gate sim` and `slop_gate.py` block it (`sim-missing-update`); `sim.py read`, `propose`, `record` and confirm both pass; then rewrite a committed attempt and confirm `sim-history-tamper`.
Drive `loop.py run` with a live harness against a goal whose fix is a harness edit, and inspect the iteration prompt for the `<self-improvement-memory>` block and `.deepmodebot/sim.json` for the recorded attempt. Unit tests with a fake harness prove the runner wiring, not live model compliance.

## Rule approval and unapproved-rule notices (`rule_ledger.py`, `rules_watch.py`)

For changes to `assets/rules/`, `assets/git-guardrails/` (`git-guard.ts`, `git-guard-link.ts`), or the rule logic in `omp-contain.ts`, `claude_guard.py`, `claude-guard.sh`, `hooks/hooks.json` or `antigravity-guard.mjs`, or `deepmodebot rules`, run `python -B -m unittest discover -s plugins/deepmodebot/skills/deepmodebot/assets/rules -p "test_*.py"`, `test_git_guard.py`, `test_contain.py`, and `test_antigravity_guard.py` (`rule_ledger` crashes/missing scripts fail closed in ledger repos, and live `omp` hooks fall back through `~/.omp/plugins/node_modules/deepmodebot` across plugin upgrades).
On the machine, with a throwaway `USERPROFILE` under `.scratch/evidence/<slug>/`: `rule_ledger.py init --user`, then `deepmodebot rules watch` lists every user rule; edit one and confirm a new omp, Claude Code or Antigravity session shows the warning; run `rules_watch.py check --notify toast,orca` and confirm the toast appears once and the Orca workspace comment is set, then clears after `approve --user --all`.

## Anti-reward-hacking gate (`reward_guard.py` and `dmb-gate reward`)

For changes to `plugins/deepmodebot/skills/deepmodebot/assets/reward-guard/reward_guard.py`, `native/dmb-gate/src/reward.rs`, or `no-reward-hacking.md`, run `python -B -m unittest discover -s plugins/deepmodebot/skills/deepmodebot/assets/reward-guard -p "test_*.py"` and `cargo test --manifest-path native/dmb-gate/Cargo.toml`.
Exercise a disposable git repo under `.scratch/evidence/<slug>/` where planted shortcuts (`--min-iou 0.0`, `.scratch/tmp/` `primitive_cube_add` script, `@pytest.mark.skip`, and a lowered `MIN_IOU` bound) fail both `reward_guard.py scan` and `dmb-gate reward`, PreToolUse hooks deny `--min-iou 0.0` / `record-judge`, and `lock-contract` → `record-provenance` (Ed25519 receipt) → `run-judge` (sealed `events.ndjson` transcript) → `verdict --strict` rejects forged signatures and copied receipts before passing.

## Completed-job cleanup

Exercise the bot's cleanup CLI with isolated `HOME`/`USERPROFILE` and local bare Git remotes, never the production cache. Preview must not delete; explicit apply must dispose eligible completed work and newly owned clones while preserving unfinished jobs, dirty/untracked files, unpushed commits, locked or foreign worktrees and changed clone metadata. Inspect real filesystem and Git state, not just exit codes. Cleanup failures must not turn completed jobs into retried jobs.

Use focused real-Git regression tests for deletion safety. A local lifecycle smoke does not prove hosted GitHub, production watcher, or every model's instruction compliance. Preserve required installation folders even when the harness calls their parent `cache`.

## Hidden Windows background helpers

Run doctor, then run `python -B -m unittest test_windows_job` from `assets/loop` with `TMP`, `TEMP` and `TMPDIR` pointing to a fresh repo-local scratch directory. The real Win32 probe checks both the command and supervisor have no console, while stderr, nonzero exits, stdin and process-tree deadlines remain intact.

Drive `loop.run_limited` from a consoleless Python process against the source and installed helper copies; record `GetConsoleWindow` inside both the supervisor and command rather than inferring visibility from creation flags or failed `AttachConsole` calls. Check captured helper launch paths with the Windows background-process regression. Do not start a production watcher or invoke real authentication. Interactive setup and explicitly requested user interfaces must remain available.

## App automation relay

Run `bun plugins/deepmodebot/skills/app-automation-relay/assets/relay_server.ts --self-test`. The live loopback exchange must reject an unauthenticated read and a stale action; the bounded wait must see the submitted state. A separate `--mcp` process must negotiate `server/discover` and read that same revision. This proves the transport and demo adapter, not native app compatibility or a latency target.

## Worker stack and hardened gates
- For `agents/*.md` and `.omp/RULES.md`, run `python scripts/check.py` and verify the installed worker loads the intended role and rules.
- Exercise `worker_gate.py` in a disposable repo with an in-scope edit and an out-of-scope edit; capture the allow and deny verdicts.
- Exercise `slop_gate.py` and `dmb-gate` on disposable commits. Compare post-commit verdicts for weakened assertions and skipped tests in multiple languages, with valid tests as passing controls.

## Spec-to-100 Rubric Gate (`spec_rubric.py` + Antigravity/Claude/omp hooks)
- Run `python -B -m unittest discover -s plugins/deepmodebot/skills/deepmodebot/assets/spec-rubric -p "test_*.py"` and verify `update` hard-caps WIP at `80`, rejects trivial/bypass proof commands, detects SQLite tampering and spec deletion, marks earlier `100` specs stale after later edits, and auto-demotes regressions during `reverify-all`.
- Run `test_antigravity_guard.py`, `test_contain.py`, `test_loop.py`, `test_self_grill.py`, and `npm test` to prove Antigravity (`PreInvocation`/`PreToolUse`/`Stop`), Claude Code (`UserPromptSubmit`/`PreToolUse`/`Stop`), and `omp` (`before_agent_start`/`tool_call`/`session_stop`) all enforce spec-first writes, anti-tamper, no-ship-under-100, and stop-blocking until every spec reaches fresh `100/100`.


## Closing-the-Agentic-Loop Gate (`agentic_loop.py` + Antigravity/Claude/omp hooks)
- Run `python -B -m unittest discover -s plugins/deepmodebot/skills/deepmodebot/assets/agentic-loop -p "test_*.py"` and `python -B plugins/deepmodebot/skills/deepmodebot/assets/agentic-loop/agentic_loop.py primitives check --root .` to prove `primitives.yaml` path/summary/ADR-supersede checks, ADR `Revisit if` + collision checks, PR contract (`Intent`/`Door`/`Cleanup`/`Why`/`Testing`/`System recap` + Mermaid + orphan cleanup `TODO`s), deterministic `ship-tick` + post-merge `deployCheck`, and SQLite WAL `friction` dedupe + secret redaction + sweep work end-to-end.
- Run `test_antigravity_guard.py`, `test_contain.py`, `test_agents_md.py`, `test_project_setup.py`, `test_self_grill.py`, and `npm test` to prove Antigravity, Claude Code, and `omp` hooks all block `.scratch/agentic-loop/` tampering, incomplete `gh pr create` contracts, unapproved high-risk/`one-way` `gh pr merge`, and stopping after repo edits without `friction file|none`.

## 5-Hour Autonomous Closed-Loop Engine (`autoloop.py`, `deepmodebot autoloop`, `loop.py autoloop`)
- Run `python -B -m unittest discover -s plugins/deepmodebot/skills/deepmodebot/assets/loop -p "test_autoloop.py"` and `npm test` to verify 5-tier priority selection (`REPAIR_BROKEN_GATE -> OPERATOR_STEER -> FRICTION_SWEEP -> ROADMAP_QUEUE -> HIGHEST_VALUE_DISCOVERY`, parking `needs-decision`), per-wave `autoroute.py` + `primitives classify` routing, multi-wave auto-commit + `--auto-push` onto a safe `autoloop/*` branch against a real bare git remote without staging `.scratch/`, 2-attempt pre-wave snapshot rollback + `deferred_after_retry` + immediate next-wave progression, and survival guards (wall-clock deadline, `STOP` sentinel, rival-PID check, API-key-stripped env, tail-only 429/quota detection).
- Live zero-token smoke: run `node bin/deepmodebot.mjs autoloop plan --root . --no-probe-gates --json` and confirm exit 0 with valid JSON wave/route output.
