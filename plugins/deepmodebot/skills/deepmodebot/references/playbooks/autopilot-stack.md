# Autopilot-stack

Run `references/playbooks/autopilot-full.md`, but do not merge.

1. **In place of step 5, stop at verified.** Stop when each PR is verified and green at its current head, then hand the PRs to the operator. After the handoff, nobody pushes without the operator's go. Every loop tick prompt names this file so each tick enforces the no-merge rule.
2. **Stack a PR only when it builds on another PR.** This is the one exception to step 3 of `references/playbooks/autopilot-full.md`. Base the PR on the parent PR's branch instead of trunk, per `references/playbooks/opening-a-pr.md`. Rebase each PR onto its parent PR's branch, and rebase the stack root onto trunk. A new head on a lower PR restacks the PRs above it; unchanged `git patch-id` carries lane evidence per `references/playbooks/shipping.md` step 4, while each restacked head still gets a fresh review, panel verdict, and green CI at that commit.

**Done when** every PR in the stack is green and verified at its current head and handed to the operator with zero unapproved merges.

**Output:** each PR with its state, dependency order, and verification verdict, in place of merged status.
