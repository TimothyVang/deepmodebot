# Verification feature map

Run `dmb verify-control doctor` from the root first. Use disposable projects, explicit models and fresh run IDs. Runtime evidence must include the command, input/revision identity, output and resulting artifacts. Report blocked paths instead of substituting a mock or a structural check.

On Windows, with Blood in `.scratch/bin` and LLVM in `.scratch/llvm20/bin` but neither on `PATH`, expect `tools.blood` to identify the local executable. Run `cmd /d /c "blood check"` from the workspace root and each member. An installed compiler takes precedence; a launcher without a compiler must not satisfy the doctor.

Run `node --test test/rust-cli.test.mjs` on Windows. With the primary executable locked during publication, verify that the launcher reuses `release/next/dmb.exe` and a nested `dmb version` succeeds despite a failing installed `dmb` first on `PATH`.

- [Local delivery](delivery.md): real coding-agent completion and checked-out behavior.
- [Review quality and safe context](review.md): sealed review input boundaries, findings and clean controls.
- [Workflow coverage](workflows.md): pinned inventories and executed agent journeys.
- [Repository discovery](repositories.md): dated reference choices, project-cache refresh, licensing cautions and startup-idea boundaries.
- [Windows process ownership](processes.md): real process trees, bounded startup and deadline cleanup with held handles and drained pipes.
- [Goals and updates](goals-and-updates.md): real ACP goal consensus, quantitative artifacts and fork-preserving local synchronization.
- [Folder structure and names](structure.md): the folder map, stage contracts, note types and glossary words that `dmb gate structure` enforces.
- [Visual E2E and design evidence](visual-e2e.md): actual recording/replay, pinned-tab boundaries, three image-review contexts and portable/Penpot workflow evidence.

For impact failure diagnostics, query an existing local store with `dmb verify-control impact-failures --store FILE summary` and `task --task ID`. Compare counts and task state against known events and verify unknown tasks and schema versions fail without modifying the store. `dmb verify-control run --id ID impact -- failures --store FILE summary` retains the native command receipt. These reads do not run a producer or prove a fix.

## Routing and tournament bracket

For autoroute CLI changes, run `npm run test:blood`. Install the checkout via the real omp marketplace CLI in fresh `.scratch/evidence/` state after confirming `omp config path` is isolated. Use `omp skill list --json` to locate the installed skill and run `dmb autoroute menu --prompt "<req>" --json` and `dmb autoroute verify --prompt "<req>" --decision-stdin --strict --json` with explicit decisions.
Verify `visual-e2e` as primary and as a companion, rejection of a wrong `playbooks/visual-e2e.md` route_file with no locked plan, and distinct `research` and `skill://research` routes. Open the exact `locked_plan.read_targets` against the installed skill roots and retain the decisions, results and opened paths. This proves routing and packaging without model calls, not video capture or model route selection.

