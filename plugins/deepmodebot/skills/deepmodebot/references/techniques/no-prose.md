# no-prose

**Use when:** auditing or pruning agent-facing markdown (`AGENTS.md`, `CLAUDE.md`, `.omp/RULES.md`, `.cursor/rules/**`, `.claude/skills/**`, `.agents/skills/**`, `.omp/skills/**`, and architecture docs), stopping agents from emitting unsolicited `.md` files, or migrating prose instructions into deterministic code, types, lints, and tests.

Every sentence an agent reads competes for context and attention, and unstructured markdown rules cannot be linted deterministically without evals. Rules written several model generations ago often hold frontier models back (`oUxt3qG3QvE`, `6:52`–`10:12`), and unsolicited documentation drifts from real code (`O_zcc6Xl12g`, `6:55`). Encode enforceable invariants in the codebase and delete redundant or unhelpful prose.

1. **Lock scope and block unsolicited markdown.**
   - Default scope: `AGENTS.md`, `CLAUDE.md`, `.omp/RULES.md`, rule directories, skills, and architecture docs referenced by them; or the caller's files.
   - Delete or refuse unsolicited summary/walkthrough `.md` files created outside explicit documentation/plan locations.
   - Done when every in-scope file and any unsolicited `.md` artifact is listed.
2. **Classify every claim in the markdown.** For each sentence or rule, ask:
   - *Can code, types, directory boundaries, lints, or tests enforce this?* -> Move it out of prose (`references/techniques/correct.md`, `references/principles/encode-lessons-in-structure.md`). Examples: `electron-renderer/` vs `electron-main/` boundary lints, `.hot.ts` allocation-free lints, banning `useEffect` in product code, banning imperative `setTimeout(..., 0)` workarounds (`O_zcc6Xl12g`, `5:24`–`7:27`).
   - *Does code, `package.json`, `Cargo.toml`, `--help`, or existing CI (`dmb gate slop`, `dmb check`, `dmb gate quality`) already enforce or reveal it?* -> Delete it immediately.
   - *Is it a judgment call no check can enforce?* -> Mark it as a prose survival candidate for step 4.
   - Done when every claim is classified as `encode`, `delete-redundant`, or `ablate`.
3. **Encode mechanical rules first, one commit per rule class.** Implement the type, lint rule (with an error message naming the exact fix), or behavioral test (`references/techniques/correct.md`), prove it fails on a real past violation, and delete the prose sentence in the same change. Update the repo's rule-to-enforcer table (`AGENTS.md`).
   - Done when every encoded rule has a passing check and its redundant prose is deleted.
4. **Run 3-arm blinded ablation on surviving prose.** Following `references/playbooks/eval.md`, test candidate tasks across three arms under neutral labels: (A) baseline without the prose rule, (B) with the prose rule, and (C) shortened/pointer variant. Pre-register the prune bar (minimum pass-rate or quality lift) before running; delete any rule that fails to clear the bar.
   - Done when every surviving prose block cleared blinded ablation or was deleted.
5. **Re-verify agent blocks and skills.** Run `dmb gate agents check .` and `dmb check` after pruning.

**Split vs `correct`:** `references/techniques/correct.md` works bottom-up from recurring agent mistakes into codebase fixes; `no-prose` works top-down across existing markdown to encode what checks can prove and delete everything else.

**Provenance:** [`O_zcc6Xl12g`](https://www.youtube.com/watch?v=O_zcc6Xl12g&t=415s) (`6:55`–`9:28`), [`oUxt3qG3QvE`](https://www.youtube.com/watch?v=oUxt3qG3QvE&t=412s) (`6:52`–`10:12`), and archived Drive bundle [`1vWc8VVuVACKTiZvkDrL6YIjxNgsCAdt6`](https://drive.google.com/drive/folders/1vWc8VVuVACKTiZvkDrL6YIjxNgsCAdt6) (`references.zip` -> `videos/O_zcc6Xl12g.md`, `videos/oUxt3qG3QvE.md`).

**Done when** every enforceable rule lives in code/lints/tests, redundant and failing-ablation prose is deleted, and `dmb check` + `dmb gate agents check .` pass.

**Output:** classified claims (`encode`, `delete-redundant`, `ablate`), checks added, ablation results for surviving rules, and final line/byte reduction.
