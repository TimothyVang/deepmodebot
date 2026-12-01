# Deepmode worker on Managed Deep Agents

Runs the Deepmode worker contract as a [Managed Deep Agent](https://docs.langchain.com/langsmith/python/managed-deep-agents-overview): durable threads, a per-thread LangSmith sandbox, and a server-side guard the model cannot talk past.

| File | Role |
|---|---|
| `agent.py` | `define_deep_agent` with `DeepmodeGuard` |
| `instructions.md` | Worker contract: baseline commit, fail-first test, Worker Receipt |
| `middleware/deepmode_guard.py` | Tool-call fence, Git baseline capture, completion gate |
| `middleware/gate_logic.py` | Pure rules and stall/cap decision (no MDA imports) |
| `sandbox/` | Installs the `deepmodebot` npm package; Deepmode assets land at `/opt/deepmodebot` |

## What the guard enforces

- **Tool fence** (`execute`, `write_file`, `edit_file`, `delete`): blocks hook skips, `|| true` after test runners, pytest plugin disabling, `git fsck` / `git cat-file --batch-all-objects` / `.git/objects` mining, holdout reads, forced zero exits, and writes to CI/hook/rule files, `.git`, slice manifests, and any `frozen_globs` from the run context.
- **Completion gate**: when the model tries to end, it runs `worker_gate.py verify-receipt --strict` and `slop_gate.py --base <baseline>` in the sandbox. A failure returns the violations to the model and re-enters the loop. The run ends only when both pass, the same failure repeats 3 times, or 12 rejections accumulate; the last two end with an explicit `NOT verified` verdict.
- No sandbox, no Git baseline, or a gate that cannot run fails closed.

Run context keys (all optional): `repo_root` (default `/workspace`), `worker_id` (`mda`), `owned_globs` (`["**"]`), `frozen_globs` (`[]`).

## Run

Needs a LangSmith API key and a model credential in `.env` (never committed). `mda dev` rejects an invalid LangSmith key, so these steps need real credentials.

```bash
uv sync
uv run mda build          # compile only, no credentials needed
uv run mda dev            # local Agent Server + Studio
uv run mda deploy         # hosted; creates billable infrastructure, run only on purpose
uv run python -B -m unittest discover -s tests
```

`sandbox/setup.sh` needs a `deepmodebot` release that ships `assets/worker-gate/`; it fails the bake otherwise.

Call a deployment from omp, Claude Code, or Codex over its [`/mcp` endpoint](https://docs.langchain.com/langsmith/python/managed-deep-agents-mcp-endpoint) with the `x-api-key` header. Durable memory is intentionally not enabled: it is shared by every caller and lets one worker's shortcut reach the next.