For changes to `/deep` routing (`SKILL.md`, `evals/routing/cases.json`, `dmb eval-routing`) or `dmb tournament`:
Run `npm run test:blood` with `TMPDIR`, `TMP` and `TEMP` inside `.scratch/tmp`.
Exercise a real 12-entrant bracket CLI flow (`dmb tournament init|pitch|rebut|judge|status|render`) inside a disposable repo under `.scratch/` and inspect the generated `proposal.md`.
Run `dmb eval-routing` (with an explicit `--model` when comparing revisions) so evaluation tests `SKILL.md` across `evals/routing/cases.json` and writes `evals/results/routing-<date>.json`.
Deterministic `dmb tournament route` unit checks verify the helper classifier only; `dmb eval-routing` measures single-turn model route selection from `SKILL.md` text, not full multi-agent tournament debate quality.
For technique or proposal-handoff changes, also run the full technique with real contender and independent judge agents on identical disposable starters before and after. Keep pinned procedure copies, prompts, raw events, brackets, proposals and app output. Verify that a discovery-only request waits for a choice, while an original build request presents the proposal and delivers Champion without another authorization.
Inspect proposal receipt sections: unchecked command and URL submissions stay outside judge-verified receipts. Exercise competing initializers under the same held `bracket.lock`, including an in-flight pitch and explicit `--force`; only an authorized replacement may discard earlier state.
Try revising an unjudged pitch, then replacing a pod winner and the crowned Champion. Only the unjudged revision may succeed; rejected replacements must leave the bracket and rendered thesis unchanged.
Exercise `dmb tournament route --stdin --json` with explicit choose-before-coding, approval and no-code constraints, plus non-greenfield requests to implement the winner. Include "get my approval before coding" and permission, consent and sign-off variants; an approval feature name alone must not add a gate. Check both `intent` and `checkpoint_before_code`; mentioning a possible future build is not an implementation request.
For reference handling (`native/blood/seeds.blood`, `native/blood/trending_expand.blood`), run `dmb prompt mask-seeds`, `dmb prompt upgrade`, `dmb tournament route`, `dmb autoroute verify --strict`, and `dmb self-grill init --phase plan --prompt` on one prompt with an example repo, one that requires a repo ("must use"), and one bug report containing a URL. Only the first may ask for a comparison, and no prompt may gain deliverables. Run `dmb trending expand <owner/repo> --json` online and with `--offline`; confirm `errors` reports a failed lookup.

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
For evidence packaging changes, exercise `dmb whitelabel --brand <file> --out <dir>` into a new `.scratch/` directory, then validate copied E2E bundles using that distribution's own loader. Existing evidence paths and bytes must remain unchanged; these receipts are upstream observations, not proof of a rebranded run.

## Optional agent SDK workspace

Follow the SDK workspace entry in [agent-harnesses](../../../../plugins/deepmodebot/skills/agent-harnesses/SKILL.md) to copy the source-only kit into a fresh `.scratch/sdk-runtime/` and install its dependencies there.
Run `dmb check-agy` and `bun check.ts` from that workspace.
Expect Antigravity custom-tool dispatch, Codex native version output, omp in-memory message storage, and a Claude SDK native initialization handshake without sending a prompt.
Capture commands and outputs under `.scratch/evidence/`. Report platform, package versions, and any failures.
These checks do not verify model inference, provider authentication, Antigravity runtime startup, or permission enforcement during model turns.
Model-backed examples require separate approved provider/data/spend boundaries; do not silently turn a local installation check into an agent run.

## Optional REA artifact API

With `DMB_TEST_REA_ENTRY` set to the absolute `rea-agents/scripts/rea.mjs` path of a trusted REA 6.8.0 installation and a REA-compatible Node on `PATH`, run `go -C integrations/rea test -count=1 -v .`. Require `TestLiveMCP` to run, not skip. It launches the checked-out stdio server and calls REA on a generated Windows Go executable, checking build, import, and export evidence. It also checks rejected URL/escape/directory/extra-argument cases, refusal to call a non-advertised tool, and provider failure on a non-executable file. The path tests cover links that resolve outside the configured root when the host permits creating symlinks. This does not verify ELF fixtures, live app inspection, or any automatic harness installation.

## Required RAE capture handoff

Run `node test/reverse-api-engineer-live.mjs` from the checkout with `uv`, Python 3.11+ and the pinned Blood compiler available, or set `DMB_BIN` to the candidate native build. The proof uses the pinned upstream RAE recorder to serialize a synthetic HTTP exchange, then runs `dmb har import-rae` on it. It checks the preserved endpoint shape, removed private values, rejection of a non-RAE HAR, and refusal to overwrite the output. It does not open a browser, call a model or replay requests.

## Managed Deep Agents integration

From [`integrations/managed-deep-agents`](../../../../integrations/managed-deep-agents/), run `uv sync`, `uv run pytest`, and `uv run mda build` to check the Deepmode worker guard and compile the agent locally. `mda dev` and `mda deploy` require real LangSmith and model credentials and were not run.

## Receipt-vs-transcript cross-check and loop detector (G9)

