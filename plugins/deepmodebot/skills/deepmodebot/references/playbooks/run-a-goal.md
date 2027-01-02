# Run a goal

Use when: one goal must be driven to a checkable end without the human. Session scale covers "loop until X", "keep going until green", "going to bed, finish it". Program scale covers "run this whole project", "own this migration until it lands", "be my chief of staff for X", "keep pushing this goal forward across sessions". You own the exit condition. Define done, then drive to it without stopping.
One ambitious run needing a bespoke workflow is the **figure-it-out** technique (`references/techniques/figure-it-out.md`). A queue of work items to turn into merged PRs is Work a queue (`references/playbooks/work-a-queue.md`).

## Pick the scale

| What the user has | Use |
|---|---|
| One task, driven to a completion predicate in this session | Session scale |
| A standing project or long-running goal (multi-day, many stacked PRs, dozens to hundreds of subagents, few human turns) | Program scale |
| Work one agent could finish inside the session's budget | Session scale. It is not a program. |
| A goal to run headless or overnight with no session open | `dmb loop` (Session scale step 3) |
| PRs and issues handled with no session at all | The GitHub App bot |

Headless engines this playbook may use:
- `dmb loop` runs a goal file under headless omp, Claude Code, or Codex until its check passes. Details are in the Self-authoring playbook (`references/playbooks/self-authoring.md`).
- The GitHub App bot (`references/techniques/github-app.md`) polls the user's repos and runs pr-conversation and issue-conversation with no session open.

**Inner-loop-first & signal grouping:** Harden local verification and deterministic checks before scaling outer-loop automation (automating a sloppy inner loop multiplies slop). Group related incoming bug reports or signals in the coordinator before fanning out workers so shared root causes are solved once instead of duplicated.

## Session scale

One task, one session, one completion predicate.

1. Start the Deepwork ledger (`dmb start`) and state the exit condition as a checkable predicate before the first iteration (tests green, repro fixed, all N PRs merged, pixel-diff zero). Write down the command or check that evaluates it.
   Audit the repo's inner loop first (`dmb loop audit .` or `references/techniques/inner-loop.md`) so the predicate pairs fast static checks with behavioral proof and cannot pass via inline suppressions, swallowed errors, or weakened configs.
   If the goal enters a complex domain or depends on an unverified customer spec, run **sme-review** (`references/techniques/sme-review.md`) before looping; send a **questionnaire** (`references/techniques/questionnaire.md`) for unresolved P0/P1 domain questions instead of optimizing against a flawed spec.
   For multi-item or "all / every" goals, first list the requested IDs in goal frontmatter (`requirements: import, search, export`). Map each to `inventory` in one `manifest` JSON per `references/full-scope.md`. Run `dmb loop check <goal.md> --json`; `dmb loop manifest` alone cannot detect an omitted request. Set `sme_gate: "required"` when expert review is needed.
   Done when `dmb start` is initialized, the predicate, its inner-loop checks, and its command are written down, one run shows the current state, and any complex-domain spec is SME-cleared.
2. Start a decision trail per the **show-me-your-work** technique (`references/techniques/show-me-your-work.md`), and log active hypotheses, probes, and pivots with `dmb note`.
   Done when the trail file exists and its absolute path is printed.
