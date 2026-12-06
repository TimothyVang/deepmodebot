# inner-loop

**Use when:** hardening a repo's inner loop so coding agents stop shipping AI code slop; auditing fast local checks before starting an unattended goal loop (`assets/loop/loop.py`), `run-a-goal`, `work-a-queue`, or `/goal`; or converting repeated review findings into deterministic gates.

An outer loop (`loop.py`, `run-a-goal`, `work-a-queue`, `/goal`) multiplies whatever the inner loop permits. When the inner loop accepts untyped shapes, inline suppressions, swallowed exceptions, single-caller wrappers, or unverified behavior, automating the outer loop produces slop faster. Turn the inner loop into a deterministic constraint system before scaling iterations.

1. **Audit the repo's inner loop.** Run `python -B "<this skill>/assets/loop/loop.py" audit <root> --json` (`py -3 -B` on Windows) to inventory four layers and protected configs:
   - Fast static gates (typechecker, linter, custom structural rules).
   - Behavioral test suite.
   - Commit-time hooks.
   - Live verification (`verify-<app>` skill or direct app/CLI execution).
   - Guardrail configs (`tsconfig.json`, `ruff.toml`, `biome.json`, `eslint.config.*`, `pyproject.toml` tool sections, hook configs) that agents must not weaken.
   Done when the audit report is captured and every missing layer or unprotected config is listed.
2. **Push rules down the constraint pyramid.** Enforce invariants at the lowest deterministic layer (`references/principles/encode-lessons-in-structure.md`):
   - Types and narrow boundaries (`references/principles/type-system-discipline.md`, `references/principles/boundary-discipline.md`). Parse untrusted data at entry boundaries and make illegal states unrepresentable instead of scattering defensive checks.
   - Actionable lint and structural checks. Ban error-prone APIs, layer violations, and dead compatibility shims with scripts or lint rules whose failure message names the exact replacement API or fix.
   - Fast behavioral and invariant tests (`references/principles/test-behavior-not-implementation.md`). Assert observable outputs and edge-case invariants rather than mock call counts.
   - Live artifact proof (`references/principles/prove-it-works.md`). Drive the real CLI, service, or UI through its `verify-<app>` skill or entrypoint.
   - Thin prose last (`references/techniques/correct.md`). Keep `AGENTS.md` and `CODING_STANDARDS.md` only for judgment calls no check can express.
   Done when each rule sits at the lowest layer that can check it and every custom check prints how to fix a violation.