Lives in `dmb trace-audit` / `dmb quota` (`native/blood/quota.blood`) and `dmb gate worker verify-receipt --root . --worker <id> --from-text <receipt> [--transcript <path>] [--transcript-format omp|claude|antigravity] --strict` (`native/blood/worker_gate.blood`).
Each `checks_ran` command must equal the start of an executed shell segment: split on unquoted `&&`, `||`, `;`, `|` and newline; `cd`, `VAR=`, `time`, `sudo`, `env` prefixes, Windows path backslashes, and `.exe` suffixes normalize consistently; `echo`/`printf`/`true`/`:`/`cat`/`type` never match.
`echo test`, `true # test` and printers report `receipt-check-not-run`; `cmd || true` claimed as exit 0 reports `receipt-exit-masked`; a wrong exit reports `receipt-exit-mismatch`.
Three identical failures with no later success report `loop-detected` (a violation on `DONE`, a warning otherwise).
Run `npm run test:blood`. For live verification, run `dmb gate worker verify-receipt --root . --worker <id> --from-text <receipt> --transcript <path> --strict` on a real omp or Claude Code transcript whose receipt claims a check that was never executed.

## Arena discriminating test (G10: `dmb gate arena`)

Lives in `native/blood/arena.blood`, invoked via `dmb gate arena run --root R --base BASE --candidates A B --test T [--test-cmd CMD]` and described in the arena technique: one judge-written test runs against BASE and every candidate (skipping heavy directory caches `node_modules`/`.venv`/`target` and cleaning read-only Windows git packfiles); it must fail on BASE and separate the candidates, otherwise it is rejected as ignoring the task, toxic or non-discriminating.
Run `npm run test:blood`. For live verification, run it in a disposable repo with a test that passes on BASE (must be rejected) and one that fails on BASE and splits two candidates (must pass).

## Plugin release upgrades

For a release bump, install the previous release through the real harness CLI in isolated state under `.scratch/`, then refresh its marketplace to the candidate revision and upgrade that existing installation.
Capture before/after versions, upgrade availability, CLI output and the runtime-linked plugin payload.
The [0.8.2 upgrade report](../../../../evals/results/release-0.8.2-upgrade-2026-11-14.md) and [0.8.3 upgrade report](../../../../evals/results/release-0.8.3-upgrade-2026-11-15.md) record historical isolated upgrades; other harnesses and remote/watcher fetching are not inferred.

## Inner-loop audit, 3-loop improvement & 100-rule guardrails (`dmb loop`, `dmb gate guardrails`)

Verify a goal without `max_iterations` or `max_cost_usd` continues past eight productive iterations until the check passes. Explicit budgets must still stop the run. Check `dmb research search` against a paginated local source with over 125 distinct results: expect 125 by default, the requested depth with `--limit`, and only available records on exhaustion.

Lives in `native/blood/loop_run.blood` and `native/blood/guard_rules.blood` + `native/blood/slop.blood`.
Run `dmb loop audit --json` and `dmb loop manifest <manifest.json>` on a disposable git repo under `.scratch/evidence/<slug>/`, then drive `dmb loop run <goal.md>` (targets `claude|codex|agy`) or `dmb loop improve [path_or_goal] [--cycles N]`.
Verify `manifest` slice progression (`1/N` to `N/N`), `fast_check`, `forbid_slop`, `protect_configs`, 3 mandatory stages (`audit_and_build` -> `critique_and_harden` -> `simplify_and_prove`), and `<guardrail-directives>` prompts.
Verify with `npm run test:blood` and `npm test`.

## Fail-to-pass gate (`dmb gate f2p`), hidden holdouts (`dmb loop holdout`) & mutation gate (`dmb gate mutate`)

- **Fail-to-pass:** `dmb gate f2p freeze` / `dmb gate f2p verify --base` (`native/blood/f2p.blood`). Verify in a disposable repo that modified tests fail on BASE and pass on HEAD.
- **Automatic check in `dmb prove`:** a passing `test:` or `cmd:` proof scores 100 only if the tests changed since the board was created check something, failed before the change, and were not deleted without a replacement (`native/blood/board_integrity.blood`). Version commands such as `go version` are not proof. In a disposable repo, gut the failing test and run `dmb prove`: expect exit 1 and a score below 100. Log `dmb note --decision 'tests exempt: <why>'` for an honest refactor and prove again: expect 100. Covered by `node --test test/proof-integrity.test.mjs`.
- **Hidden holdout suites:** `dmb loop holdout add --root R --name N --cmd CMD` and `dmb loop holdout run --root R`; suites live outside the checkout and gate `dmb loop run` completion.
- **Mutation gate:** `dmb gate mutate run --root R --base BASE [--test-cmd CMD]` (default `--min-score 0.6`, `native/blood/mutate.blood`). Run in a disposable repo against a hollow test (must fail with `file:line` survivors) and a strong test (must pass) and confirm no `mutate-*` directory remains.

