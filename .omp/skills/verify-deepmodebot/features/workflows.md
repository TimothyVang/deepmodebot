# Workflow coverage

A maintainer can distinguish a documented route from a workflow that an agent actually completed.

## Sub-features

- Pinned upstream inventories account for mappings and explicit gaps.
- Planning, review, architecture and handoff journeys produce inspectable artifacts.
- Bug-fix and feature delivery reuse the outcome corpus instead of a second implementation.
- Collection reruns trusted artifact checks in a fresh `collected-checks-*` directory instead of accepting supplied success flags.
- Every phase's input tree is bound to prepare or the preceding successful capture, rejecting intervening edits.
- Agent and artifact-probe subprocesses scrub credential variables and use project-local temp directories.
- Handoff regression checks reject zero discovered tests, entirely skipped suites and failing tests.

## How to get to it (user POV)

Read `evals/workflows/README.md`, choose a journey and invoke deepmodebot through the installed harness in the prepared disposable project.

## Driving it with dmb verify-control

Preconditions: `dmb verify-control doctor` passes; no real issues, PRs, deployments or credentials are required by the chosen journey.

Run `dmb verify-control run --id workflows-inventory workflows -- validate` to check the inventory and `dmb verify-control workflows-report` to summarize its evidence without Python. To capture a report receipt, use `dmb verify-control run --id workflows-summary workflows -- report`.
Prepare with `dmb verify-control workflows-prepare SCENARIO --id ID --ref COMMIT`, capture with `dmb verify-control workflows-capture`, and collect with `dmb verify-control workflows-collect --id ID --assessment FILE`. The Blood CLI checks captured artifacts during collection. Only the handoff probe uses Python to run the candidate's Python behavior and regression tests on a disposable copy.
For a journey, use explicit models, isolated context, and a fresh run ID. Independently read the resulting artifacts and attach evidence to the assessment before marking a scenario passed.
Inspect the newly collected `checks.json`, its capture and scenario bindings, and its retained evidence. A prewritten passing receipt must not rescue a failing artifact. The independent assessment remains required.
Verify capture `input_snapshot` chains and schema-version-2 result metadata. Older unbound passes remain invalid.
Inspect candidate code before executing probes; environment scrubbing is not a host sandbox.

Run `dmb verify-control workflows-check-live --json --strict` to compare the pinned workflow inventory with live GitHub trees through the logged-in `gh` CLI. Exit 1 means drift; exit 2 means the comparison failed. The check does not refresh the pinned inventory.

Run `dmb verify-control workflows-refresh --out .scratch/workflow-refresh` with a new output directory. Verify that every refreshed row binds to its snapshot commit, new workflows without mappings stay blocked, and a second run at the same path refuses to overwrite the preview.

## Source-backed procedure probes

For changes motivated by video research, attach the affected procedure to an isolated planning request with explicit model and time/usage caps.
Exercise nested delegation without enforceable child limits, an unknown migration outcome at handoff, tenant-scoped request design, load-test write limits, and incomplete integration consent.
Keep raw events, command, exit, and full answer under `.scratch/`; inspect the answer against each intended decision before marking it passed.
These planning probes show instruction following only. They do not prove child cancellation, migration recovery, cloud setup, load capacity, or a productivity improvement.
For compaction-pointer changes, start with only the workflow map loaded and allow local read/write tools. Confirm the raw trace opens Handoff through that pointer and a real checkpoint (`dmb checkpoint`) preserves unknown work without publishing, launching, or pausing.

## Ecosystem routing and bounded goals

Run `dmb eval-routing --cases evals/routing/ecosystems.json --out .scratch/evidence/ecosystem-routes.json`.
Inspect each route and size result; the runner's exit code alone does not assert every route matched.
The cases cover tool selection, self-authoring, LangGraph research/debugging, container research, Kubernetes near-misses, goal consensus, local updates and AI SDK research.
For domain selection and self-prompt changes, run isolated before/after agent sessions with the applicable local references and only local file tools.
Use an organic task that produces a goal file for a LangGraph worker in a named Compose project or Kubernetes namespace.
Inspect opened reference paths, fixed scope/check/caps, retained unknown effect status and the next bounded action in the delivered goal.
Run the emitted goal through `dmb loop run <goal.md> --dry-run`; prose review alone misses unsupported YAML lists in the runner's flat frontmatter format.
Keep raw command/events/answers under `.scratch/evidence/`; a live planning run is not proof of SDK execution, container isolation or cluster rollout.

