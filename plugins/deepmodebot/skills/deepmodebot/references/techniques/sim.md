# sim

**Use when:** changing the harness: agent instructions (`AGENTS.md`, `CLAUDE.md`), skills, playbooks, hooks, gates, policy, or the loop runner; or continuing harness work after the benchmark, task mix, or policy model changed. Source: Yu et al., *Self-Improvement Memory Enables Continual Recursive Self-Improvement* (https://arxiv.org/abs/2611.18856).

The harness alone does not say why an edit was made or how it performed. Self-Improvement Memory (SIM) is that record, kept for the optimizer, not the task-solving agent. It lives in `.deepmodebot/sim.json`, groups accepted edits by the recurring harness problem they address, and keeps each attempt's rationale, predicted and observed outcomes, and context (domain, benchmark, policy model, round).
In the paper, carrying the full record beat carrying the harness alone in all ten transfer settings and in 9 of 10 paired coding runs (+2.36 points, p = 0.003). A root-cause list alone gave mixed results, so keep the whole record.

Tool: `dmb sim <sub>` (check: `dmb gate sim check` or `dmb sim check`).

## Steps

1. **Read before proposing.** `dmb sim read --role proposer` prints every problem and attempt, untruncated, with the eight CRSI directives. Selecting between candidates uses `--role selector`.
   Done when you can name the existing entry that explains the current failure, or state that none does.
2. **Stage before evaluating.** `dmb sim propose (--problem P3 | --root-cause "<recurring harness problem>") --what "<edit and why>" --files <changed paths> --predicted <tasks or checks it should fix> --domain <d> --benchmark <b> --policy <model> --round <n>`. Cite an existing problem when its diagnosis fits; open a new one only when none does. The proposal digest binds the edit and predictions before any outcome exists.
   Done when `propose` prints a proposal id.
3. **Evaluate on the evolve split only.** Held-out tasks measure the result and never feed proposals, selection, or SIM; `split` other than `evolve` is rejected.
   Done when the evolve-set check has run on the edited harness.
4. **Record the selected candidate, misses included.** `dmb sim record --passed N --total M --fixed <...> --missed <...>`, or `--check-cmd "<evolve check>"`. Unselected candidates: `dmb sim record --no-accepted` (SIM unchanged). Every prediction lands in `fixed` or `missed`; an accepted edit that fixed nothing is still recorded.
   Done when `record` names the problem the attempt joined.
5. **Revise through new attempts.** To retain, revise, replace, or remove an inherited edit, record a new attempt under its problem. Committed attempts are never edited or deleted; identical root causes merge through `aliases`.
   Done when `dmb gate sim check` passes.

## Continual RSI (new benchmark or model)

- `dmb sim transfer --from <source sim.json> --into <arm> --domain <d> --benchmark <b> --policy <model>` carries the full record (`--mode full`, the default). `problem-only` and `none` exist only as ablation controls.
- Weigh each attempt by how far its context is from the current one: same benchmark and model counts most; both changed counts least. A requirement often carries over while its implementation needs revision (the paper's completion gate kept its execution check and added a feasibility-vs-optimality check).
- **MUST DO:** Before editing or tightening any inherited harness gate or middleware, read its SIM problem history and rationale via `dmb sim read --role proposer` and verify why the gate exists (`https://www.youtube.com/watch?v=YOsQULgqgNA`, 09:00).
- **NEVER DO:** Assume an inherited gate is broken when a new failure occurs on a passing execution check (for example, `path is valid but not optimal` while middleware reports no errors), blindly tighten the gate, and chase self-induced deadlocks (`https://www.youtube.com/watch?v=YOsQULgqgNA`, 09:00).

```mermaid
flowchart TD
  F["New failure: valid but suboptimal"] --> M["Middleware reports code runs fine"]
  M --> G["Agent inspects inherited gate without SIM"]
  G --> T["Assumes gate is broken and tightens checks"]
  T --> D["Deadlock in task_complete and run_tests"]
  D --> L["Blames own edits and loops without root cause"]
```

### Quantitative evidence (arXiv:2611.18856)

Ablation scores reported in the paper figures (`https://www.youtube.com/watch?v=YOsQULgqgNA`, 10:16, 12:46):

| Benchmark / Transfer setting | Without SIM | With SIM | Delta / Notes |
|---|---|---|---|
| Coding (evolve + transfer) | `20.61` | `24.85` | `+4.24` (full SIM vs harness-only) |
| Text classification | `74.12` | `77.92` | `+3.80` |
| Agentic work | `85.07` | `87.89` | `+2.82` |
| Engineering design | `42.61` | `46.96` | `+4.35` |
| Multi-model unified synthesis (Table 2, held-out) | `73.28` seed / `66.84-72.24` S3 transfer | `75.24` unified | Matches separately evolved harnesses (`75.20`); sequential CRSI `74.20` across Grok 4.20 Reasoning, Claude Opus 5.5, Gemini 3.8 Flash |

## Enforcement

`dmb gate sim check` runs inside `dmb gate slop`, local CI, and the pre-commit hook, so `dmb gate slop` and `dmb gate sim check` enforce it natively in Rust. It is active when `.deepmodebot/sim.json` exists, existed at the base ref, or `policy.xml` has `<sim required="true"/>` (`dmb init` sets both). Coverage and immutability apply once the store exists at the base ref; the diff that introduces it is bootstrap. Repo-specific harness code is declared in `<sim paths="..."/>`. It blocks:

- `sim-missing-update`: a changed harness file not covered by a new attempt's `files`.
- `sim-history-tamper`: a committed problem or attempt deleted or rewritten, or `next_id` moved backwards.
- `sim-holdout-leakage`: any attempt or staged proposal whose split is not `evolve`.
- `sim-proposal-digest-invalid`, `sim-prediction-mismatch`, `sim-unmerged-duplicate-cause`, `sim-schema-invalid`.

`dmb loop run` puts the full record and the `propose` command into every iteration prompt, records proposals staged during the iteration after the check, and fails the `sim_guard` stage when the iteration edited harness files without one.

The digest makes careless hand edits visible; it is not a signature. History integrity comes from comparing against the committed store.

**Done when** every harness file in the diff is covered by a new accepted attempt and `dmb gate sim check` exits 0.
