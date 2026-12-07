# Contributing

Anyone can improve these skills, starting with the Ai Cyber community. Changes land through pull requests.

Many people and their agents work on this repo at once. The rules below keep two people from building the same thing and make every PR easy to trust. Read [docs/PROJECT_BRIEF.md](docs/PROJECT_BRIEF.md) first: what the project is, how to run it, and what not to do.

## Flow

1. Branch from `main`.
2. Edit. Each plugin lives in `plugins/<name>/`; skills in `plugins/<name>/skills/<skill>/SKILL.md`.
3. Run `dmb check --root .`, `cargo test --manifest-path native/Cargo.toml --workspace`, and `npm test`. All must pass. There is no CI; these local runs are the gate.
4. Open a PR. Say what agent behavior you saw, what you changed, and how you tested it, including the check output.
5. A maintainer reviews and merges.

To pick up a task from the board, claim it first (sections 2 to 4 below).

## 1. Install deepmodebot

deepmodebot is an agent plugin that restates the goal, plans, proves changes on the real app, and reports with evidence.

Install the plugin in omp, Claude Code, Codex, or Google Antigravity with the commands in the Install section of [README.md](README.md).
omp, Claude Code, and Codex add the `TimothyVang/deepmodebot` marketplace then install `deepmodebot`.
Antigravity installs from GitHub (`agy plugin install https://github.com/TimothyVang/deepmodebot/tree/main/plugins/deepmodebot`) or a clone (`agy plugin install ./plugins/deepmodebot`).

You also need the GitHub CLI (`gh auth status`), Rust / Cargo (`native/Cargo.toml`) to build and test `dmb`, Node.js 18+ for `npm test`, and Python 3.12+ only if running the `evals/` suites via `dmb verify-control`.

## 2. Run `/deepmodebot:contribute`

In your clone of `TimothyVang/deepmodebot` (or bare `/contribute` in Google Antigravity, `$deepmodebot:contribute` in Codex):

```text
/deepmodebot:contribute
/deepmodebot:contribute #42
/deepmodebot:contribute something small in the docs
```

Your agent reads the brief, lists open `help wanted` issues that nobody has claimed and that don't overlap open PRs or other claims, and recommends one. Nothing public happens without your yes: the agent asks before it claims, comments, commits, pushes, or opens a PR.

Task issues carry the `discussion-only` label too. It tells this repo's bots not to build them, so they stay open for you.

## 3. Claim before you start

One issue = one branch = one PR. Claim the issue before writing code by posting this comment on it (your agent drafts it for you):

```text
<!-- deepmodebot:claim -->
Claimed by @<your-login> via /contribute
Plan: <one line>
Files: <comma-separated repo paths; a trailing "/" means a whole directory>
Expires: <YYYY-MM-DD, 7 days after posting>
```

- **Files** lists every path you expect to change. Use `dir/` for a whole directory. Be specific: other contributors' agents avoid these paths.
- A claim is active until its `Expires` date. Still working? Post a fresh claim comment with a new date.
- An issue with an assignee counts as claimed too, unless that assignee posted a claim comment on it: then only the comment counts.
- Giving up? Comment on the issue with `<!-- deepmodebot:unclaim -->` on its own line plus a short note, so someone else can pick it up. It releases only your own claim.
- Expired claims are released. The scripts stop counting a claim the day after `Expires`, even when the claimant is still assigned, and the maintainer comments that the issue is open again.
- Don't claim more than you can finish in a week. Split big tasks first.

## 4. Check for overlap, twice

Two path sets overlap when a path is equal or one is a directory (`dir/`) containing the other. Check before you start and again before you open the PR:

```bash
dmb pr-overlap check --repo TimothyVang/deepmodebot --files native/crates/dmb-tools/src/dev_tools.rs,docs/ --exclude-issue N
```

After claiming, pass `--exclude-issue <your issue>` so your own claim isn't reported. Someone else's claim on the same issue still is. Exit code `0` means no overlap. `3` means an open PR or an active claim touches the same paths; the output lists them. Coordinate on that issue or PR, or pick another task. `2` means a usage or `gh` error. To list active claims: `dmb pr-overlap claims --repo TimothyVang/deepmodebot`.
## 5. Build and prove it

