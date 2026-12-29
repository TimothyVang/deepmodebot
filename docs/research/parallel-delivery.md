# Parallel delivery and multimodal testing

Checked 2026-12-26 against papers, vendor documentation, this repository and one real multi-agent run. This is a design record. It describes what to build and why. External text was treated as untrusted reference material.

## The request

Take a backlog to merged and released work with no human step. A job waits only when it changes the same files as another job, or needs another job's result. Testing looks at pictures, watches motion and listens to sound, and does not stop at code checks.

## Decision

1. A work board holds jobs, the files each one really changes, and what each one needs. It derives the dependency graph, the clashes, the order and the longest chain.
2. A load limiter starts heavy commands only while the machine can carry them. Landing checks go first.
3. Each worker is confined to its own worktree. A worker with no progress is detected and its job is handed on.
4. A merge queue tests finished jobs together, splits a failing batch to find the bad job, and lands the rest.
5. Faults over time are measured. Models judge what is visible in a frame, against a known good picture.
6. A merge needs passing checks, a security scan and several model reviewers. A red trunk is reverted.

## What a real run showed

The evidence is the coordination log of a game project on this machine, with up to fifteen helpers, on 2026-12-25 and 2026-12-26.

| Observed | Consequence for the design |
|---|---|
| 74 processes waited for 32 processors, and landing checks failed on time limits | Limit by measured load, not by a fixed count |
| Trunk was closed while one terminal ran twelve proofs | Test off trunk, land in a short step |
| One job clashed with almost every other job in its batch | Show the most connected job and land the batch without it |
| Clashes were read from patches and worktrees, not from memory | Derive files from Git, never only from what a worker declares |
| A suite reported the same file for over an hour, and a helper waited for a signal that never came | Detect missing progress |
| A helper's script ran a Git reset in the main folder | Check the workspace before every write |
| A frame-rate proof asked for a quiet machine for 45 minutes | Compare old and new under the same load where possible |
| Work waited for the owner's yes on taste | Land it switched off |

That project already runs a load limiter and a hand-kept board. The limiter always allows four heavy runs, allows up to twelve while the processors are below 80 percent, and lets landings start at once. Those numbers are one machine's settings, not a recommendation.

## Scheduling evidence

- [NP-Bench](https://arxiv.org/html/2610.07261) compares no coordination, late warnings and planning up front. Planned scopes with a topological merge order integrated cleanly in 9 of 9 scripted scenarios, against 1 of 9 without coordination and 4 of 9 with warnings. With live agents on a changed interface, planning succeeded in 15 of 15 runs on one frontier model and 3 of 5 on a small one, against none for both baselines. Scopes were declared by hand and most live cells had 3 to 5 runs.
- [Passes Alone, Fails Together](https://arxiv.org/abs/2609.25396) found that separate patches which pass alone failed together in 97 percent of runs on constructed tasks, and that a message describing the finished change recovered 82 percent. Only 1 of 834 runs on real merged pull request pairs interfered, so the constructed rate does not estimate how often this happens.
- [CI at Scale](https://arxiv.org/html/2501.03440) describes Uber's queue, which builds independent changes in parallel and lets a small change pass a slow one when every outcome was tested. Better build selection cut CI resource use by about 53 percent and P95 waiting by 37 percent.

GitHub's merge queue is offered for [organization-owned public repositories and Enterprise Cloud](https://blog.github.com/changelog/2023-07-12-pull-request-merge-queue-is-now-generally-available). This repository belongs to a personal account, so the queue has to be ours.

## Multimodal evidence

- [TempGlitch](https://arxiv.org/html/2605.21443) tested 12 vision models on faults that only show over time. Accuracy was 49.7 to 54.1 percent on a balanced yes or no task. More frames, raw video and larger models did not fix it.
- [VideoGameQA-Bench](https://proceedings.neurips.cc/paper_files/paper/2025/file/db2cf8f479a96cb83329f5e193318a29-Paper-Datasets_and_Benchmarks_Track.pdf) reports up to 82.8 percent on image glitches and at most 45.2 percent on visual regression. It tested older models.
- [RefGlitch-Bench](https://arxiv.org/html/2604.11082v2) found that a clean reference frame raised F1 for all five models, from 0.49 to 0.74 on GPT-5. One model lost accuracy because it reported harmless differences. A wrong reference makes results worse.

A probe on this machine planted one fault per synthetic clip. FFmpeg's freeze, black, silence and loudness filters found the freeze, the blackout, the silence and the clipped sound. They missed a blinking object. Counting brightness reversals per image block found it, with 16 in one second against 0 on the clean clip. One clean clip raised no alarm. This shows the method can work. It does not measure accuracy on real gameplay.

## Hands-off merge evidence

- [A study of 84,589 merged pull requests](https://siddhantkhare.com/writing/what-happens-after-an-agent-pull-request-merges) found no measurable link between human review and fewer bad agent merges. Passing CI went with about 2 fewer per 100. Size explained most of the gap between agents and people. These are associations, and the audit was done by models.
- [VeilPRBench](https://arxiv.org/abs/2612.05271) hid flaws in pull requests that really fix their issue. Sixteen review workflows blocked 25 percent on average and 55.2 percent at best.
- [SecPRBench](https://arxiv.org/abs/2610.33509) measured recall of 32.5 to 78.1 percent across eight models on real bug-introducing changes.
- [One vendor's test](https://verificate.ai/articles/ai-code-review-benchmark/) found that model review caught 95 of 96 labelled flaws and wrongly accused 46 of 98 safe files, while static tools found fewer and accused fewer. The vendor sells such a gate.

One model saying yes is therefore not a security gate. Independent reviewers, a static scan, small changes and a tested way back each cover part of what the others miss.

## What exists here

| Capability | State | Where |
|---|---|---|
| Dependency waves for CI jobs | Present, CI jobs only | `native/dmb-gate/src/ci.rs` |
| Resource-aware proof scheduling | Present, proofs only | `native/crates/dmb-state/src/spec_rubric/execution.rs` |
| Overlap between open pull requests | Present, reports only | `native/crates/dmb-net/src/pr_overlap.rs` |
| Worker file ownership | Present, scope declared by hand | `native/dmb-gate/src/worker_gate.rs` |
| Review, three verifiers, merge, revert | Present, one item at a time per repository | `native/crates/dmb-tools/src/github_app` |
| Release on a version change | Present | `.github/workflows/publish-npm.yml` |
| Video comparison | Present, motion curves only | `native/dmb-gate/src/ui_extras.rs` |
| Work board with clashes, order and longest chain | Added with this report | `native/crates/dmb-state/src/board.rs` |
| Machine-wide load limiter | Missing | |
| Stuck-worker detection in code | Added with the board | `native/crates/dmb-state/src/board/plan.rs` |
| Merge queue with batches | Missing | |
| Audio checks and faults over time | Missing | |
| Shared test world with slots | Missing | |

`work-a-queue.md` capped its board at two tasks because of rate limits. The board now decides what can run together. The number of workers should follow measured load and quota once the limiter exists.

A release runs the same workspace tests on the pull request, on trunk and in the publish workflow. Recent test runs took about 10 to 13 minutes on Windows and macOS, and two macOS jobs first waited about 10 minutes for a machine.

## Open point

Changes that cannot be undone, such as deleting saved data, spending money or changing credentials, need a rule. The recommendation is to set only those aside while all other work continues. The owner has not decided this yet.