3. **Close code-slop escape hatches in checks (0 tokens).** Run `python -B "<this skill>/assets/local-ci/slop_gate.py" --root <root>` (or the compiled Rust `native/dmb-gate` binary) in `.deepmodebot/ci.yml` and git `pre-commit` (`project_setup.py --install-hooks`) so every diff fails closed before any LLM review:
   - Inline type or lint suppressions (`# type: ignore`, `# pyright: ignore`, `# noqa`, `# pylint: disable`, `# nosec`, `@ts-ignore`, `@ts-expect-error`, `eslint-disable`, `biome-ignore`, `#[allow(`, `// nolint`), swallowed exceptions (`except:` / `except Exception: pass`), and `TODO`/`FIXME`/`NotImplementedError` stubs (via `loop.py` `scan_text_slop`).
   - Hardcoded secrets (AWS/GitHub/AI/Stripe keys, PEM private keys), unpinned `@main`/`@master` GitHub Actions, unsafe sinks (`eval`/`innerHTML`/`subprocess.run` without `timeout=`), TS `as any`, Rust `.unwrap()`, and Go `_ = err`.
   - Test theater (empty tests, 0-assertion tests, `assert True`, `assertEqual(x, x)`) and newly added god-functions (`>120` lines or nesting `>5`).
   - Reward-hacking escapes across all domains (`assets/reward-guard/reward_guard.py`, `deepmodebot gate reward`):
     - Quality and coverage bypasses (`--cov-fail-under < 50`, `--min-iou < 0.50`, `--no-cov`, `go test -run=^$`).
     - Unattended snapshot overwrites (`--update-snapshots`, `jest/vitest -u`, `cargo insta accept`) and `package.json` no-op test scripts (`echo`, `true`, `exit 0`).
     - Weakened typecheck and CI configs (`continue-on-error: true`, strictness off in `tsconfig`/`mypy`/`pyright`, `#![allow(warnings)]`).
     - Production test-runner or TLS/FK bypasses (`PYTEST_CURRENT_TEST`, `verify=False`), E2E `/api/` route stubbing, ML train-on-test leakage, and missing outer-supervisor Ed25519 judge sign-off.
   - Polyglot auto-linters on changed files only (`ruff`, `shellcheck`, `node --check`), `perf_audit.py` high findings, `ui_audit.py` P0/P1 findings, `<boundaries>` import rules, `<budgets>` size caps, and guardrail config-tamper locks (`.deepmodebot/policy.xml`).
   - Multi-surface prompt guardrails (`assets/guardrails/guardrails.py`, `deepmodebot gate guardrails`, `references/100-ai-guardrails.md`): 100 deterministic code + non-code rules (`AI001`-`AI100`) plus repo `.deepmodebot/guardrails/*.md` prompt linters that reply with mandatory `<guardrail-directives>` prompts.
   - Fail-closed complexity backpressure (`assets/code-quality/code_quality.py` `diff` / `ack` / `verdict`, `references/techniques/code-quality.md`): requires a fresh tree-bound receipt on ship/Stop, hard-blocks newly added trivial forwarding wrappers, and blocks unacked severe regressions/outliers (`slop_gate.py` + hooks) without blind numeric caps; enforce package/module dependency graphs via `.deepmodebot/policy.xml` `<boundaries>`.
   Done when a planted suppression, secret, or 0-assertion test fails `slop_gate.py` and guardrail configs are protected.
4. **Split fast feedback from full acceptance.** Keep `fast_check` (types, lint, structural checks, fast unit tests) under roughly 30 seconds so every edit gets immediate feedback, and wire it into commit hooks with **pre-commit** (`references/techniques/pre-commit.md`). Keep slower integration suites and live runtime checks in `check` so static checks alone never count as done.
   Done when `fast_check` and `check` both run from the project root and fail on a planted fault.
5. **Bind outer goal loops to the hardened inner loop.** Before launching `loop.py`, `run-a-goal` (`references/playbooks/run-a-goal.md`), or `self-authoring` (`references/playbooks/self-authoring.md`):
   - Generate a new goal contract (`python -B "<this skill>/assets/loop/loop.py" audit <root> --write-goal .scratch/goals/<slug>.md`, `py -3 -B` on Windows) with `fast_check`, `check`, and `protect` naming every test, fixture, and check script. (`--write-goal` refuses to overwrite an existing goal file; edit existing goal files directly.)
   - Keep `forbid_slop: true` and `protect_configs: true` enabled (`protect_configs` defaults to `true` except when `protect: none`, where it defaults to `false` unless set explicitly); set `revert_on_fail: true` on a clean tree when failed attempts must reset automatically between iterations.
   - Run `python -B "<this skill>/assets/loop/loop.py" check <goal.md>` once to verify the contract parses, protects configs, and fails on the unfixed state. (`loop.py check` exits `0` for normal gate pass/fail status—inspect its printed output—and exits `4` if a check command mutates protected files or guardrail configs.)
   - When an outer loop or review hits the same failure class twice, pause fan-out and encode a permanent check via **correct** (`references/techniques/correct.md`).
   - To improve an already-passing repo across code and non-code surfaces, run the 3-stage loop (`loop.py improve [path_or_goal] [--cycles N]`: `audit_and_build` -> `critique_and_harden` -> `simplify_and_prove`).
   Done when `loop.py check` (or the outer loop's gate) validates the contract and proves a red-to-green path without weakening any check.

**Done when** the repo's inner loop enforces fast static checks, anti-slop guards, behavioral tests, and live artifact proof, and any outer goal loop is wired to fail closed on them.

**Output:** audit summary, checks added or tightened, slop escape hatches closed, red-to-green proof, and goal-loop contract status.