3. Pick the wake mechanism:
   - An event to watch (CI, a merge, a ref advancing) → a background shell job that blocks on it (`gh pr checks <pr> --watch`, `gh run watch <id>`, with `timeout: 0` in omp or background command/task in other harnesses); its result auto-delivers. Add a time-based heartbeat fallback via the harness's scheduler (Antigravity `schedule`, Claude Code `/loop`) or a background sleep (`sleep 3300` on POSIX, `Start-Sleep -Seconds 3300` in PowerShell).
   - No event → a fixed-interval heartbeat using the harness's scheduler (Antigravity `schedule`, Claude Code `/loop`) or a background sleep (`bash` `sleep` with `timeout: 0` / `timeout: 3600` in omp; PowerShell `Start-Sleep` on Windows), sized to when the result is worth re-checking.
   - Unattended across sessions, from a script or CI, or in another harness → select the smallest benchmark-proven model tier (`skill://agent-harnesses/references/delegation-efficiency.md`) and pin it in `harness_args` before iteration 1.
     Add optional `escalate_after` + `escalate_harness_args` to promote to a stronger model after repeated failures, `fallback_harness_args` to switch to configured fallback args on quota or persistent 429s (cross-family in `omp`; sibling model in `claude`/`codex`), and `checkpoint_every` for an explicit checkpoint after N failed iterations (exit 6).
     Run `dmb loop run <goal.md> [--sprint N]` (`dmb loop run` targets `omp|claude|codex`; `manifest`/`audit`/`check`/`status` are harness-agnostic) with `max_cost_usd`, `cooldown_seconds`, `rate_limit_retries`, and `quota_wait_minutes` (waits out usage limits). After a crash or reboot, `dmb loop resume` continues every interrupted run in the project. Use `dmb loop status <goal.md> [--json]` (or `dmb resume` when picking up a Deepwork session) to inspect sprint progress, deferred slices, SME gates, and the exact resume command from `latest-summary.json`.
     Add `--hours 5` to `run`, `improve`, or `supervise` to stop admitting workers after five elapsed hours. Resume retains the original deadline; `--fresh` starts a new window. Running workers are not interrupted. `time_window` (exit 2) is distinct from success and the cost or iteration limits. With a window, `improve` repeats its three stages unless a cycle count was also set.
   - Interactive in one session → the harness's native `/goal` with the predicate's command named in it. Details: `references/playbooks/self-authoring.md`.
   - Done when the wake job, `dmb loop` run, or `/goal` is armed and its id or command is in the trail.
4. Each iteration: make the smallest change the evidence justifies, run fast static checks first, and evaluate the predicate via `dmb prove` without adding inline suppressions or symptom guards.
   Done when the inner-loop checks and `dmb prove` / the predicate's command have run on the changed code.
5. Advanced → keep it and commit it. Didn't help → discard it. "Might help" belt-and-suspenders gets reverted, not left to ride.
   Done when the iteration's change is either committed or reverted, and `git status --porcelain` shows nothing left from it.
6. Sequence the work into verifiable units, verifying each before the next instead of batching checks at the end (`references/principles/sequence-verifiable-units.md`).
   Keep all requested outcomes in one manifest (`references/full-scope.md`). Omit `active_sprint` and `--sprint` by default. After each passing slice, immediately implement the next missing behavior. A blocked dependency does not excuse skipping independent work.
   Use `--sprint N` only for an explicit checkpoint. `dmb loop manifest check` tests sprint readiness; `dmb loop check` and `run` exit 6 if later slices remain after passing, inventory is unresolved after active slices pass, or SME approval is required. Honor real SME boundaries and caps. Resume from `dmb loop status` after resolving the dependency.
   Close only after every request has evidence, all slices pass together and the top-level check exercises the user workflow. A checkpoint is not completion.
7. Own mid-run discoveries that support the goal: broken skills, related bugs, flaky verifiers, review noise, tooling failures, orphaned follow-ups, fixable drift. Fix them yourself, out-of-band fixes kept separate from the main change (on their own branch and PR). Return to the predicate after each side fix.
   Done when each discovery has its own branch and PR, and the next iteration is back on the predicate.
8. Checkpoint every iteration in the trail: one row for what changed and whether the predicate moved.
   Done when the trail has one row per iteration run.
9. Plateau → log the pivot with `dmb note --pivot`, change approach, and keep going; a plateau is not a stop.
   Done when the trail and `dmb note` record the pivot and the next iteration tries a different approach.

## Persistent supervision

