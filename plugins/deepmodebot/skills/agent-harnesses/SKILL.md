---
name: agent-harnesses
description: "Cited facts for omp, Claude Code, Codex, Antigravity SDKs/harnesses, hooks, permissions, delegation tiers, MCP/ACP/A2A/WebMCP, and LangChain/LangGraph/Deep Agents."
metadata:
  as-of: "2026-11-26"
---

# Harnesses, protocols, and AI-native tooling

Vendor docs change daily. Before relying on a dated fact here, run `dmb trending docs --skill agent-harnesses [words]`. It lists new and changed pages for the docs this skill tracks, or the pages matching your words. Read the page, then act.

Read when configuring or scripting omp, Claude Code, Codex, or Antigravity (`agy`), translating omp tool names, or touching MCP/ACP/A2A/WebMCP, SDKs, hooks, sandboxes, or delegation tiers. Checked 2026-11-11 (omp 18.18.9, Claude Code 2.1.322, codex-cli 0.163.0) and 2026-11-13 (Antigravity docs). Recheck flags/paths before building; `[inference]` and `[unverified]` mean what they say.

| File | Read when |
|---|---|
| `references/omp.md` | Running in omp, scripting `omp -p`, omp hooks, approval modes, `task` agents, `omp acp` |
| `references/claude-code.md` | Running in Claude Code, `claude -p`, the Agent SDK, `.claude/` settings, hooks, permissions, plugins |
| `references/codex.md` | Running in Codex CLI, IDE, app, or cloud; `codex exec`, `config.toml`, sandbox and approvals, plugins |
| `references/antigravity.md` | Running in Google Antigravity (App, CLI `agy`, IDE), `agy -p`, `agy acp`, `.agents/`, `hooks.json`, `mcp_config.json`, plugins |
| `references/sdks.md` | Installing or embedding Antigravity, Claude Agent, Codex, or omp SDKs; package names, tool APIs, isolated setup, CLI versus SDK auth, and local smoke checks |
| `references/protocols.md` | Building, configuring, testing, or securing MCP servers and clients; ACP; A2A; WebMCP |
| `references/ai-native-tooling.md` | Portable `AGENTS.md` and Agent Skills, plugin and marketplace formats, other harnesses (Gemini, Antigravity, Cursor, Copilot, OpenCode, Amp, Goose, Zed, Devin, Kiro), browser automation, docs for agents, orchestrators |
| `references/self-authoring.md` | Writing prompts, commands, or skills from inside a session; native goal and loop modes (`/goal`, `/loop`, ralph-loop, `/autoresearch`); headless loop flags and cost caps; skill spec and validation; self-modification risks |
| `references/delegation-efficiency.md` | Whether to delegate; which model and effort per task type in omp, Claude Code, Codex, and Antigravity; current model line-ups and prices; subscription limits; caching and token-saving; spend caps |
| `references/langchain-ecosystem.md` | Choosing `create_agent` / `createAgent`, `StateGraph` or Deep Agents; Python/TS version boundaries; tools vs skills vs subagents; middleware routing; persistence, interrupts/replay, MCP adapters, LangSmith evals/deployment; applying patterns to bounded loops without an SDK |
| `references/ai-sdk-selection.md` | Choosing an AI SDK by application: typed Python, TypeScript streaming UI, agent runtime, coding harness, durable graph or Microsoft/Gemini integration; auth, telemetry and verification tradeoffs |

## Cross-harness map

