---
description: "Review a PR the deepmodebot way: parallel reviewer subagents, findings verified against the code, one comment-only review (asks first on someone else's repo)"
argument-hint: "<PR number>"
---

Read `skill://deepmodebot` (for **Contain the work**, **Hard invariants**, and subscription rules) and `skill://deepmodebot/references/techniques/pr-review.md` in full, then follow them to review PR $ARGUMENTS in PR mode on this repo. In Claude Code, `skill://<name>/<path>` resolves to `${CLAUDE_PLUGIN_ROOT}/skills/<name>/<path>` (or `${CLAUDE_PROJECT_DIR:-.}/.claude/skills/<name>/<path>` / `~/.claude/skills/<name>/<path>`).

Run every step yourself, pinning parallel read-only `reviewer` subagents to fast low-tier models (`haiku` / `flash` / `@smol`, `2-4` batched turns; never `inherit` top-tier models unless requested) and running local verification checks directly (`dmb pr-agent`, `dmb diff-coverage`, `dmb gate slop`, `dmb gate sec`). Do not ask me which lenses or models to use. Post the review as a comment on my repo's PR without asking; on someone else's repo, show me the body and ask first. Never approve or request changes. Fix-ups and merges follow deepmodebot's Autonomy section: merge only on a panel pass.

PR: $ARGUMENTS
