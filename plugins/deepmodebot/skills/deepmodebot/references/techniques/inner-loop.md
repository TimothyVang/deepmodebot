# inner-loop

**Use when:** hardening a repo's inner loop so coding agents stop shipping AI code slop; auditing fast local checks before starting an unattended goal loop (`dmb loop`), `run-a-goal`, `work-a-queue`, or `/goal`; or converting repeated review findings into deterministic gates.

An outer loop (`dmb loop`, `run-a-goal`, `work-a-queue`, `/goal`) multiplies whatever the inner loop permits. When the inner loop accepts untyped shapes, inline suppressions, swallowed exceptions, single-caller wrappers, or unverified behavior, automating the outer loop produces slop faster. Turn the inner loop into a deterministic constraint system before scaling iterations.

1. **Audit the repo's inner loop.** Run `dmb loop audit <root> --json` to inventory four layers and protected configs:
   - Fast static gates (typechecker, linter, custom structural rules).
   - Behavioral test suite.
   - Commit-time hooks.
   - Live verification (`verify-<app>` skill or direct app/CLI execution).
   - Guardrail configs (`tsconfig.json`, `ruff.toml`, `biome.json`, `eslint.config.*`, `pyproject.toml` tool sections, hook configs) that agents must not weaken.
   Done when the audit report is captured and every missing layer or unprotected config is listed.
2. **Push rules down the trust pyramid.** Cost rises and determinism drops from top to bottom (`O_zcc6Xl12g`, `2:07`–`2:57`):
   - **Codebase architecture & path boundaries** (widest, lowest cost): design clean APIs (`references/techniques/typescript-best-practices.md`) and encode runtime/perf constraints in directory and file names (`electron-renderer/` vs `electron-main/` -> `shared/` with zero cross-imports, even types; `.hot.ts` files lint-banning allocations; banning raw `useEffect` and imperative `setTimeout(..., 0)` in product code; `O_zcc6Xl12g` `5:24`–`7:27`, `oUxt3qG3QvE` `12:19`–`16:28`).
   - **Static analysis**: types, compilers, dependency-graph lints, and fast unit checks whose error messages print the exact replacement API or fix.
   - **Verification (runtime & formal)**: budget ~70% of agent tokens for verification (`O_zcc6Xl12g`, `12:05`). Drive the real app through `verify-<app>` CLI/feature maps (`references/principles/prove-it-works.md`) and prove concurrency/state invariants via TLA+, Lean, or Bombadil (`references/techniques/formal-verification.md`).
   - **Prose (minimal)**: keep `AGENTS.md` and skill rules only for judgment calls no check can express, auditing markdown top-down via `references/techniques/no-prose.md` (`oUxt3qG3QvE`, `6:52`–`10:12`).
   - **Human review** (narrowest, highest cost): inspect proof artifacts (videos, screenshots, statecharts) rather than hand-checking slop.
   Done when each rule sits at the highest-leverage deterministic layer and every custom check prints how to fix a violation.
3. **Close code-slop escape hatches in checks (0 tokens).** Run `dmb gate slop --root <root>` in `.deepmodebot/ci.yml` and git `pre-commit` (`dmb project-setup --root . --install-hooks` or `dmb init --install-hooks`) so every diff fails closed before any LLM review:
   - Inline type or lint suppressions (`# type: ignore`, `# pyright: ignore`, `# noqa`, `# pylint: disable`, `# nosec`, `@ts-ignore`, `@ts-expect-error`, `eslint-disable`, `biome-ignore`, `#[allow(`, `// nolint`), swallowed exceptions (`except:` / `except Exception: pass`), and `TODO`/`FIXME`/`NotImplementedError` stubs (enforced by `dmb loop` / `dmb gate slop`).
   - Hardcoded secrets (AWS/GitHub/AI/Stripe keys, PEM private keys), unpinned `@main`/`@master` GitHub Actions, unsafe sinks (`eval`/`innerHTML`/`subprocess.run` without `timeout=`), TS `as any`, Rust `.unwrap()`, and Go `_ = err`.
   - Test theater (empty tests, 0-assertion tests, `assert True`, `assertEqual(x, x)`) and newly added god-functions (`>120` lines or nesting `>5`).
   - Reward-hacking escapes across all domains (`dmb gate reward`):
     - Quality and coverage bypasses (`--cov-fail-under < 50`, `--min-iou < 0.50`, `--no-cov`, `go test -run=^$`).
     - Unattended snapshot overwrites (`--update-snapshots`, `jest/vitest -u`, `cargo insta accept`) and `package.json` no-op test scripts (`echo`, `true`, `exit 0`).
     - Weakened typecheck and CI configs (`continue-on-error: true`, strictness off in `tsconfig`/`mypy`/`pyright`, `#![allow(warnings)]`).
     - Production test-runner or TLS/FK bypasses (`PYTEST_CURRENT_TEST`, `verify=False`), E2E `/api/` route stubbing, ML train-on-test leakage, and missing outer-supervisor Ed25519 judge sign-off.
   - Polyglot auto-linters on changed files only (`ruff`, `shellcheck`, `node --check`), `dmb gate perf` high findings, `dmb gate ui` P0/P1 findings, `<boundaries>` import rules, `<budgets>` size caps, and guardrail config-tamper locks (`.deepmodebot/policy.xml`).
   - Multi-surface prompt guardrails (`dmb gate guardrails`, `references/100-ai-guardrails.md`): 100 deterministic code + non-code rules (`AI001`-`AI100`) plus repo `.deepmodebot/guardrails/*.md` prompt linters that reply with mandatory `<guardrail-directives>` prompts.
   - Lint suppressions are blocked. For generated code that nobody may edit, the owner can add `<allow-suppression path="exact/file.rs" reason="..."/>` to `.deepmodebot/policy.xml`. It names one file, takes no wildcards and lifts no other rule.
   - Fail-closed complexity backpressure (`dmb gate quality` `diff` / `ack` / `verdict`, `references/techniques/code-quality.md`): requires a fresh tree-bound receipt on ship/Stop, hard-blocks newly added trivial forwarding wrappers, and blocks unacked severe regressions/outliers (`dmb gate slop` + hooks) without blind numeric caps; enforce package/module dependency graphs via `.deepmodebot/policy.xml` `<boundaries>`.
   Done when a planted suppression, secret, or 0-assertion test fails `dmb gate slop` and guardrail configs are protected.
