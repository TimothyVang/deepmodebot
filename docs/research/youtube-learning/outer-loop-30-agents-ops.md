# Outer-Loop 30-Agent Operations & Proof-Carrying Code (`6hxp0SpGxz8`)

Original synthesis for `TimothyVang/deepmodebot` from [How 30+ AI Agents Ship PRs While You Sleep](https://www.youtube.com/watch?v=6hxp0SpGxz8) (channel `Ai insider`, published 2026-10-10, duration 65:01) and four verified primary-source repositories recorded in `NOTICE.md` and `plugins/deepmodebot/skills/deepmodebot/assets/repo-references.json`.

## Coverage and evidence

- **Video:** `6hxp0SpGxz8`, complete 525-segment English transcript across all 8 chapters (`0:00` to `1:04:53` of `1:05:01`), 388 storyboard tiles scanned (two-speaker podcast interview, zero embedded architecture slides).
- **Primary sources verified from GitHub API & source code (2026-12-07):**
  - Upstream MIT plugin suite & dormant issue-repro automation pack (full repo coordinates and copyright in `NOTICE.md` and `assets/repo-references.json`): inspected personal transcript-mining skill, overnight guide, autopilot playbook, and triage/repro-and-fix isolation contracts.
  - Upstream MIT Go orchestrator predecessor (852 stars, `assets/repo-references.json`): early `brain/` context store and skill-driven loop cited at `03:20`.
  - `bendlang/bend` (`github_id: 684776900`, Apache-2.0, 26,225 stars, pushed `2026-12-04`; `HigherOrderCO/Bend2` redirects here): Bend 2 functional language combining programming with inline proofs cited at `57:21`.
  - Upstream MIT engineering skill collection (`assets/repo-references.json` and `NOTICE.md`, pushed `2026-12-07`): `wayfinder`, `grill-with-docs`, `tdd`, `codebase-design`, `diagnosing-bugs`, `retro`.

## Adopted into deepmodebot

1. **Outer-loop intake & credential-isolated coordinator contracts (`references/techniques/outer-loop-intake.md`):** Formalized the outer-loop -> inner-loop bridge (`34:45`-`48:35`) with immutable frozen `SOURCE_CHANNEL_ID`/`SOURCE_THREAD_TS`, explicit trusted-identity triage markers, signal clustering in a shared coordinator ("Chief of Staff" / pattern buffer), double-observation live runtime repro before any edit, Verify-Existing-Fix mode, and strict credential exclusion on delegated code-editing workers.
2. **Multi-slice transcript mining & skill compaction (`references/techniques/automate-me.md` + `references/playbooks/authoring-a-skill.md`):** Added workspace-scoped multi-slice transcript mining (`>=2` slice confirmation), the deterministic-CLI-wrapper vs judgment split (`18:55`-`24:15`), and periodic pruning of obsolete low-level command essays as frontier models improve (`1:03:10`-`1:04:05`).
3. **Trust Ladder & Two-Way vs One-Way Door Sampling Matrix (`references/playbooks/work-a-queue.md`):** Added explicit reversibility x verifiability decision bounds (`10:37`-`15:35`, `48:46`-`56:45`) separating two-way-door runtime-verified changes (eligible for post-merge sampling + environment hardening via `correct`) from one-way-door or low-verifiability domains (mandatory pre-merge human/formal gates).
4. **Proof-carrying agent-oriented languages (`references/techniques/formal-verification.md`):** Added verified pointer to Bend 2 (`bendlang/bend`, Apache-2.0) alongside TLA+, Lean 4, Rocq, Z3/SMT, and Bombadil (`57:10`-`58:55`).
5. **Executable Rust enforcement (`native/crates/dmb-state/src/memory.rs` & `native/crates/dmb-orchestrate/src/autoroute.rs`):**
   - Expanded `reward-guard:tautological-test` (`dmb gate slop` / `dmb gate reward`) to catch polyglot tautological assertions across JS/TS (`expect(true).toBe(true)`, `expect(1).toBe(1)`, `expect(true).toBeTruthy()`, `assert.ok(true)`), Rust (`assert_eq!(true, true)`, `assert_eq!(1, 1)`), Python (`assert 1 == 1`, `self.assertEqual(True, True)`), and Go (`assert.True(t, true)`) (`08:55`).
   - Wired `outer-loop-intake`, `automate-me`, and `bend`/`proof-carrying` signals into `dmb autoroute` with unit tests.
6. **Reference catalogs (`assets/repo-references.json`, `native/crates/dmb-tools/data/repo-references.json`, `references/catalog.md`, `SKILL.md`, `NOTICE.md`, `README.md`):** Registered all four primary-source repos with exact GitHub IDs, licenses, and boundary cautions and updated the repo technique count (`75` -> `77`).

## Rejected or bounded claims

- **Raw PR volume ("2,500 PRs/month") as a universal target (`00:38`, `32:28`, `45:25`):** Speaker explicitly noted many PRs were small gardening/maintenance changes on a heavily constrained internal framework (`Dune`) with auto-maintained verification CLIs. Adopted only with reversibility + verifiability gates, never as a blanket auto-merge or volume target.
- **Unbounded post-merge-only review (`52:10`-`56:45`):** Explicitly bounded in `work-a-queue.md` to two-way-door changes backed by an independent verifier/fuzzer swarm; one-way-door changes (data loss, billing, auth/secrets, external writes) keep hard pre-merge gates.
- **Unverified third-party captions:** Auto-captions garbled multiple product and tool names (`PAC`, `potato mode`, `grabbot`/`graphbot`); every adopted name and repository was verified against primary GitHub sources.