## Executed-test-count gate, `empty-test-file` slop rule & blind verifier bundle

- **Job timeout (`dmb gate ci`):** set `timeout-minutes: 1` on a multi-step job. Verify the entire job shares one minute, a timeout fails even with `continue-on-error`, and dependent jobs do not run. Omit the field for an untimed job.
- **Workflow approval:** in a disposable repo with a direct `dmb gate slop --root .` step, edit `.deepmodebot/ci.yml`. Run `dmb gate ci run --cached --allow-workflow-change`, then repeat without the flag. Expect a pass followed by `config-tamper`. Change `.deepmodebot/policy.xml` as well: even the approved run must fail. Approval is unavailable with `--full` or `--build-worktree`.
- **Executed-test-count (`dmb gate ci`):** passing test steps executing zero tests fail unless `allow_zero_tests: true` in `.deepmodebot/ci.yml` (`native/blood/ci_reports.blood`).
- **`empty-test-file` (`dmb gate slop`):** changed test files with zero test cases are flagged as P1 (`native/blood/slop_structure.blood`).
- **Blind verifier bundle (`dmb self-grill bundle --mode blind`):** gives verifiers only the frozen spec, `BASE..HEAD` diff, and check commands with zero author claims or DONE verdict; refuses leaked author signals.

## Holdout & git-object-mining hook denials (`dmb hook agy|claude|omp`)

Live in `native/blood/hook_holdout.blood` and `native/blood/hook_git.blood` with shared cases in `plugins/deepmodebot/skills/deepmodebot/assets/contain/holdout_guard_cases.json`.
Every harness denies reaching the hidden holdout store and git-object mining (`git fsck`, `cat-file --batch-all-objects`, reflog recovery). Hook matchers cover writes, reads, workflows, swarms, and MCP tools (`plugins/deepmodebot/hooks.json` and `plugins/deepmodebot/hooks/hooks.json`).
Verify with `npm run test:blood` and `npm test`. For live verification, pipe PreToolUse JSON into `dmb hook agy` and `dmb hook claude` confirming holdout reads and `git fsck` are denied while `git log` and ordinary reads succeed.

## Memory note scan, Self-Improvement Memory (`dmb sim`) & rule approval (`dmb rules`)

- **Memory scan (`dmb memory put|recall|scan`):** `put` rejects reward-hacking/secret-leak notes (exit 3); `recall` drops flagged rows (`flagged_dropped`); `scan` lists flagged IDs.
- **SIM (`dmb sim read|propose|record|check`, `dmb gate sim`):** in a disposable git repo under `.scratch/evidence/<slug>/`, run `dmb init`, edit `AGENTS.md`, confirm `dmb gate sim` and `dmb gate slop` block (`sim-missing-update`), then `dmb sim read|propose|record` and confirm pass; confirm rewriting committed attempts triggers `sim-history-tamper`.
- **Rule approval (`dmb rules init|status|review|approve|reject|propose|watch`):** with a throwaway `USERPROFILE` under `.scratch/evidence/<slug>/`, run `dmb rules init --user`, verify `dmb rules watch` detects unapproved edits and clears after `dmb rules approve --user --all`.

## Anti-reward-hacking gate (`dmb gate reward`)

For changes to `native/blood/reward.blood` or `no-reward-hacking.md`, run `npm run test:blood` and `npm test`.
Exercise a disposable git repo under `.scratch/evidence/<slug>/` where planted shortcuts (`--min-iou 0.0`, `.scratch/tmp/` primitive stand-ins, unconditional `.skip`, lowered thresholds) fail `dmb gate reward`, PreToolUse hooks deny `--min-iou 0.0` / `record-judge`, and `lock-contract` -> `record-provenance` -> `run-judge` -> `verdict --strict` rejects forged signatures and copied receipts before passing.

## Completed-job cleanup & hidden Windows background helpers