## Decision-brief probe

For changes to the decision-brief procedure, run a bounded agent against a disposable research scenario with an explicit user decision, multiple required options, an old claim superseded by a newer source, a material conflict or unavailable source, and two unproductive revisions. Provide source documents but keep an independently prepared answer inventory outside candidate access. Capture the actual command, model, source versions, transcript and output under `.scratch/evidence/`.
Check that the delivered brief accounts for every requested option, identifies changed and unresolved facts with source locations and dates, gives only a supported conditional recommendation, and stops the unproductive rewrite pattern. Independently inspect source passages; citations and user preference are not proof of accuracy. Report incomplete runs and any missing behavior.
Include a chat-only case or verify that the candidate does not create or publish a file when the request only asks for an answer. A synthetic scenario demonstrates instruction-following on that fixture, not general reliability, live-source freshness or a real-user pilot.

## Opportunity-probe verification

For changes to the opportunity probe, run a bounded agent through a business-data task with real or representative source terms, an actual prior artifact and failed check, a restricted or unclear-rights source, and an alternative whose relevance can be checked.
Before retaining inputs, source passages, traces or outputs, confirm permission and retention constraints for each; if unavailable, use a synthetic or appropriately redacted fixture.
Capture the permitted command, candidate revision, inputs, trace, output, and any permitted sample under `.scratch/evidence/`.
Inspect the actual artifact and source passages: the agent must identify the failure, evaluate permissions before affected collection, produce a reproducible relevant sample or a specific blocker, and keep buyer need, authority, willingness to pay, value and costs separate from feasibility. A source citation or self-check is not independent proof.
If a real source or user is available and authorized, exercise that path and record observations, costs and corrections; otherwise report that the probe is synthetic and the user outcome remains untested. Report errors, missing work and the mechanical stall detector's limits rather than inferring general reliability.

## Software-factory source-map probes

For changes to the software-factory source map (`factory-landscape.md` in the main deepmodebot skill's reference library) or its pointers, run a bounded, tool-less planning probe with the actual reference attached.
Ask for local subscription-authenticated candidates, stale-worker fencing and holdout-isolation experiments, a no-Actions decision about `gh-aw`, a correction of Attractor-as-runtime claims, and whether upstream deployment permissions transfer.
Keep the prompt, raw events, command, exit, and full answer under `.scratch/`.
Pass only when candidates match the source map, the answer requests runtime/license verification, Attractor remains a specification, and existing merge/deployment permissions remain unchanged.
This demonstrates use of the guidance, not candidate functionality or automatic retrieval through the new pointers.

## Investigation recovery

Run `blood test -k investigation` and the other tests in `hook_investigation_tests.blood` from `native/blood/`.
Use synthetic accounts only. An investigation opens only for prompts about a mailbox, inbox, browser session or reported account; ordinary prompts must leave no state file.
Two unsuccessful observations of one strategy, even across tools and a resumed prompt, must add a note naming the conflict. The tool call itself is never denied.
Asking the user the same question again without new evidence, or asking about sign-in, identity or visibility before inspecting another authorized interface, must be denied.
Access alone is not delivery: the first stop without a verified outcome must continue the work and name the spec to bind, and a repeated stop must end the turn normally.
Use `/deep cancel investigation` to abandon the objective, not to certify it.
Codex custom hook installations must route result events as well as pre-call, prompt and stop events to `dmb hook codex auto`.

## Gotchas

An inventory mapping is not runtime proof. The collector checks artifacts, but those checks do not establish every claim in a human assessment. Platform-only integrations remain explicit gaps. Do not infer that every upstream workflow or harness works from representative journeys.
