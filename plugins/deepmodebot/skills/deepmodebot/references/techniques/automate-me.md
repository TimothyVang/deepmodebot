# automate-me

**Use when:** user asks to "automate me", "create/update/refresh my -mode skill", "mine my transcripts for recurring corrections", or "turn my workflow and conventions into a reusable skill".

Personal skills distill how an engineer actually works from materialized history (past transcripts, commits, and review comments) rather than vague wishes. Keep skills compact, workflow-focused, and paired with deterministic scripts so frontier models spend tokens on judgment instead of re-deriving plumbing.

## Steps

1. **Check for an existing personal mode skill.** Search the active workspace and user skill folders (`.agents/skills/`, `.claude/skills/`, `.omp/skills/`) for an existing `*-mode/SKILL.md` or personal convention skill.
   - Existing skill found -> default to **Update mode** (mine only history since its last edit via `git log -1 --format=%cI <path>`, preserve uncontradicted sections, revise stale ones).
   - Done when mode is locked as `create` or `update` and the target path is named.
2. **Mine workspace-scoped transcripts in parallel slices.** Locate ONLY the active workspace's session transcripts (never glob across unrelated projects or private workspaces).
   - Split the last 2-4 weeks into 3+ chronological slices and fan out read-only `scout` subagents (one per slice).
   - Extract concrete signals with session/file evidence: recurring user corrections, hand-supplied context the agent should have fetched, verification bar (tests vs live app proof), delegation/model habits, code/prose dislikes, and git/PR conventions.
   - **Cross-slice confidence filter:** keep patterns observed in **2+ slices**; drop one-off incidents.
   - Done when every kept signal cites evidence from at least two slices (or explicit user confirmation).
3. **Push rules down the deterministic ladder first.** Before writing Markdown prose, classify every signal using `references/principles/encode-lessons-in-structure.md`:
   - Can a type, architecture boundary, lint rule, or pre-commit hook prevent the mistake? -> route to **correct** (`references/techniques/correct.md`).
   - Is a verification or migration step mechanical (Playwright/CDP capture, fixture seeding, AST codemod)? -> wrap it in a skill-bundled CLI script (`references/principles/build-the-lever.md`) instead of prose instructions.
   - Keep ONLY judgment calls and ordered process steps in the skill Markdown.
   - Done when each signal is routed to `structure/lint`, `deterministic CLI`, or `skill prose`.
4. **Run one tight structured grill.** Mining misses unstated preferences. Ask 1-2 short multi-choice questions covering only ambiguous areas (autonomy, verification bar, delegation, style), plus one open catch-all. Never dump a 20-question survey.
   - Done when user answers lock the remaining judgment calls.
5. **Draft or compact the skill.** Author via Authoring a Skill (`references/playbooks/authoring-a-skill.md`) and **writing-for-agents** (`references/techniques/writing-for-agents.md`):
   - Encode ordered workflows with checkable `Done when` endings, not low-level command essays.
   - On updates, **delete obsolete implementation scaffolding** that newer frontier models already do natively so the skill gets smaller and sharper over time.
   - Validate with `dmb gate skill-check <skill dir>` and run **unslop** (`references/techniques/unslop.md`).
   - Done when `dmb gate skill-check` prints `ok` and every section maps to verified multi-slice evidence or user answers.

## Gates

- Never cross workspace boundaries when reading transcripts; never copy private context into public repos.
- Single-slice one-offs never become permanent rules.
- Every mechanical/repeatable step gets evaluated for a deterministic lint, hook, or CLI wrapper before adding skill prose.

## Provenance

- Distilled from video interview [`6hxp0SpGxz8`](https://www.youtube.com/watch?v=6hxp0SpGxz8) (`18:55`-`24:15`, `59:55`-`1:04:10`) and MIT-licensed upstream patterns attributed in `NOTICE.md` and `assets/repo-references.json` (inspected 2026-12-07).

**Output:** mined multi-slice patterns (cited), structural/CLI promotions routed out of prose, target skill diff, pruned obsolete lines, and `dmb gate skill-check` result.

**Done when** the skill is written/updated, validated cleanly, and every structural/CLI candidate is filed or applied separately.