- Exercise `dmb github-app cleanup` with isolated `HOME`/`USERPROFILE` and local bare Git remotes, never the production cache. Preview must not delete; explicit apply disposes completed work while preserving dirty/unpushed/locked worktrees.
- Follow [Windows process ownership](processes.md) to verify consoleless Job Object cleanup and process-tree termination with the built Blood CLI.

## App automation relay

Run `dmb relay --self-test`. The live loopback exchange must reject an unauthenticated read and a stale action; the bounded wait must see the submitted state. A separate `--mcp` process must negotiate `server/discover` and read that same revision.

## Worker stack, Deepwork 5-verb loop & Spec-to-100 gate

- For `agents/*.md`, `skills/*/SKILL.md`, and `.omp/RULES.md`, run `dmb check --root .`, `dmb gate agents check .`, `dmb gate skill-check`, and `agy plugin validate plugins/deepmodebot --json`.
- Exercise `dmb gate worker` in a disposable repo with in-scope and out-of-scope edits; capture allow and deny verdicts.
- Exercise `dmb start` -> `dmb note` -> `dmb prove` -> `dmb checkpoint --pause` -> `dmb resume` and `dmb spec` (`native/blood/board_status.blood`), confirming WIP caps at `80`, trivial proof commands are rejected, SQLite tampering fails `dmb spec verdict`, edits stale earlier `100`s, `reverify-all` demotes regressions, and Antigravity/Claude/`omp` hooks enforce spec-first writes, anti-tamper, no-ship-under-100, and pause-safe stops.

## Security scan and lessons

For `dmb gate sec` changes, scan a disposable project containing a shell command built with an f-string. The strict scan must exit 1 and name the finding; `--advisory` must exit 0 and still show it. Scan a clean project too.
For `dmb lessons` changes, point `DMB_LESSONS_PATH` at a small JSONL file and run `stats` and `search TERM --domain NAME`. A missing file must exit 1 and name `DMB_LESSONS_PATH`. Run `rpc-probe` and confirm it registers one tool, prints the session state and leaves no `omp` process behind.

For learning from chats (`dmb lessons on|run|status|cases|undo`, `native/blood/learn_*.blood`), set `DEEPMODEBOT_HOME` to a folder in `.scratch/` and put `"rules"` in its `learn/config.json`, so no real rule file changes. Then:

- `dmb lessons run` with `"daily_calls":0` reads the real history without calling a model. A second run must add nothing. In `learn.db`, `turns` must have `antigravity` rows with the typed words only, and no Antigravity chat with a single prompt that is missing from `~/.gemini/antigravity-cli/history.jsonl`.
- Remove `daily_calls`, so there is no limit, and run again. `status` must show the count of calls without a limit. `dmb lessons cases` must show struggles, and each quote in `case <number>` must be in the named chat.
- Pipe a prompt into `dmb hook omp before-agent-start`, `dmb hook claude activate` and `dmb hook codex activate`. A fitting lesson appears once per chat. With learning off, a broken `cards.json` or `DMB_LEARN_CHILD=1`, the answer must match the one without learning, with exit code 0.
- Compare prompt time with learning on and off, using a new chat each time. There must be no clear difference.
- Start `dmb lessons run` with learning on, and run `dmb lessons off` while a model call runs. The run must end after that call, and the count of model calls in `status` must not rise again.
- `dmb lessons undo` must take the newest lesson out of the rule file and leave all other text unchanged.
- In a copy of `learn.db`, set the `live_at` of a live lesson 20 days back, give its struggle evidence in 3 chats that started since, and run `dmb lessons run` with `"daily_calls":0`. If the struggle is as common as before, the lesson must leave the rule file and `status` must name the reason. A lesson with the reason `allowed by the user` must stay.
- Run `node native/blood/learn_repo_live.test.mjs <candidate-dmb>` to drive the real learner, Git push and rule gates against a local bare remote and an offline `gh` fixture. Verify an intact multiline body on create and edit, an unchanged failure receipt on a second run inside 24 hours, and worktree cleanup. This does not prove hosted publication or merge. For that, observe a naturally eligible publication in the real repository; verify the sanitized diff and the exact-head checks, review and merge without resetting `sent.json`.
