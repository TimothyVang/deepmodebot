# Autopilot-full

**You own the verdicts, never the PRs. One owner carries each PR from build to merge, and nothing merges until an independent swarm, which never wrote the code, has proven the code that lands.**

A verdict covers one patch and green CI covers one head. Step 4 runs a full swarm once, and again only for a major change. The patch-id rule in `references/playbooks/shipping.md` can carry a lane's result, and every new head needs its own green CI.

1. **The operator's gates come first.** The grant covers only the queue's items, so items the operator names as theirs and PRs outside the queue stop at merge-ready. A request to state the plan is not a go.
2. **Spawn one owner per PR, and keep its work where a replacement can find it.** Resolve the forge once (`gh` by default). Each owner runs in an isolated worktree, opens its PR per `references/playbooks/opening-a-pr.md`, proves the change on the real artifact, babysits to green per `references/playbooks/babysit.md`, and merges once steps 4 and 5 clear it. Where that playbook says to report a rebase, the owner rebases its own branch and publishes it with `git push --force-with-lease`.
   - Open the PR early so CI and bots run alongside the work. Code is ready only after the anti-slop pass (`dmb gate slop`, `dmb self-grill check-diff`) and `references/techniques/no-comments.md` cleanup.
   - Rebase onto current trunk and report the code-ready head before self-proof, so verification runs on the base the patch lands on. Report every later head, and mark merge-ready once self-proof, CI, and babysit finish. Run repo checks for the touched paths on the committed head before pushing.
   - Assume the worker VM or session can die. Soon after starting, push and start a decision trail (`references/techniques/show-me-your-work.md`), then push each finished unit before starting the next. Record every subagent's id, state, and timeout threshold so the root can probe it. Force-push only your own branch with `--force-with-lease` pinned to the SHA you last pushed.
3. **Run owners in parallel off trunk, never stacked,** so each PR lands on its own.
4. **Swarm-verify the head that ships.** Run an independent verifier swarm (`references/techniques/swarm.md` or `references/techniques/panel.md`) at the code-ready head, and follow `references/playbooks/shipping.md` step 4 on later pushes: unchanged `git patch-id` can carry unchanged lane evidence, while every candidate merge head still requires fresh review, three independent panel votes, and green CI at that exact commit. Verifiers re-run gates, prove load-bearing behavior live on the real surface via `verify-<app>`, and audit the diff.
   - Block a PR only for a bug a user would hit, a failed gate, or a wrong shipped doc at that head. Pre-existing base problems do not block unless newly copied or newly reached; put everything else in a follow-up.
5. **The owner merges only what you verified, tested on the trunk it lands on.** Green CI alone never authorizes a merge. Right before merging, fetch trunk and inspect whether trunk changes can affect the patch. Rebase and wait for CI when conflicts, shared modified files, or check-config changes require retesting the merge result.
6. **Run the root layer.** Any gate loosening needs verifier proof plus an explicit fresh countersign; disabled or soft-failed checks stay out. Never bypass a forge-enforced approval. Run a periodic audit loop over active owners until no delegated work remains, probing each child by its real side effects (commits, trail rows, live checks) and replacing stalled workers promptly.
7. **Stand down at once on the operator's stop.** A hold reaches every owner as a zero-writes order. Each reports current state and keeps its brief until released.

**Done when** every queue item is either merged on verified green trunk-tested heads or cleanly paused with receipts and open operator gates reported.

**Output:** catch the operator up per `references/techniques/recall.md`, covering each PR's state and verdict, what merged, countersigns and why, open operator gates, parked follow-ups, and PR/trail links.
