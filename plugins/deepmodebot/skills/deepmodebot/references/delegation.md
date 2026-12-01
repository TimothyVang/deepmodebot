# Subagents, model tiers & quota guard

Read before spawning subagents or running multi-seat reviews/panels.

- **Brief contract:** Start with `Read <this installed skill>/worker.md before anything else.` Give the goal, absolute root, exclusive `owned_files`, acceptance check, and applicable principles. omp drops `AGENTS.md` for subagents; generate sticky `.omp/RULES.md` with `agents_md.py build`. Inspect every delegate's diff.
- **Fence and receipt:** Before dispatch, run `assets/worker-gate/worker_gate.py init-slice --root <repo> --worker <id> --owned '<glob1>,<glob2>'`. Set `DEEPMODEBOT_WORKER_ID` in that worker's environment. File-tool hooks enforce the fence; shell writes still rely on the brief and receipt review.
- Run `worker_gate.py verify-receipt --root <repo> --worker <id> --from-text <transcript> --strict` on the slice checkout. It compares the checkout's whole delta to the receipt; isolate parallel slices when you need independent receipts. Only a non-build-owner can defer its checks to the build owner.
- **Anti-stacking & quota cap (`assets/quota-guard/quota_guard.py plan`):** Never stack `/teamwork` or `/swarm` on top of multi-seat review/panel waves; if already inside an outer orchestrator or child subagent, run deterministic scripts and 4-lens review inline in 1 pass (`max_subagents=0`).
- An explicitly authorized omp worker needs `ALLOW_NESTED_SUBAGENTS=1` in its environment: a context hint passes `task` preflight but does not override `before_subagent_spawn`.
- **Model & effort tiers (Opus-first, cap `xhigh`; `skill://agent-harnesses/references/delegation-efficiency.md`):**
  - `S` (`low`/`medium`): search, mechanical work, local S.
  - `M` (`medium`): oracle-backed M.
  - `L` (`high`/`xhigh`, never above `xhigh`): planning, hard debug, security, final review.
  - Fable 5.2 outside panels runs only when named or after two `xhigh` failures on the same brief; skip Fast/Ultrafast.
- **Pin overhead specialists:** Use `Model: "flash_lite"` for Antigravity scouts and `"flash"` for other overhead specialists; use `@smol` in omp, `haiku` (`sonnet` max) in Claude, and `gpt-6-luna` in Codex when available. The omp and active Antigravity hooks supply their low-tier defaults and worker kickoff prefix; Claude's hook blocks unauthorized nested spawns but does not pick a model.
- Keep overhead reviews to 2–4 batched tool turns. Reserve `inherit` / `pro` / Opus / Astra for the main agent, hard coding slices, or explicit high-tier review.
- **Delegate only when it pays:** Multi-agent runs cost ~15x chat + cold cache. Keep `<=150`-line, 1-file, coupled, and hard reasoning inline; use 1 `prosecutor-bundle.md` `flash`/`@smol` reviewer for `M` (`151–600` lines), delta-only re-review (`git diff <last_sha>..HEAD`), `<=2` parallel worktrees, and `.scratch/quota-guard/` checkpoints to prevent `429` cold respawns.
- **Panel seats & quota hygiene:** Reserve the 3-seat panel strictly for the final green merge SHA, and pin verifiers to fast low-tier models (`Model: "flash"` in Antigravity; `@smol` / `claude-haiku-5-5-high` / `gpt-6-luna` / `gemini-4-flash` across families when available; escalate to `opus`/`fable`/`neon-xhigh` only when explicitly requested by the user). Check quota (`omp usage`/`/usage`/`/status`), `/clear` between tasks, switch models at clean boundaries, reuse warm reviewers, and rotate family on 429s.
