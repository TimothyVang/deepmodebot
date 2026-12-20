# correct

**Use when:** agents keep repeating the same mistakes in this repo, each time the operator corrects you, or during codebase gardening ("garden the codebase", "pattern buffer", "ban this anti-pattern"). Make each mistake impossible. The codebase is memory (`O_zcc6Xl12g`, `2:57`): every workaround spreads like a weed rhizome (`4:24`, one `setTimeout(..., 0)` hack cloned to `183` timers in 38 days at `7:27`), whereas encoding each correction as a lint or structural boundary compounds monotonically (`7 -> 167` checks in four months at `9:28`). Use `references/techniques/no-prose.md` for top-down markdown pruning alongside `correct`'s bottom-up gardening.

1. **Watch and buffer (the gardener loop).** Read recent commits, reverts, review comments, agent instruction files, and workaround comments. For recurring smells across many PRs, append findings to a lightweight pattern buffer before spawning fixes so you see the shared root cause instead of patching individual symptoms. A class counts once it happened twice; skip one-offs.
   Done when each class is listed with at least two cited occurrences.
2. **Change the bed at the highest level that works:**
   - **Architecture & directory boundaries:** one owner per state, one supported way per task, explicit boundary directories (e.g. main vs renderer, server vs client) enforced by dependency-graph/lint rules so wrong imports fail; ban nuanced foot-gun APIs (such as raw `useEffect` or imperative timers `setTimeout`/`requestAnimationFrame`/`requestIdleCallback`) in product code and confine them to framework internals; delete old weed examples so agents stop copying them.
   - **Types & deterministic lints:** make the bad state fail to compile; if it still compiles, add a lint/CI check whose error message tells the agent the exact file, type, or supported API to use instead; if legacy occurrences exist, ratchet CI to fail only when a change adds new ones.
   - **Tests & formal checks:** behavioral tests (never tautological tests) or `references/techniques/formal-verification.md` for concurrency/state invariants.
   - **Docs/agent rules last:** only for judgment calls that no deterministic check can express.
   - **Sampling review at high PR volume:** when PR volume outgrows line-by-line review, rigorously sample recent merged PRs to find shared shortcuts and upgrade the environment constraints above, not just one PR.
   - Done when each class has a chosen level and a reason no higher level works.
3. Fix the most frequent classes now, one unit per class (one commit each). Prove each new check fails on a real past mistake. Same command locally and in CI. Exceptions go on the offending line with reason, expiry, and a decision-trail row.
   Done when each fixed class has its own commit and a run showing its check failing on a past mistake.
4. Keep a rule table in the agent instruction file pairing each rule with its enforcer. On a correction: fix the mistake, add the rule; an existing unenforced rule is a repeat → enforce it at the highest level in the same change. Drop rules whose mistake can no longer happen.
   Before changing the instruction file or an enforcer, read Self-Improvement Memory (**sim**, `references/techniques/sim.md`): an earlier attempt at the same class may already explain it. Record the new attempt with the past mistakes it should catch as predictions.
   Done when every rule in the table names an enforcer, or is a judgment call marked as docs-only.

**Provenance:** [`O_zcc6Xl12g`](https://www.youtube.com/watch?v=O_zcc6Xl12g&t=177s) (`2:57`–`9:28`), [`oUxt3qG3QvE`](https://www.youtube.com/watch?v=oUxt3qG3QvE&t=222s) (`3:42`–`16:28`), and archived Drive bundle [`1vWc8VVuVACKTiZvkDrL6YIjxNgsCAdt6`](https://drive.google.com/drive/folders/1vWc8VVuVACKTiZvkDrL6YIjxNgsCAdt6) (`references.zip` -> `videos/O_zcc6Xl12g.md`, `videos/oUxt3qG3QvE.md`).

**Output:** each class with its evidence, the level picked, and why a higher level didn't work.

**Done when** every class found is fixed or listed as deferred, and the rule table matches the enforcers in the repo.