For a technical prerequisite with a protected acceptance check, use `{"id":"build","status":"blocked","evidence":"compiler unavailable","unblock":"restore the pinned toolchain","resolve_by_slice":"build-smoke"}`. The named slice must already exist. The check must prove the actual prerequisite. The supervisor never executes `unblock` text. Each evaluation reopens the item if the check fails. Leave the link off for approvals and credentials. Pending items and required specialist reviews still stop delivery.

The supervisor searches tracked code and docs for the failing slice and diagnostic terms. `loop replay` records file and line leads, prior tactics, target requirements and the measured outcome. `slice_verified` is not `goal_verified`: finish the joined check. Without an explicit `stall_after`, three unchanged attempts allow one independent probe when sources were found, or a rotation through up to twelve failing slices. Explicit limits still win.

For external research set `DMB_PUBLIC_RESEARCH_QUERY` to the exact public query before launch. Only that query goes to search, not project names or logs. Preview with `dmb research search --auto-route --query "public terms" --read --json`. This requests up to eight public documents, following at most two citation levels through GitHub READMEs, arXiv HTML and OpenAlex abstracts. Inspect `reading.evidence` for the source, parent, depth and excerpts. Labels are word-based leads, not verified claims. Test the proposed benefit and the limitation against the real caller before applying a change. Empty or quarantined results establish nothing.

When the user authorizes unattended work, use `dmb loop supervise goal.md --background` instead of relying on the conversation to resume. First copy the original request into the goal body, assign stable `requirements:` IDs, map every ID in `manifest` inventory and provide a separate `check:` for the entire workflow. Protect the evaluator files. Do not select a sprint or reuse a session. Use `--dry-run` before dispatch. Without `--background` the supervisor runs in the foreground.

`dmb loop status goal.md --json` shows the current run. Worker success is not delivery. The supervisor rechecks the manifest, joined workflow and configured holdouts, rotates tactics on stalls and stops at explicit limits, unresolved approvals or inventory blockers. The watchdog can restart its own interrupted supervisor up to three times. After a host restart use `dmb loop resume`. `dmb loop cancel goal.md` requests a stop at the next worker boundary, not an immediate kill. `--fresh` deliberately discards interrupted progress.

`dmb loop replay goal.md` prints the last 128 local strategy trials, including unmet IDs and reported usage. To allow promotion, set `strategy_validation: validation.md` in the goal and run that separate supervised goal with its own manifest and joined check. The optimizer reads its frozen replay at launch; it does not spend extra worker calls. A tactic must win matched failures in two target runs and on the independent goal. Without that evidence it can be tried but not promoted. A regression or premature success rolls back the promoted tactic. Only worker instructions change, never the evaluator.

Comparisons require the same starting workspace fingerprint, worker settings, recovery state and failing checks within each pair. Both workers must report cost, tokens and peak RSS. Missing measurements disqualify the pair. This compares recorded attempts, not fresh sandbox runs or model weights.

A worker interrupted before reporting cost leaves a capped goal with an unknown balance. Supervision rechecks the goal but won't dispatch another worker against that balance. Review billing before authorizing a new run.

## PR delivery goal

When the user authorizes one PR to land, add all four fields to the fixed goal: `delivery_repo: owner/repo`, `delivery_head: feature-branch`, `delivery_base: main`, and `delivery_workflow: test.yml`. Use a new same-repository feature branch, keep its local ref after merging, and name an existing workflow that runs on pushes to the base branch. The ordinary `check` remains the local acceptance command. The delivery fields do not grant push or merge authority.

Local green is not completion. Push the verified head and open the PR, then run the review, panel, and required checks from Opening a PR. Fix failures on the same branch and reverify each new head. Wait on the exact-head CI job instead of repeatedly asking the model to check it. Merge only the reviewed head, then watch the base-branch workflow at the merge commit. A red trunk run is incomplete; diagnose it rather than accepting a previous successful run.