Follow [docs/PROJECT_BRIEF.md](docs/PROJECT_BRIEF.md) for setup, conventions, and constraints. Before calling a change done, run the checks and prove the change on the real thing:

```bash
dmb check --root .                                                    # must pass with 0 problems
cargo test --manifest-path native/Cargo.toml --workspace              # all Rust unit + integration tests
npm test                                                              # package & hook parity suite
agy plugin validate plugins/deepmodebot --json                        # 0 errors, 0 truncation warnings
```

In `agy plugin validate plugins/deepmodebot --json`, cross-harness layout warnings for `commands` and `hooks/hooks.json` are expected for Claude Code/omp/Codex compatibility; any error or `>24 KB` truncation warning is a real failure.

A skill or playbook change is proven by running an agent with it (see "Testing a behavior change" below). A bot change is proven by `cargo test --manifest-path native/Cargo.toml -p dmb-tools` plus a `dmb github-app once --repo <owner/repo> --dry-run` preview. A platform task (macOS, Linux, a harness) is proven by the commands and output from that platform.

Passing tests alone are not proof. Show the behavior.

For runtime and evaluation verification, use [.omp/skills/verify-deepmodebot/SKILL.md](.omp/skills/verify-deepmodebot/SKILL.md) (mirrored at [.agents/skills/verify-deepmodebot/SKILL.md](.agents/skills/verify-deepmodebot/SKILL.md) for Antigravity, Codex, and other `.agents/` harnesses) and its feature map. Run `dmb verify-control doctor` before capturing real agent journeys. Preserve failed attempts and distinguish helper tests from actual model execution.
## 6. Open the PR

Use the PR template. Every PR must have:

- `Closes #N` for the issue you claimed (one issue per PR).
- **Evidence:** the exact commands you ran and their output, or screenshots, showing the change works on the real app.
- **Overlap check:** the result of `dmb pr-overlap check` against your changed files.
- **deepmodebot report:** if an agent did the work, paste its final report (goal restated, what changed, how it was proven).
- Only the files your claim named. Touching more? Update your claim first and re-run the overlap check.

## 7. Review

- **Checks** must pass, run locally before you open the PR and again after each fix: `dmb check --root .`, `cargo test --manifest-path native/Cargo.toml --workspace`, and `npm test`. Paste the output in the PR. There is no CI.
- **Overlap check:** your agent runs `dmb pr-overlap comment --repo TimothyVang/deepmodebot --pr <N>` after opening the PR, and the maintainer's agent re-runs it on open PRs. It posts or updates one comment when your PR touches the same files as another open PR or an active claim. Resolve the overlap with the other author before merge.
- **Review:** before opening a PR, your agent self-reviews its branch with deepmodebot's pr-review technique (local mode) and fixes or dismisses each finding. This repo's bots post review comments on your PR; maintainers also review with `/deepmodebot:review-pr`. Address or reply to each finding.
- A maintainer merges. The bots never merge a contributor's PR. Push follow-up commits to the same branch; don't open a second PR for the same issue.

## Without an agent

Everything above works by hand: post the claim comment, run the overlap check, fill in the PR template with your evidence.

## Roadmap

[ROADMAP.md](ROADMAP.md) is a snapshot of the task board, generated from GitHub Issues by `dmb sync-roadmap`. Edit issues, not that file.

- It goes stale between syncs. The live board is the open `help wanted` issues plus `dmb pr-overlap claims --repo TimothyVang/deepmodebot`. `/deepmodebot:contribute` reads those, not the file.
- The maintainer's agent refreshes it on every `/deepmodebot:project-brief` re-run with `dmb sync-roadmap --repo TimothyVang/deepmodebot` and ships the changed file in that run's PR.
- To see whether it is current: `dmb sync-roadmap --repo TimothyVang/deepmodebot --check`. Exit `1` means out of date.
- Leave it out of task PRs. A regenerated roadmap in every PR would overlap all the others.

## What the check enforces

