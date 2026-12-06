# Bug Fix

Use when: something is broken and needs a fix. You own the task: plan, review, verify; delegate investigation and the fix to `task` subagents with pre-task model-tier selection (`skill://agent-harnesses/references/delegation-efficiency.md`: small for search/log-digests, mid/`medium` for oracle-backed fixes, flagship `L` for hard root-cause debugging and final review) and stay in the lead.

Be scientific: every shipped line traces to runtime evidence. A "might help" belt-and-suspenders change is a hypothesis, not a fix. It does not ship. When evidence refutes a hypothesis, revert what it motivated. Ship the smallest change the evidence justifies.

## Steps
1. Start the Deepwork ledger (`dmb start`) and reproduce the bug yourself on the matching surface via the repo's `verify-<app>` skill (in `.omp/skills/`, `.claude/skills/`, or `.agents/skills/`); if none, use omp `eval` `browser`, Playwright/CDP, or bash, even if a debug protocol says to ask the user. If it won't reproduce directly: synthesize the trigger, tighten conditions, or instrument until it fires.
   Done when `dmb start` is active and you have captured output showing the failure on that surface.
2. Binary-search the cause using the Hypothesis Journal (`dmb note`):
   - Seed candidate hypotheses with the **how** technique (`references/techniques/how.md`) over the subsystem and the **why** technique (`references/techniques/why.md`) for regression history, logging each with `dmb note --hypothesis`.
   - Each pass, take the split that cuts the most remaining space, run a probe (`dmb note --probe`), and eliminate refuted branches (`dmb note --refuted`) or record a strategy change (`dmb note --pivot`).
   - State unclear → add instrumentation/logging and read it as the code runs; don't guess.
   - Long or stubborn hunt → keep looping (see **Run a goal**, `references/playbooks/run-a-goal.md`, for the wake mechanism; use `dmb checkpoint --pause` / `dmb resume` if pausing across sessions) until one hypothesis survives.
   - Confirm the surviving *mechanism* with runtime evidence before planning the fix.
   - Done when one hypothesis remains and runtime output confirms its mechanism; every other one is eliminated by recorded evidence.
3. Plan the fix. Changes a module or public interface with two or more viable shapes → the **architect** technique (`references/techniques/architect.md`) first. Size L or a fix that splits cleanly → delegate implementation to a default `task` agent (tier pinned per `skill://agent-harnesses/references/delegation-efficiency.md`) with a specific scope and exclusive file ownership. Size M → make the fix yourself; review separation comes from the **pr-review** self-review (`references/techniques/pr-review.md`, local mode) before reporting.
   Done when the fix is implemented and, for Size M, the self-review has no open P0/P1.
4. Verify on the same surface and close with `dmb prove`: the original repro now passes and the spec/quality receipt is fresh.
5. Order the evidence so the failing repro is shown before the fix (`references/principles/sequence-verifiable-units.md`); when committing, that is also the commit order. Use the **tdd** technique (`references/techniques/tdd.md`) for failing-test-first when a cheap local test path exists; skip it when the test would be expensive, integration-heavy, or unclear.
   Done when the failing output precedes the passing output in the evidence and in commit order, and `dmb prove` passes.
6. Deliver per SKILL.md's delivery-target rule: for local review or a repo with no remote, leave verified S/M edits uncommitted in the starting working tree with the failing-then-passing repro output (no default-branch commit or push). For publication, commit and run **Opening a PR** (`references/playbooks/opening-a-pr.md`), which lands a single PR through **pr-conversation** on a panel pass (or a stack through `references/playbooks/shipping.md`).
   Done when the requested delivery target holds (verified uncommitted local fix, merged PR, or stack handed to Shipping).

## Gates
- Ask the user to reproduce only with a stated, specific reason the control surface can't reach the target, and only after driving it as far as it goes.
- No fix planned before the mechanism is confirmed by runtime evidence.
- "Inconclusive" or wrong-surface verification is not a pass. Flag it. Unit tests show branch behavior, not bug absence.
- Refuted hypothesis → revert its changes. Speculative hardening never ships.
- Contested fix design only: an adversarial cross-model review (a different model family than yours, when available) may be run; keep only findings a run proves.

## Evidence
- What was broken, root cause, the fix, how you verified.
- Failing-then-passing repro output, pasted verbatim.
