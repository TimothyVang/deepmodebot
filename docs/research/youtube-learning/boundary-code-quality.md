# Boundary / AI That Works: Code Quality Backpressure (`pg9lbGDUZUs`)

Original synthesis for `TimothyVang/deepmodebot` from [AI Agents Can Rewrite Entire Codebases... But Can They Write GOOD Code?](https://www.youtube.com/watch?v=pg9lbGDUZUs) (Boundary, 2026-12-04, 51:07) and its four verified first-party companion sources.

## Coverage and evidence

- **Video:** `pg9lbGDUZUs`, full 426-segment English transcript across all 17 chapters (`0:00` to `51:03` of `51:07`), 20 high-resolution player stills (`09:15` to `42:45`), and 3 viewer comments.
- **First-party companions verified from source:**
  - Avery Townsend, [Teaching Agents to Write Maintainable Code](https://boundaryml.com/blog/teaching-agents-to-write-maintainable-code) (2026-11-05): 4-treatment x 10-run Codex evaluation across Regex, Chess, Conduit, and GTFS.
  - `BoundaryML/baml` (`canary`): `codequality_command.rs`, `skills/baml-core/SKILL.md` (Bad/Good guidelines + check-as-you-go rule), and `tools_stow`.
  - `BoundaryML/baml-action` (`main`): `compare.baml` significance thresholds (`BRANCH_STEP=3`, `DEPTH_STEP=2`, `NPATH_STEP=4` + `>=2x`), non-blocking PR health comments.
  - `SprocketLab/slop-code-bench` (`main`, [arXiv:2603.24755](https://arxiv.org/abs/2603.24755)): `mass.py` (`cyclomatic * sqrt(sloc)` high-CC mass share) and `waste.py` (trivial wrapper detection).
- **Private reference archive (optional maintainer mirror):** `AI Video References/2026-12-05-boundary-code-quality-pg9lbGDUZUs` ([Drive folder](https://drive.google.com/drive/folders/1-8PM2BWHY93frNP_7Fgvybr-SmESCPCn), 31 ZIP members, SHA-256 readback verified).

## Adopted into deepmodebot

1. **Standalone polyglot `code_quality.py` engine:** Built zero-dependency multi-language measurement (`assets/code-quality/code_quality.py`, wired via `deepmodebot gate quality|codequality`) covering Python (AST) and brace languages (TS/JS/Rust/Go/Java/C/C++/C#/BAML/Swift/Kotlin/Zig) with cognitive, cyclomatic, bigint NPath, nesting, exits, lines, SlopCodeBench erosion (`high_cc_mass_pct`), anti-gaming `trivial_wrappers`, significance-filtered `diff`, tree-bound receipts, justified `ack`, `verdict`, and `hook-check`.
2. **Fail-closed backpressure without blind caps:** Enforced across Antigravity (`antigravity-guard.mjs`), Claude Code (`claude_guard.py`), `omp` (`omp-contain.ts`), and `slop_gate.py` — requires a fresh tree-bound receipt on ship/Stop when production functions change, hard-blocks newly added trivial pass-through wrappers (unackable), blocks severe regressions/outliers (`cognitive >= 25` or `nesting >= 5`) until simplified or recorded via concrete `ack --fn ... --reason ...`, blocks `.scratch/code-quality/` tampering and bypass flags, and surfaces all `ack` tradeoffs in `self_grill.py bundle` for Prosecutor review.
3. **Technique and playbook updates:** Added `references/techniques/code-quality.md` (fail-closed workflow, Bad/Good contrasts, anti-hill-climbing competing metrics, tradeoff rule), updated `references/playbooks/refactoring.md` (two-pass 1:1 port then metric-guided polish), and cross-linked `.deepmodebot/policy.xml` `<boundaries>` in `references/techniques/inner-loop.md`.

## Rejected or deferred claims

- **"Delete your codebase every week/quarter"** (`2:00`): speakers explicitly flagged this as hyperbole; adopted rule requires a frozen equivalence oracle first.
- **Blind numeric hard caps on complexity metrics** (`40:55`-`43:15`): rejected because hard caps incentivize micro-wrapper hill-climbing; replaced by fresh-check receipt enforcement + hard-blocked trivial wrappers + simplify-or-justify `ack` on severe regressions/outliers.