- Every `SKILL.md` has `name` and `description` frontmatter, and `name` matches its folder.
- Every `references/...md` link resolves to a real file, and so does every `skill://<skill>/<file>` path (`dmb gate skill-check`, which `dmb check` runs for every skill). No `#anchor` links (omp can't read them).
- No line longer than 760 bytes (omp's `read` cuts long lines). In deepmodebot's `SKILL.md`, playbooks and techniques the limit is 600: one instruction per line.
- Every playbook and technique has a `Done when` completion criterion.
- The reference skills (`agent-harnesses`, `secrets-and-auth`, `software-architecture`, `cloud-devsecops`, `domain-rules`, `frontend-ui`) carry `metadata.as-of` in their frontmatter: the date their facts were checked. The check notes any over 120 days old; recheck the facts and restamp.
- Marketplace and plugin manifests (`.claude-plugin/plugin.json`, `.antigravity-plugin/plugin.json`, `.codex-plugin/plugin.json`, `hooks/hooks.json`, `hooks.json`, `mcp_config.json`) and flat agent definitions (`agents/*.md`) must parse and refer to shipped files. Run `agy plugin validate plugins/deepmodebot --json` when `agy` is on `PATH`.
- No upstream branding outside `LICENSE*`, `NOTICE*`, the trending catalog, the attributed `evals/workflows/` inventory and the exact cited-reference data exceptions in `native/crates/dmb-tools/src/dev_tools.rs`. Those exceptions preserve real source identities, not product-facing branding.
- The README's playbook, principle, and technique counts match the folders, `references/catalog.md` covers every playbook, principle, and technique, `commands/*.md` stays in parity with `native/crates/dmb-hooks/src/agy.rs`, and `docs/llms-full.txt` matches the files it embeds (`dmb check --root . --fix` rewrites it).
- In deepmodebot's `SKILL.md`, the body stays under 24,000 bytes (zero Antigravity truncation) and the rules above `## Routes` fit in 20,000 bytes (what Claude Code keeps after compaction). Put full lookup tables in `references/catalog.md` and long detail in `references/`.
- All Rust workspace crates pass `cargo test --manifest-path native/Cargo.toml --workspace`, and the package wrapper and hook parity cases pass `npm test`. The tests need `git`, `bash`, and `node` (omp hook cases also need `bun` and skip without it).

This repo's `.deepmodebot.json` names the repository check command, so the GitHub App bot runs it on every own PR before the panel, at the head it merges, and on trunk after the merge.

`evals/` holds routing, delivery, review-quality and workflow-coverage suites (`evals/README.md`). Rerun the affected suite via `dmb eval-routing` or `dmb verify-control run` after a behavior change and commit a report with its limits. Preserve the underlying raw artifacts.

## Keep it rebrandable

Resellers ship this repo under their own brand with `dmb whitelabel` (see `docs/rebrand.md`). When you add a name, a page section, an image or a manifest field, run `cargo test --manifest-path native/Cargo.toml -p dmb-tools` and build the example brand into a folder outside the repo: `dmb whitelabel --brand brand/examples/acme.json --out ../acme-review --apply`. It must pass with 0 leftovers.

A line that names the product grows when a reseller's names are longer. The whitelabel checks validate brand length bounds and fail on any Markdown line that would pass 760 bytes. Split any line it reports.
## Testing a behavior change

A wording change can change what agents do. Before a PR that changes a playbook or technique, run the change on a throwaway repo with a small planted bug:

```bash
omp -p --plugin-dir plugins/deepmodebot "/deepmodebot:deep <task that exercises your change>"
claude -p "/deepmodebot:deep <task>" --plugin-dir plugins/deepmodebot
codex exec "\$deepmodebot:deepmodebot <task>"   # after `codex plugin marketplace add <this checkout>` and `codex plugin add deepmodebot@deepmodebot`
agy -p "/deep <task>"                           # after `agy plugin install ./plugins/deepmodebot` and `agy plugin validate plugins/deepmodebot --json`
```

Report what the agent did before and after in the PR. For bigger changes, follow the Eval playbook (`plugins/deepmodebot/skills/deepmodebot/references/playbooks/eval.md`).

## Style for skill text

- Short declarative sentences. One rule per line.
- Prefer a lint, test, or script over more prose (see the `encode-lessons-in-structure` principle).
- Git and forge actions follow the `## Hard invariants, Containment & Autonomy` section of `plugins/deepmodebot/skills/deepmodebot/SKILL.md`: local S/M edits stay uncommitted for review; when publication is in scope, agents commit, push, open PRs, and merge on a panel pass, stopping only at its hard stops. A skill that needs a new hard stop adds it there, not in its own text.