`dmb loop check <goal.md> --json` reports `stage: delivery` after local checks pass if the branch has not landed and passed its trunk workflow. Use this command as the completion check in interactive omp `/goal`; in unattended mode the supported `dmb loop run` harness owns the check. The goal and GitHub state let a new session resume without opening a duplicate PR. On an explicit hold, missing authorization, or an exhausted cap, preserve the current PR and report it as incomplete.

## Program scale

You run the program, never the code. Decide which agent does each piece, then check what each produces.

Work two tracks at once: the tactical one (land the next unit) and the strategic one (change the environment so the unit after it goes better).

1. Keep program state in one tracker file a cold-start coordinator can find: units, owners, agent ids, PRs, heads, verdicts, follow-ups.
   - The file is `$(git rev-parse --git-common-dir)/omp-resume/<program>-notes.md`, or `<root>/.scratch/<program>-notes.md` when the harness cannot write `.git` (such as Codex's sandbox, per `references/contain.md`). Never a session-only store (`local://`). Print its absolute path.
   - Spawn workers only with `task`. No hand-rolled polling loops. Workers talk to each other directly as coworkers (the **coworkers** technique, `references/techniques/coworkers.md`); you don't relay between them.
   - Keep durable knowledge in a **wiki** beside the tracker (`.../omp-resume/<program>-wiki/`), or in the shared wiki the repo or user already keeps, following its conventions. `index.md` lists every page with a one-line summary by category.
   - Each other page covers one thing (a decision, a recurring problem, a subsystem, a user preference) and links its neighbors. Pages cite sources (issues, PRs, commits, worker reports) and never copy them.
   - Write wiki history, not the present. Date every claim ("2026-11-11: chose X because Y"), pin code claims to a commit (`owner/repo@sha`), and supersede an old claim with a new dated one instead of rewriting it.
   - When you learn something durable, update every page it touches and the index. Before a decision, read the index and the pages it names.
   - Done when the tracker file and the wiki's `index.md` exist and both absolute paths are printed.
2. Assign one owner per PR. The owner is the only writer of its branch and carries it from build to merge; only it pushes, rebases, or retargets. Closing or retargeting a base PR orphans every PR above it, so the owner does that only on your call.
   You never author or edit code. Conflicted merges, chain rebases, and fixes go to owners. Each owner self-reviews with the **pr-review** technique (`references/techniques/pr-review.md`) in local mode before each push, triaging its findings with its other review comments and reporting the review line.
   Done when every open PR has exactly one owner in the tracker.
3. Isolate owners. Subagents share one workspace, so give each owner its own `git worktree` at `<root>/.worktrees/<branch>` (inside the repo, git-excluded; never a sibling or temp folder, per SKILL.md "Contain the work") and exclusive file ownership. Name the paths it may and may not write. Worktrees still share one `.git`, ports and databases:
   - Create worktrees one at a time; parallel `git worktree add` from a remote-tracking ref collides on `.git/config`.
   - Push with an explicit refspec (`git push <remote> HEAD:refs/heads/<branch>`), never `-u`, which also writes `.git/config`.
   - A relative remote URL resolves against the directory the push runs in; push from the main checkout.
   - Give each owner its own dev-server port and database.
   - Done when the tracker lists each owner's worktree path, port, and database, and no two owners share one.
4. Give each independent task a fresh worker whose kickoff carries everything it needs: file/report paths and brief summaries for upstream reports it depends on (pass paths instead of pasting large dumps, per `references/principles/guard-the-context-window.md`), plus the team roster (every coworker's agent id, role, and files owned).
   Done when every kickoff names its upstream report paths and the roster.
5. Write every kickoff with: goal, selected model tier and effort (`skill://agent-harnesses/references/delegation-efficiency.md`, never defaulting routine slices to flagship `L`), the evidence that proves done (a command and its expected output, a `verify-<app>` check, or an artifact), allowed and forbidden paths, and the hard stops (SKILL.md Autonomy). Can't name the evidence → the unit isn't scoped yet.
   Done when every kickoff names its model tier, its proof, its allowed and forbidden paths, and the hard stops.
6. Start with one unit. Take it through kickoff, owner, verifier, and landing before fanning out, so a kickoff flaw costs one agent, not fifty. On near-identical cheap units, the first unit is that test.
   For customer-facing or complex-domain programs, group units into **incremental sprints**: land Sprint 1 (smallest end-to-end slice), run **sme-review** (`references/techniques/sme-review.md`), and get human SME or customer feedback via **questionnaire** (`references/techniques/questionnaire.md`) before fanning out Sprint 2+.
   Done when the first unit (or Sprint 1 feedback slice) has landed or been dropped with a reason, and each kickoff flaw or domain gap it exposed is fixed before fanning out.
7. Fan out within quota and rate limits: default **3-5** concurrent workers on a single subscription, scaling up toward ten only when split across accounts/model families or higher-tier quotas. Start the next as each finishes instead of bursting cold spawns. Pass file/report paths rather than pasting large context (`references/principles/guard-the-context-window.md`). Add a sub-coordinator only when one area has many parallel workers; max three levels: you, sub-coordinators, workers.
   Done when concurrent workers fit the active rate/quota budget and every remaining unit is running or done.
8. When new work needs a worker's checkout, uncommitted changes, or running process, message that worker (`write agent://<id>` in omp, `SendMessage` in Claude Code, `send_message` in Antigravity) or spawn a fresh worker pointed at its worktree/branch. Never message a worker just to check on it.
   Done when the tracker shows the new work under the worker holding that state, or under a fresh worker on its worktree.
9. Give every PR a **panel** (`references/techniques/panel.md`): exactly three verifiers who did not author it, default `task` agents that can prove real behavior, using different authorized model families when available. All three valid responses are required; at least two must pass.
   The owner merges only on a panel pass at the current head. That pass includes a pr-review round in PR mode on the current head with no P0/P1 open and every P2 fixed or dismissed with a reason; the review is evidence, never a substitute for the panel's live proof.
   Done when every merged PR has a panel pass and a pr-review line at its merge head in the tracker.
10. Supervise by artifacts. Read the diff or artifact, not only the summary. Green CI is an input, not a verdict; behavioral work needs more than a type check. A new push needs a new verdict and a new pr-review round.
    Sample each sub-coordinator's kickoffs while its workers run and fix its instructions when one fails. The same pr-review finding class on two or more PRs → hand it to a worker running the **correct** technique (`references/techniques/correct.md`) for a lint rule, type, or test.
    Done when every verdict in the tracker names the diff or artifact you read at that head.
11. Send back work that drifts from scope or grows past the ask; keep only fixes that block the program, park the rest as follow-ups.
    Done when every out-of-scope change is out of its PR or parked as a follow-up in the tracker.
12. Check live PR state before reporting it: `gh pr view <pr>` and `gh pr checks <pr>`, not a worker's last report. Account for every spawned worker as done, replaced, or absorbed.
    Done when every PR you report matches a `gh pr view` and `gh pr checks` run just before the report, and every spawned worker is marked done, replaced, or absorbed.
13. Stop or replace a worker that stalls or loops, judged by pushes and PR activity, not status text. Distinguish rate-limit/quota failures from bugs: on 429 or quota exhaustion, throttle concurrency, back off, or rotate model family (`skill://agent-harnesses/references/delegation-efficiency.md`) instead of respawning into the same limit. Otherwise retry by cause: smaller scope after a context limit, same kickoff after a dropped connection, a different model after a tool error. After two retries, drop the unit and replan around it.
    A stopped worker that returns late: check its result against the PR's current state and hand unique findings to a fresh worker.
    Done when no running worker has gone an hour, or the interval you set for it, without a push or PR activity, and no unit has had a third retry.
14. Strategic track. Before each new unit, ask what change to the environment would make it and later units go right by default, and hand that to a worker as its own unit.
    Candidates: tighter inner-loop checks (`references/techniques/inner-loop.md`), narrower interfaces, a lint rule, type, or test (**correct**), a pre-commit hook (`references/techniques/pre-commit.md`), a git guard (`references/techniques/git-guardrails.md`), a `CODING_STANDARDS.md` rule the reviewer enforces, or data the agents lack (dev-server logs teed to a file, a test database, browser access).
    No workarounds. A deviation from the repo's conventions gets fixed before more feature work lands on top of it.
    Done when each new unit has an environment change dispatched as its own unit, or a tracker note that none applies.
15. Run the **retro** technique (`references/techniques/retro.md`) on about one in five finished workers, the ones that failed, stalled, or needed a retry first, reading the worker's transcript (`history://<id>` in omp, or the harness's saved transcript / `.scratch/` run logs elsewhere). Decide which candidates to pursue yourself and dispatch them as units; file the rest.
    Done when the tracker lists each sampled retro and marks each candidate it produced dispatched or filed.
16. A chunk too big for one PR goes through the Spec playbook (`references/playbooks/spec.md`), then Tickets (`references/playbooks/tickets.md`), then Phased build in build mode (`references/playbooks/phased-build.md`), with this playbook still owning the workers.
    Done when the chunk has a spec, tickets, and an integration branch with an owner in the tracker.
17. Schedule the recurring work: a wiki lint (contradictions, orphan pages, missing links, claims newer sources overtook), a sweep of open PRs and issues, and two standing self-healthchecks (periodic transcript friction scan + token/waste audit) that stay quiet when there is nothing actionable to propose.
    Use the harness's scheduler if it has one; otherwise a background heartbeat job as in Session scale step 3. Recurring work that should outlive this session goes in the final report as a proposed schedule (cron or Task Scheduler running `omp -p @<prompt file>`, or the harness's equivalent) for the user to enable.
    Done when each recurring job is scheduled with its id in the tracker, or listed in the final report as a proposed schedule.

