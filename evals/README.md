# Evals

Five suites distinguish routing, delivery outcomes, review quality, workflow coverage and repeated impact.
They live at the repo root, not in the installed plugin.
Raw runs stay in contained `.scratch/` directories; reviewed publication reports live in `evals/results/`.
Retain the raw evidence behind a report. Never replace a failed attempt with a rerun under the same ID.

## Routing

Measures whether a model that reads `SKILL.md` picks the right route and size for a request.
The cases are in `routing/cases.json`.
Each one has a realistic request, the expected route, and the expected size.
A route is a playbook file name (`bug-fix`), a technique (`pr-review`), or a sibling skill (`contribute`).
A size is `S`, `M`, `L`, or `none` for read-only work.
A case may set its own `context` line in place of the default one at the top of the file.

`dmb eval-routing` runs one headless `omp -p` per case from an empty folder under `.scratch/routing-runs/`.
Tools, skills, rules, context files and extensions are off, so the answer comes from the skill text alone.
It strips billing API keys (`ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, `CODEX_API_KEY`, `GEMINI_API_KEY`, etc.) from the child, so the run stays on the subscription.
It runs 4 cases at a time and scores an exact route match and an exact size match.

```bash
dmb eval-routing --dry-run            # print every prompt, no model calls
dmb eval-routing --only typo-fix      # one case; results go to .scratch/routing-runs/
dmb eval-routing                      # all cases; writes evals/results/routing-<date>.json
dmb eval-routing path/to/SKILL.md --model <id> --max-cost 0.5
```

The results file holds every case, the raw answer, both scores, the model, the cost, and the SHA-256 of the skill file.
A case costs about $0.15 on the default model.
A miss is a finding about the skill or about the case.
Read the case's `note` before changing either.

## Outcome

Measures whether installing deepmodebot changes how well an agent does a real coding task.
It follows the Eval playbook (`plugins/deepmodebot/skills/deepmodebot/references/playbooks/eval.md`) and its blinding gates.
Each task in `outcome/tasks/` is a small project, a request in a user's words, a rubric, and hidden checks the candidates never see.
`billsplit` is a one-file bug fix. `kitty` is a medium feature with rounding and integration traps.
Hidden checks are the primary score. Two explicitly selected, blinded judges add a second view. Record whether they come from different model families; two models from one family are not cross-family validation.
Design, tasks, and how to rerun are in `outcome/README.md`.
Each run writes a results file in `results/` with notes per candidate, both judges' verdicts, and a recommendation.

## Repeated impact

[Impact](impact/README.md) pairs two skill revisions across five task lanes and three repetitions. It records failed and missing attempts, retries, tool denials, operator effort and task-level uncertainty. Run the original/reference controls before spending a model budget. Public controls do not establish live uplift.

Studio dataset evaluation is separate. `data_type: "kv"` or `"exact"` compares trimmed text exactly; `"json"` compares a parsed response with the JSON value in `outputs.expected`. Use `"contains"` or an explicit `outputs.contains` in a `kv` example only for substring retrieval. Missing or blank expectations are unscored. A provider error is not a correct response. For independently verified file behavior, use the executable outcome or impact suite.

## Review quality

[review/README.md](review/README.md) defines historical bug cases, clean controls, a split held apart before execution and explicit finding adjudication.
It compares the diff-only and source-context paths with the same model and settings.
Both paths use production `pr_agent_local.SYSTEM` and its `flatten` user-message envelope.
Each run records `system_prompt_sha256`; retain the saved prompts and command metadata to identify the transport actually tested.
Earlier runs without this envelope are not measurements of the repaired transport.
Public historical patches may have appeared in training. Results do not establish superiority over another review product without a matched run of that product.

## Workflow coverage

[workflows/README.md](workflows/README.md) maps pinned upstream inventories to local routes, explicit gaps and captured journeys.
Representative planning, review, architecture and fresh-session handoff runs produce inspectable artifacts.
`collect` reruns trusted artifact checks in a fresh `collected-checks-*` directory and binds their evidence to the captured scenario.
It does not accept previously supplied success flags as proof. A complete, evidence-backed assessment is still required.
A mapped route is not a passed workflow; a passed example is not complete feature parity.
