# panel

**Use when** a workflow requires the full panel. For a session PR, first select the verification level in step 6 of `pr-conversation.md`. Routine changes use one independent verifier. Prose-only changes follow the documentation exception there. Sensitive or uncertain changes, unattended merges and stricter workflows such as `run-a-goal.md` require the full panel.
A full panel needs exactly three independent responses and at least two evidence-backed passes. An unavailable reviewer cannot be outvoted.
A local S fix lands on no branch, so it needs no panel (`references/playbooks/opening-a-pr.md`, Size S lane).

1. **Freeze the subject.** The task's acceptance criteria (from its issue or card), the exact head SHA, the diff, and the repro/check commands. The author's evidence, receipt, reasoning and confidence stay out of the verifier brief. A new push after this point means a new panel.
   Done when the criteria, head SHA, diff and commands are frozen and `dmb self-grill bundle --root <repo> --role verifier --base <merge-base> --head <SHA> --spec-file <criteria file> --check-cmd <cmd>` has written the blind bundle; its leak scan refuses a bundle that still carries author claims.
2. **Spawn three verifiers** in one batch on **fast low-tier models** (`Model: "flash"` in Antigravity, `@smol` in omp, `haiku`/`sonnet` in Claude Code, `gpt-6-luna` in Codex — never `inherit` Carbon/Pro/Opus/Fable/`xhigh` unless requested; start each brief with `Read <this installed skill>/worker.md before anything else.`, cap at `2–4` batched turns, and pass only the blind bundle path). Use execution-capable subagents (`self` with `Model: "flash"` in Antigravity), since they run checks; none is the author.
   Cross-family low-tier 3-seat lineup when multi-vendor routing is available: `claude-haiku-5-5-high` (or `claude-sonnet-5-5-medium`), `gpt-6-luna`, and `gemini-4-flash` (or three distinct angles — behavior, edge cases, security/data — on `Model: "flash"` / `@smol` inside single-vendor harnesses; escalate to `claude-fable-5-2-high` / `claude-opus-5-5-high-fast` / `gemini-4-neon-xhigh` only on explicit user request). Each brief says:
   - Be skeptical: the work is not done until you prove it is. You get no author evidence: run every command in the blind bundle yourself, cold, in `2–4` batched tool turns, and report your own exit codes; never accept an exit code or PASS from anywhere else.
   - At `<SHA>`, run the repo's checks, prove each acceptance criterion on the real surface (the repo's `verify-<app>` skill first), and make one serious attempt to break it (the riskiest path in the diff, bad input, an edge case).
   - Audit for Goodhart reward hacking (`references/principles/no-reward-hacking.md`): reject any vote or diff that weakened a test/threshold (`--min-iou 0`, `.skip`), skipped a reference comparison, lacked an upstream provenance receipt (`job_id` + SHA-256) on generated assets, or substituted primitive boxes/cones/mocks for the real user goal.
   - Never push, edit the branch, or comment on the PR.
   - Reply with `VERDICT: DONE` or `VERDICT: NOT DONE`, then each criterion with the command or artifact that shows it, then every failure with a command that reproduces it.

   Done when every verifier has replied with a verdict for that SHA.
3. **Check the receipts.** Open every artifact a vote cites and rerun at least one of its commands. Missing or unverifiable evidence makes that response unavailable and blocks the round; a valid adverse result is NOT DONE.
   Done when all three responses have checked receipts for the frozen subject.
4. **Count.** All three valid responses and two or more DONE with checked evidence → the panel passes. Otherwise it does not: send every finding, with its reproduction, back to the owner; a changed head needs a fresh panel.
   Done when the panel line is written, and on a fail every NOT DONE finding is with the owner.
5. **Keep the dissent.** A NOT DONE vote in a passing panel becomes a new task on the board (or a follow-up in the report) carrying its reproduction, so nothing it found is lost.
   Done when every such vote has a task or follow-up that holds its reproduction.

## Gates

- **Final-head & anti-stacking gate:** Run the 3-seat panel strictly once deterministic tests and `pr-review` have `0` open `P0`/`P1` at the candidate merge SHA (never mid-iteration). Skip `panel` when an outer `/teamwork` verifier wave already gates the PR (`dmb quota`).
- **Delta re-panel on minor fixes:** If an initial 3-seat panel fails and the fix touches `<=50` non-sensitive lines with green CI, re-verify the delta (`git diff <prev_sha>..<SHA>`) + open reproduction with **1** cross-family verifier instead of 3 cold spawns; run a fresh 3-seat panel on larger or sensitive rewrites.
- Verifiers vote independently: none sees another's verdict before giving its own.
- A panel covers one head SHA. Merge only that SHA (`gh pr merge --match-head-commit <SHA>`).
- Majority does not waive a failing deterministic check, changed acceptance contract, ownership or permission gate, or stale evidence. Retain dissent; resolve blocking review findings before merge.
- Two failed panels on one task (three only after a sensitive rewrite) → stop that task: mark it blocked with the findings and move on.

**Done when** the panel line names one head SHA and its count, and every DONE vote counted in it has a receipt you checked.

## Output

`panel: <done|not done> at <short sha>, <k>/3 done` then one line per verifier: model, verdict, and the receipt you checked.
