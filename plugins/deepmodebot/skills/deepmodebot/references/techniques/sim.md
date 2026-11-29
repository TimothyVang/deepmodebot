# sim

**Use when:** changing the harness: agent instructions (`AGENTS.md`, `CLAUDE.md`), skills, playbooks, hooks, gates, policy, or the loop runner; or continuing harness work after the benchmark, task mix, or policy model changed. Source: Yu et al., *Self-Improvement Memory Enables Continual Recursive Self-Improvement* (https://arxiv.org/abs/2611.18856).

The harness alone does not say why an edit was made or how it performed. Self-Improvement Memory (SIM) is that record, kept for the optimizer, not the task-solving agent. It lives in `.deepmodebot/sim.json`, groups accepted edits by the recurring harness problem they address, and keeps each attempt's rationale, predicted and observed outcomes, and context (domain, benchmark, policy model, round).
In the paper, carrying the full record beat carrying the harness alone in all ten transfer settings and in 9 of 10 paired coding runs (+2.36 points, p = 0.003). A root-cause list alone gave mixed results, so keep the whole record.

Tool: `python -B "<this skill>/assets/sim/sim.py"` (`py -3 -B` on Windows), also `deepmodebot sim <sub>` and `deepmodebot gate sim`.

## Steps

1. **Read before proposing.** `sim.py read --role proposer` prints every problem and attempt, untruncated, with the eight CRSI directives. Selecting between candidates uses `--role selector`.
   Done when you can name the existing entry that explains the current failure, or state that none does.
2. **Stage before evaluating.** `sim.py propose (--problem P3 | --root-cause "<recurring harness problem>") --what "<edit and why>" --files <changed paths> --predicted <tasks or checks it should fix> --domain <d> --benchmark <b> --policy <model> --round <n>`. Cite an existing problem when its diagnosis fits; open a new one only when none does. The proposal digest binds the edit and predictions before any outcome exists.
   Done when `propose` prints a proposal id.
3. **Evaluate on the evolve split only.** Held-out tasks measure the result and never feed proposals, selection, or SIM; `split` other than `evolve` is rejected.
   Done when the evolve-set check has run on the edited harness.
4. **Record the selected candidate, misses included.** `sim.py record --passed N --total M --fixed <...> --missed <...>`, or `--check-cmd "<evolve check>"`. Unselected candidates: `record --no-accepted` (SIM unchanged). Every prediction lands in `fixed` or `missed`; an accepted edit that fixed nothing is still recorded.
   Done when `record` names the problem the attempt joined.
5. **Revise through new attempts.** To retain, revise, replace, or remove an inherited edit, record a new attempt under its problem. Committed attempts are never edited or deleted; identical root causes merge through `aliases`.
   Done when `sim.py check` passes.

## Continual RSI (new benchmark or model)

- `sim.py transfer --from <source sim.json> --into <arm> --domain <d> --benchmark <b> --policy <model>` carries the full record (`--mode full`, the default). `problem-only` and `none` exist only as ablation controls.
- Weigh each attempt by how far its context is from the current one: same benchmark and model counts most; both changed counts least. A requirement often carries over while its implementation needs revision (the paper's completion gate kept its execution check and added a feasibility-vs-optimality check).

## Enforcement

`sim.py check` runs inside `slop_gate.py`, local CI and the pre-commit hook; its native twin `dmb-gate sim` also runs inside `dmb-gate slop`, so `deepmodebot gate slop|sim` enforce it with or without Python. It is active when `.deepmodebot/sim.json` exists, existed at the base ref, or `policy.xml` has `<sim required="true"/>` (`deepmodebot init` sets both). Coverage and immutability apply once the store exists at the base ref; the diff that introduces it is bootstrap. Repo-specific harness code is declared in `<sim paths="..."/>`. It blocks:

- `sim-missing-update`: a changed harness file not covered by a new attempt's `files`.
- `sim-history-tamper`: a committed problem or attempt deleted or rewritten, or `next_id` moved backwards.
- `sim-holdout-leakage`: any attempt or staged proposal whose split is not `evolve`.
- `sim-proposal-digest-invalid`, `sim-prediction-mismatch`, `sim-unmerged-duplicate-cause`, `sim-schema-invalid`.

`loop.py run` puts the full record and the `propose` command into every iteration prompt, records proposals staged during the iteration after the check, and fails the `sim_guard` stage when the iteration edited harness files without one.

The digest makes careless hand edits visible; it is not a signature. History integrity comes from comparing against the committed store.

**Done when** every harness file in the diff is covered by a new accepted attempt and `sim.py check` exits 0.
