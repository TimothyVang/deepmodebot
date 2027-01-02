# Review quality and safe context

A contributor receives a code review informed by bounded committed source, without giving the reviewer tools or executing the contributor's code.

## Sub-features

- Git-object context includes supported direct local imports and records omissions.
- Unsafe paths, non-regular objects and oversized blobs are excluded from added context.
- Context admission is capped at 12 files, 128 KiB per file and 256 KiB total; the evaluator uses the same production defaults.
- Model calls use production review prompts and the flattened user-message envelope; run metadata records `system_prompt_sha256`.
- Known-bug and clean-control reviews record invalid runs, duplicate findings and false positives.
- Loading an old default trigger retires the unrelated-account mention without rewriting stored configuration or changing explicit custom triggers.
- Review manifests checkpoint completed, interrupted and pending cases instead of dropping an interrupted batch.
- Malformed finding field types fail one response rather than terminating the remaining batch.
- Corpus case IDs cannot escape their directory, collide by case or name reserved Windows devices.

## How to get to it (user POV)

A contributor opens a PR. The owner-installed bot builds a source packet and gives it to the sealed reviewer. Offline reproduction uses `dmb verify-control run` against the `review` suite (`evals/review/README.md`) rather than posting real reviews.

## Driving it with dmb verify-control

Preconditions: `dmb verify-control doctor` passes, the review corpus is prepared and an explicit subscription model is available.

Use `dmb verify-control review-prepare`, `review-adjudicate`, and `review-score` for offline corpus validation, worksheets, and scoring. Use `dmb verify-control run --id ID review -- run --model MODEL ...` to capture the native sealed batch runner. Preserve raw responses and inspect each finding against its pinned case. Compare diff-only and enriched modes under identical settings.
Inspect `prompt.txt` for the flattened user-message envelope and the run's CLI metadata for the system-prompt hash. Preserve pre-repair attempts separately; their transport is not equivalent.
Run `npm run test:blood` and exercise the review context boundaries alongside the live model review. The CLI must read committed blobs despite dirty worktree files and must never execute the injected source.
For mention migration, run `dmb github-app` config loading against a disposable root-local config.
Verify the effective trigger changes, one warning is emitted, and stored bytes remain identical.
The observed integration receipt is `.scratch/evidence/mention-migration-smoke.json`; never use production config for this probe.
For interrupted-review proof, retain a completed real response, interrupt before the next case, and inspect the manifest's completed/interrupted/pending states. Keep this fault-injection run separate from accuracy results.

Use `dmb pr-agent preflight --model PROVIDER/MODEL --expected-sha256 HASH --json` to check the local sealed reviewer. An unknown model, untrusted auth override or stale binary must stop before dispatch. This does not prove remote service availability. `dmb github-app preflight --json` checks configured roles without posting a review. Only use `review-sealed` with explicit model authorization and bounded time and cost.

Run `dmb verify-control review-reproduce RUN --repo DIR --plan PLAN --approve-sha256 HASH`. Exercise a local fixture with pinned base and head and save the receipt. A separately approved external Python consumer can establish a stable transition; native static probes alone remain inconclusive. Verify pinned run bytes, immutable output, and rejection of stale approval. Run `cd native/blood && blood test -k "review evidence"` to exercise the native CLI from the regression harness.

Run `dmb verify-control review-incremental --previous OLD.json --binding NEW.json --findings FINDINGS.json`. Verify a changed dependency forces review and unrelated diagnostics are retained without head approval. Independently approve probe identity and verify missing evidence, unresolved blockers and scope expansion cannot imply convergence.

Run `dmb verify-control review-rereview --previous OLD.json --binding NEW.json --findings FINDINGS.json --scope PATH`. Repeat `--scope` for each permitted path. Verify exit 1 retains unresolved blockers and exit 0 requires a stable, clean review.

Run `dmb verify-control review-reliability RUN ADJUDICATION --reproduction RECEIPT` to score saved reproduction evidence. Verify that editing the run bytes invalidates its adjudication and that static observations do not count as reproduced findings.

## Prompt signature and checkpoint

After the doctor, run `node --test test/prompt-signature.test.mjs` with `DMB_BIN` set to the candidate. Compare original bytes across JSON, XML, chat and harness; grounding must remain advisory. `dmb prompt rot` must identify a missing requirement without claiming semantic compliance. Use disposable full-index and split-index repositories to verify staged and unstaged bytes, untracked input, scratch exclusion, and unchanged branch, HEAD and index.

## Gotchas

Import resolution is bounded and incomplete; secret-looking paths are excluded, but path filters cannot prove ordinary source contains no secret. Existing diff handling has its own exposure boundary. Historical labeled fixes may be in model training. No vendor superiority claim follows without actual matched vendor runs and adjudication.