## Gates

Both scales:
- Stop only when the completion predicate is met (session scale step 1; at program scale, the goal's acceptance criteria), or on a genuine dead end (surface it rather than spin).
- Never relax the predicate to declare victory.
- Continue until the acceptance check passes or a real blocker stops progress. Honor explicit budgets; do not invent cost or iteration limits. Pass paths instead of inline dumps, reuse warm workers, and back off on 429 or quota responses instead of repeating calls.
- Use the main skill's Route Step 0 at goal kickoff. During execution, decide and log reversible product and design calls yourself. Checkpoint slices that need user-only access or authorization and continue the others. Report unresolved blockers together.
- Push and open independent PRs as each is ready. Review and CI on one branch must not hold up the others. Merges need a panel pass and go through `references/playbooks/shipping.md`.

Program scale also:
- Merging needs a **panel** pass (`references/techniques/panel.md`) at the current head plus a pr-review round on that head; landing goes through `references/playbooks/shipping.md`. A clean review never waives live proof, and a P2 doesn't block once it has a recorded dismissal.
- Two failed retries on a unit → drop and replan, don't retry a third time.

## Evidence

Session scale:
- The exit condition and the check that evaluates it.
- Iterations run (trail link and `latest-summary.json`, including `scope` sprint/inventory/SME telemetry when a manifest is configured), what landed, what was discarded and why.
- Side fixes made and where they live.
- Final predicate state, shown by running the check.

Program scale:
- What landed against the goal.
- Each PR's live state and verdict, with its link and the pr-review technique's review line.
- Repeated pr-review finding classes routed to **correct**, and the guardrail each produced.
- Environment changes made on the strategic track, and the retros sampled with what each produced.
- The wiki's path and the pages added or superseded.
- What was dropped and why; parked follow-ups.
- Every worker accounted for.
- Decisions made on the user's behalf, each with how to reverse it; anything still waiting on the user.
