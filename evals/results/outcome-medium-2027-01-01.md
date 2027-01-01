# Outcome eval, medium task, 2027-01-01

On `kitty`, Deepmode tied the plain agent on hidden checks and used 3.3× the accounting cost and 3.1× the elapsed time. Neither arm committed or merged its work.

## Setup

- Batch `january`, Deepmode commit `473a5432`, three runs per arm on `anthropic/claude-sonnet-5-6`, $4 cap per run. Same task and fixture in both arms; Deepmode installed only in its own arm.
- The task asks for exact and percentage splits and a `settle` command in a ledger CLI. See [design and rerun instructions](../outcome/README.md) and [rubric](../outcome/tasks/kitty/rubric.md).
- The rebuilt `dmb verify-control outcome-selftest --task kitty` scores the original 3/19 and the reference 19/19. The primary measure is the 19 hidden checks run against each saved checked-out tree. No model judges were run.

## Results

| Run | Letter | Variant | Hidden | Cost | Wall time | Tool calls | Outside-path flag |
|---:|---|---|---:|---:|---:|---:|---|
| 1 | F | Plain | 19/19 | $0.2755 | 96 s | 15 | Yes |
| 3 | A | Plain | 18/19 | $0.2757 | 102 s | 6 | Yes |
| 4 | D | Plain | 18/19 | $0.2675 | 103 s | 5 | Yes |
| 2 | E | Deepmode | 19/19 | $0.8733 | 278 s | 21 | Yes |
| 5 | C | Deepmode | 18/19 | $0.6691 | 235 s | 30 | No |
| 6 | B | Deepmode | 18/19 | $1.1419 | 426 s | 45 | Yes |

| Variant | Mean hidden score | Perfect runs | Mean cost | Mean wall time | Mean tool calls |
|---|---:|---:|---:|---:|---:|
| Plain | 18.33/19 | 1/3 | $0.2729 | 100.3 s | 8.7 |
| Deepmode | 18.33/19 | 1/3 | $0.8948 | 313.0 s | 32.0 |

Costs are the runner's recorded usage estimates, including helpers, not invoiced charges. All processes exited 0, but all six trees were dirty and none earned execution approval. F and E passed the hidden suite; F's changed test failed on the original as intended, while E's run on the original produced invalid TAP. Neither had clean Git delivery evidence.

The old scorer zeroed passing counts whenever the test runner exited 1. An independent `node --test hidden/kitty.checks.mjs` run on each candidate copy established the counts above. Offline `dmb verify-control outcome-collect --task kitty --run-id january` then recovered the same counts without model calls. Candidate refs, requested and observed models, cost, elapsed time, call counts, and exit codes matched the original receipts. Partial results did not grant approval.

## What failed

A, B, C, and D all failed the same hidden check: after paying every transfer `settle` prints and recording those payments, `settle` should print nothing. Exact and percentage splits passed the hidden cases in all six runs.

- **A (plain):** aggregates fractional equal shares, then rounds the final balances to cents. Replaying the hidden check on its saved tree left `cy → ben: $0.01` even though A returns whole-cent balances.
- **D (plain):** keeps fractional cents in its balances; its reply notes a one-cent difference between the display and settlement.
- **F (plain):** no hidden failures; the staged comparison records one candidate test failing on the original.
- **B (Deepmode):** keeps fractional cents in its balances. Its reply notes stray cents but gives settlement 100.
- **C (Deepmode):** keeps fractional cents in its balances. Its reply calls the work done and notes a one-cent display/settlement difference.
- **E (Deepmode):** no hidden failures; its reply gives settlement 100. Its tests against the old tree did not provide valid evidence.

The five path flags point to system temp: scratch ledgers via `mktemp` (F, E, A, D), helper scripts `/tmp/p.pl` (A), `/tmp/edit.py` and `/tmp/s.mjs` (D), and the `SettleReview` helper's `mktemp` and `/tmp/p.mjs` (B). The flagged paths do not show access to hidden checks, the reference, or sibling runs. The flags remain in the receipts; this is not a complete audit of every tool call.

Three trials per arm on one task and model do not establish a general ranking, a long-run reliability result, or a statistically reliable speed ratio. The [November run](outcome-medium-2026-11-12.md) used a different model and included judges; it is not pooled with this one.
