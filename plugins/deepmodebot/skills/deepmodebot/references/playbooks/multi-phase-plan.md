# Multi-phase plan

**You own the plan, not the code. The plan is a checklist an owner runs box by box and the operator audits from the evidence.** The plan is the deliverable; do not implement during planning.

1. When the change is one or two files with an obvious approach, skip the plan. Say so and stop.
2. Settle open questions by prototype before writing the plan, per `references/playbooks/prototype.md`. Ask the operator only about a product or preference call that no run can settle.
3. Write the plan file (`.scratch/plans/<slug>.md` or `docs/plans/<slug>.md` if requested). Open with what changes, the PR ids in landing order, and the dependency graph showing which PRs branch independently from trunk, which wait for which, and which files each may touch. Then add one section per PR (`references/principles/sequence-verifiable-units.md`) with checkboxes for: dependencies, edited files, the one change built, observable result, and verification.
4. Tests alone are not sufficient verification. A PR is verified only when its unit, live, and perf boxes are all checked. Each live box drives the real surface with a concrete scenario and pass predicate. Each perf box names the metric, probe, measured trunk baseline, and failure threshold. A PR that changes a user interaction waits for operator review before merge.
5. Hand back the plan path and stop. Execution starts only on the operator's explicit go.

**Done when** open questions are settled by prototype, the dependency-ordered PR plan has unit/live/perf boxes for every PR, and the plan path is returned without premature edits.

**Output:** the plan path, PR ids with their dependencies and review-gated set, and what stays unproven.