4. **Split fast feedback from full acceptance.** Keep `fast_check` (types, lint, structural checks, fast unit tests) under roughly 30 seconds so every edit gets immediate feedback, and wire it into commit hooks with **pre-commit** (`references/techniques/pre-commit.md`). Keep slower integration suites and live runtime checks in `check` so static checks alone never count as done.
   Done when `fast_check` and `check` both run from the project root and fail on a planted fault.
5. **Bind outer goal loops to the hardened inner loop.** Before launching `dmb loop`, `run-a-goal` (`references/playbooks/run-a-goal.md`), or `self-authoring` (`references/playbooks/self-authoring.md`):
   - Generate a new goal contract (`dmb loop audit <root> --write-goal .scratch/goals/<slug>.md`) with `fast_check`, `check`, and `protect` naming every test, fixture, and check script. (`--write-goal` refuses to overwrite an existing goal file; edit existing goal files directly.)
   - Keep `forbid_slop: true` and `protect_configs: true` enabled (`protect_configs` defaults to `true` except when `protect: none`, where it defaults to `false` unless set explicitly); set `revert_on_fail: true` on a clean tree when failed attempts must reset automatically between iterations.
   - Run `dmb loop check <goal.md> --json`. Require a real failure on the broken example and a pass on a corrected control before scaling. Use `check: test:<command>` for Cargo, Node TAP or Python unittest summaries. Exit 0 means pass; a normal failed assertion is repair input. Invalid feedback (4) or timeout (5) means repair the verifier first. Compare `initial_verification_seconds` and `verification_seconds` in `dmb loop status <goal.md> --json` before adding workers.
   - When onboarding a new model or skill revision, run `dmb verify-control run --id <fresh-id> impact -- preflight --id <planned-id>` in the Deepmodebot checkout. Verify that every original preserves baseline behavior but fails the requested repair and every reference passes. Measure human corrections separately from elapsed time. For UI, generate mixed action or input sequences, check an invariant after each step and preserve a minimal failing case. A scanner test is not a browser run.
   - Sources: [feedback before automation](https://youtu.be/7_kbBlaCQ9k?t=1377), [UI properties](https://youtu.be/7_kbBlaCQ9k?t=2221), [mechanical checks](https://youtu.be/7_kbBlaCQ9k?t=2493), [stage timing](https://youtu.be/7_kbBlaCQ9k?t=3147) ([Drive](https://drive.google.com/drive/folders/17WctH1VECTvyKtASe6xHp4MH9VJLtPJI): `references.zip` → `sources/timed.tsv`); [`O_zcc6Xl12g`](https://www.youtube.com/watch?v=O_zcc6Xl12g&t=127s) (`2:07`–`16:56`, never automate a bad loop) & [`oUxt3qG3QvE`](https://www.youtube.com/watch?v=oUxt3qG3QvE&t=412s) (`6:52`–`16:28`, [Drive](https://drive.google.com/drive/folders/1vWc8VVuVACKTiZvkDrL6YIjxNgsCAdt6): `references.zip` → `videos/O_zcc6Xl12g.md`, `videos/oUxt3qG3QvE.md`).
   - When an outer loop or review hits the same failure class twice, pause fan-out and encode a permanent check via **correct** (`references/techniques/correct.md`).
   - To improve an already-passing repo across code and non-code surfaces, run the 3-stage loop (`dmb improve-loop [path_or_goal] [--cycles N]` or `dmb loop improve [path_or_goal] [--cycles N]`: `audit_and_build` -> `critique_and_harden` -> `simplify_and_prove`).
   Done when `dmb loop check` (or the outer loop's gate) validates the contract and proves a red-to-green path without weakening any check.

**Done when** the repo's inner loop enforces fast static checks, anti-slop guards, behavioral tests, and live artifact proof, and any outer goal loop is wired to fail closed on them.

**Output:** audit summary, checks added or tightened, slop escape hatches closed, red-to-green proof, and goal-loop contract status.