| deepmodebot needs | omp | Claude Code | Codex | Antigravity |
|---|---|---|---|---|
| Add its marketplace | `omp plugin marketplace add TimothyVang/deepmodebot` | `/plugin marketplace add TimothyVang/deepmodebot` | `codex plugin marketplace add TimothyVang/deepmodebot` | none (installs from GitHub URL or path) |
| Install deepmodebot | `omp plugin install deepmodebot@deepmodebot` | `/plugin install deepmodebot@deepmodebot` | `codex plugin add deepmodebot@deepmodebot` | `agy plugin install ./plugins/deepmodebot` (from clone; or `.../tree/main/plugins/deepmodebot`) |
| Start deepmodebot | `/deepmodebot:deep <task>` | `/deepmodebot:deep <task>` | `$deepmodebot:deepmodebot <task>` (plugin `commands/` don't load) | `/deep <task>` |
| Read a skill file | `skill://<name>/<path>` | `${CLAUDE_PLUGIN_ROOT}/skills/<name>/<path>`, or relative to the skill folder | Real path from the skill list Codex shows | `~/.gemini/config/plugins/deepmodebot/skills/<name>/<path>` (or `omp_resolve`) |
| Invoke a skill | `/skill:<name>` | `/<name>`; plugin skills `/deepmodebot:<name>` | `$<name>`; plugin skills `$deepmodebot:<name>` | `/<name>` (plugin ID `deepmodebot:<name>`) |
| Context file | `AGENTS.md`/`CLAUDE.md` walking up to the repo root, `.omp/AGENTS.md`; subagents get only `.omp/RULES.md` | `CLAUDE.md`, `.claude/rules/*.md`; `AGENTS.md` only when no `CLAUDE.md` exists | `AGENTS.md` (and `AGENTS.override.md`) from repo root down to cwd, 32 KiB cap; no `CLAUDE.md` | `AGENTS.md` and `GEMINI.md` up to repo root; `~/.gemini/config/` |
| Project skills (verify skills) | `.omp/skills/<name>/` (also reads `.claude/`, `.codex/`, `.agents/` skills) | `.claude/skills/<name>/` only | `.agents/skills/<name>/` (sandbox makes `.agents` read-only) | `.agents/skills/<name>/` up to repo root (`.gemini/skills/` ignored) |
| User skills | `~/.omp/agent/skills/` | `~/.claude/skills/` | `~/.agents/skills/` | `~/.gemini/config/skills/` (CLI `~/.gemini/skills/` shadows workspace) |
| Subagents | `task`; agents `scout`, `researcher`, `reviewer`, `task`, `sonic` | `Agent`; `Explore`, `Plan`, plugin `researcher`/`scout` | `spawn_agent`; `explorer`, `worker`, `default`; spawns only when told | `invoke_subagent`; plugin `scout`, `researcher`, `reviewer`, `security-reviewer`; `research`, `browser`, `self` |
| Todo list | `todo` (main session only) | `TaskCreate`/`TaskUpdate`, or `TodoWrite`; may be off on current models | Plan tool, `/plan` | App task artifact; repo checklist in CLI |
| Ask the user | `ask` (interactive only) | `AskUserQuestion` (not in `-p`) | `request_user_input` (Plan mode only) | `ask_question` (interactive; skipped in `-p`) |
| Headless run on the subscription | `omp -p --mode json`; never `--api-key` | `claude -p --output-format json`; unset `ANTHROPIC_API_KEY`, no `--bare` | `codex exec --json`; unset `OPENAI_API_KEY` and `CODEX_API_KEY` | `agy -p "..." --output-format json` (cached sign-in; unset `GEMINI_API_KEY`) |
| Fence writes to the root | No sandbox; deepmodebot's `skill://deepmodebot/assets/contain/omp-contain.ts` hook (`dmb hook omp`) | deepmodebot's plugin `hooks/hooks.json` (`dmb hook claude`) plus skill hook; `permissions.blockWritesOutsideWorkingDirectories`; sandbox off on native Windows | `-s workspace-write` plus `[sandbox_workspace_write] exclude_tmpdir_env_var = true`, `exclude_slash_tmp = true` | plugin `hooks.json` (`dmb hook agy`); `--sandbox`, `allowNonWorkspaceAccess: false` |
| Hook that blocks a tool call | `.omp/hooks/pre/*.ts`, `tool_call` returns `{ block: true, reason }` | `PreToolUse` in settings, plugin `hooks/hooks.json`, or skill frontmatter; `permissionDecision: "deny"` | `PreToolUse` in `.codex/hooks.json` after the user trusts it; path is inside `tool_input.command` | `PreToolUse` in `.agents/`, `~/.gemini/config/`, or plugin `hooks.json`; exit `0` + `decision: "deny"` |
| MCP servers | `.omp/mcp.json`, `~/.omp/agent/mcp.json`; imports Claude, Codex, Cursor, VS Code configs; `/mcp` | `.mcp.json` (project), `claude mcp add -s local\|project\|user` | `[mcp_servers.<name>]` in `config.toml`; `codex mcp add` | `.agents/mcp_config.json`, `~/.gemini/config/mcp_config.json`, plugin `mcp_config.json`; `/mcp` |
| ACP | Native: `omp acp` | Adapter `agentclientprotocol/claude-agent-acp` | Adapter `agentclientprotocol/codex-acp` | Native: `agy acp` (`agy acp --login`) |
| Worktrees | `.worktrees/<branch>` (deepmodebot); isolated `task` subagents | `claude -w <name>` makes `.claude/worktrees/<name>/` in the repo | The app defaults to `$CODEX_HOME/worktrees` (outside the repo); use `.worktrees/` | `.worktrees/<branch>`; `invoke_subagent` `Workspace: "branch"` |
| Session store you must not treat as yours | `~/.omp/agent/sessions/` (`local://`, `artifact://`) | `~/.claude/projects/`, `~/.claude/plans/` | `~/.codex/sessions/` | `~/.gemini/antigravity*/brain/`, `${PLUGIN_DATA}` |

## Rules that hold in every harness

- deepmodebot's `## Hard invariants, Containment & Autonomy` section (`SKILL.md`) wins over any harness default: scratch in `<root>/.scratch/`, worktrees in `<root>/.worktrees/`, never system temp. Codex and Claude Code both make temp dirs writable by default.
- Subagents in every harness start without your conversation. Put the goal, root, files, rules, and acceptance check in the brief.
- deepmodebot's own model runs use the user's subscription. SDK applications have separate provider/authentication requirements; follow `references/sdks.md` and obtain explicit approval for API billing. Never assume a CLI subscription authorizes an SDK product.
- Secrets and logins follow `skill://secrets-and-auth` in every harness: never read or print a value, inject at run time, one scoped identity per agent. It lists the per-harness settings (Claude Code sandbox and deny rules, Codex `shell_environment_policy`, omp `secrets.enabled`, Antigravity OS sandbox and `Deny` rules).
- Translate, don't skip: when a step names an omp tool your harness lacks, use the mapped tool above; when nothing maps, do the step by hand and say so.
