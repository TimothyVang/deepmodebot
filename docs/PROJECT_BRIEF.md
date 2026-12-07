# deepmodebot: project brief

Start here if you're new to this repo, human or agent. `/deepmodebot:contribute` reads this file first.

Last refreshed: 2026-12-07. The manifest and live issue board are authoritative for the current version and available work.

## What and why

deepmodebot is an MIT plugin and native Rust CLI (`dmb`) for coding agents. Its skills take a task from an idea through a spec, tickets, implementation, review and recorded proof. Its local GitHub App bot runs ACP agents on the user's subscriptions to discuss issues, fix and review the owner's PRs, and merge them through a verifier panel and a code-enforced gate.

The product is the agent's behavior, not only its native Rust CLI. A wording change can change that behavior and needs proof on a real task.
## Who it's for

- Developers using omp, Claude Code, Codex, Google Antigravity (`agy`, App, IDE), or another harness that loads `SKILL.md` skills.
- Repo owners who want their own PRs reviewed and landed, with evidence in the thread.
- Maintainers opening a project to contributors and people contributing with or without an agent.

The workflow that must never break is installing the plugin, running `/deep <task>`, and getting an observable result with proof.

## Status

Read `plugins/deepmodebot/.claude-plugin/plugin.json` for the release version. Both marketplace manifests must agree with it. Do not copy a version number into this brief.

Run evidence lives in `evals/results/` and merged PR threads. A reseller must obtain its own deployment evidence. Contributor PRs receive review comments only; their code is not run by write-enabled agents, and a maintainer decides whether to merge.
Post-overhaul evaluation status (0.11.x): committed 2026-11-12 and 2026-11-15 eval reports predate the pure-Rust `dmb` migration. Post-overhaul routing evals (`dmb eval-routing`, `evals/routing/cases.json`) and live agent journeys for newer features (`dmb start`/`note`/`prove`/`checkpoint`/`resume`, `sme-review`, `dmb map`, `dmb loop` sprint/fallback gates, native Antigravity plugin) have not yet been re-run against the compacted `<15 KB` `SKILL.md`.

Known gaps reserved for contributors:

- Actual macOS and Linux autostart runs (#38 and #39).
- The wizard library on macOS bash 3.2 (#40).
- Live git-guard hook exercises in omp and Claude Code (#41 and #42).
- Exact GitLab tracker commands (#43).
- Checker edge cases (#44) and additional overlap/path test coverage (#45).

`cargo test --manifest-path native/Cargo.toml -p dmb-tools` already covers claim lifecycle, competing claims, expiry, assignee fallback and excluding only the caller's own claim. Do not duplicate that work.

[ROADMAP.md](../ROADMAP.md) is a snapshot. Read an issue, its claims and open PRs before claiming it. Issues without `help wanted` are not part of the contributor queue.

## Architecture map

| Path | Responsibility | Entry point |
|---|---|---|
| `plugins/deepmodebot/skills/deepmodebot/` | Main routing, autonomy and engineering workflows | `SKILL.md`, `references/catalog.md` |
| `references/playbooks/`, `references/techniques/`, `references/principles/` under the main skill | Task flows, reusable operations and decision rules | The path selected by `SKILL.md` |
| `plugins/deepmodebot/.antigravity-plugin/`, `agents/`, `hooks.json`, `mcp_config.json` | Native Google Antigravity plugin manifest, subagent roles, containment hook (`dmb hook agy`), and OMP MCP bridge (`dmb mcp omp`) | `plugin.json`, `hooks.json` |
| `plugins/deepmodebot/skills/agent-harnesses/`, `software-architecture/`, `secrets-and-auth/`, `cloud-devsecops/`, `domain-rules/`, `frontend-ui/` | Cited domain references | Each skill's `SKILL.md` |
| `native/crates/dmb-tools/src/github_app/` | App identity, polling, ACP conversations, verification and merge gates (`dmb github-app`) | `bot.rs`, `ghapp.rs`, `install.rs` |
| `native/crates/dmb-tools/src/pr_thread.rs` | Text and 8-bit displays of real PR and issue threads (`dmb pr-thread`, `dmb show-thread`, `dmb arena-tui`) | `pr_thread.rs` |
| `native/crates/dmb-orchestrate/`, `dmb-state/`, `dmb-gate/`, `dmb-hooks/`, `dmb-net/` | Containment hooks, git guards, goal loops (`dmb loop`), workspace/Orca/PR index (`dmb map`), Spec-to-100 (`dmb spec`), security/slop/UI/perf gates (`dmb gate`), and research engine (`dmb research`) | `dmb` subcommands |
| `native/crates/dmb-tools/src/dev_tools.rs`, `repo_ops.rs` | Repository gate (`dmb check`), overlap checks (`dmb pr-overlap`), roadmap generation (`dmb sync-roadmap`), trending discovery (`dmb trending`), and whitelabel builds (`dmb whitelabel`) | `dmb check`, `dmb pr-overlap`, `dmb sync-roadmap` |
| `plugins/deepmodebot/skills/project-brief/`, `contribute/` | Maintainer and contributor workflows | `SKILL.md`, `references/` |
| `plugins/deepmodebot/skills/deep-stack/` and the verification skills | Stack choices and reusable app verification | `SKILL.md` |
| `plugins/deepmodebot/commands/` | `deep`, `suggest`, `research`, `tournament`, `review-pr`, `land-pr`, `pr-thread`, `contribute`, `project-brief` | The corresponding command file |
| `brand/` | Brand inputs and SVG assets for distribution builds (`dmb whitelabel`, `dmb media`) | `brand/brand.json` |
| `evals/` | Routing, review, workflow, and outcome evaluations with committed results | `evals/README.md` |
| `trending/` | Generated repository catalog | `trending/README.md` |
| `docs/` | Published site, machine-readable documentation and images | `index.html`, `llms.txt` |
| `.omp-plugin/`, `.claude-plugin/` | Marketplace manifests | `marketplace.json` |

## Stack

Markdown holds the skills. The native Rust workspace (`native/Cargo.toml`) builds the `dmb` CLI binary (`dmb-cli`, `dmb-core`, `dmb-gate`, `dmb-hooks`, `dmb-mcp`, `dmb-net`, `dmb-orchestrate`, `dmb-state`, `dmb-studio`, `dmb-tools`). Node.js runs the npm package wrapper tests (`npm test`), and Python 3.12+ runs optional `evals/` scripts. Git, `gh`, bash and `acpx` supply CLI integrations. No hosted model service or model API key is required by the bot.
## Run and verify

Clone the repo, then keep all commands at its root:

```bash
gh repo clone TimothyVang/deepmodebot
cd deepmodebot
cargo test --manifest-path native/Cargo.toml --workspace
npm test
dmb check --root .
dmb pr-overlap claims --repo TimothyVang/deepmodebot
dmb sync-roadmap --repo TimothyVang/deepmodebot --check
dmb github-app --help
```

`dmb check --root .` runs the repository's manifest, link, white-label, line-limit, and catalog checks (and when `agy` is installed, run `agy plugin validate plugins/deepmodebot --json`). `cargo test --manifest-path native/Cargo.toml --workspace` runs unit and integration suites across all Rust crates, and `npm test` verifies the package wrapper and hook parity cases. The roadmap command checks the committed snapshot against live issues and may legitimately report drift.

Use [.omp/skills/verify-deepmodebot/SKILL.md](../.omp/skills/verify-deepmodebot/SKILL.md) (mirrored at [.agents/skills/verify-deepmodebot/SKILL.md](../.agents/skills/verify-deepmodebot/SKILL.md)) for verification procedures. Run `dmb verify-control doctor`, read the matching feature map, and capture the real agent path in a disposable project under `.scratch/`. Follow [CONTRIBUTING.md](../CONTRIBUTING.md) and include actual outcomes in the PR. Structural checks and collector tests do not replace live execution.

For bot changes, preview a read-only cycle with `dmb github-app once --repo <owner/repo> --dry-run`. Do not use a live cycle to test an untrusted contributor's code.
## Conventions

- Keep prose short and factual. Completion criteria describe observable outcomes.
- Follow `CONTRIBUTING.md` for line limits, skill frontmatter, links and checks.
- Branch `<issue number>-<slug>` for claimed tasks. Use commit subjects such as `fix(github-app): ...`.
- Reuse existing scripts and helpers rather than adding a second convention.

## Constraints and don'ts

- Write only inside the project root. Put scratch files in `.scratch/` and worktrees in `.worktrees/`.
- Upstream attribution stays in `LICENSE` and `NOTICE.md`. Do not remove legally required notices.
- Follow each reference skill's source instructions before changing exported material.
- Do not hand-edit the generated `trending/` catalog.
- Never put secrets, tokens, credentials or private user data in documentation, tests or model prompts.
- Contributor tasks carry `discussion-only` so the autonomous bot does not implement them ahead of contributors.
- Check active claims and overlapping PRs before starting, and again before opening the PR. An overlap is a coordination problem, not a reason to overwrite another person's work.

## Where help is wanted

- Cross-platform verification: #38, #39, #40, #41 and #42.
- Tracker support: #43.
- Tooling and regression coverage: #44 and #45. Read their latest scope before starting; parts may already exist.

The live lists are [help wanted](https://github.com/TimothyVang/deepmodebot/issues?q=is%3Aissue+is%3Aopen+label%3A%22help+wanted%22) and [good first issue](https://github.com/TimothyVang/deepmodebot/issues?q=is%3Aissue+is%3Aopen+label%3A%22good+first+issue%22).

## How to contribute

Install deepmodebot and run `/deepmodebot:contribute` in a clone. The agent reads this brief, finds unclaimed work, checks overlap, requests permission to claim and publish, builds the change, proves it and opens a PR. You can follow the same steps by hand. [CONTRIBUTING.md](../CONTRIBUTING.md) has the full claim and review rules.
