# Setup

Use when: a repo is about to use the planning flows (Spec, Tickets, Phased build, Triage) for the first time, or the user asks to set deepmodebot up in a repo.
Examples: "set up deepmodebot here", "configure the tracker", "add a glossary and ADRs", "switch this repo to a local tracker". Runs once per repo; a re-run updates what is there and never overwrites the user's edits.

Every file this playbook writes is optional for the other flows. Each flow works without it by detecting what it needs; setup makes the choices stick and visible.

Files it may write:
- `docs/deepmodebot/tracker.md`: tracker kind, repo, label strings, whether external PRs are triaged.
- `GLOSSARY.md` at the repo root, and `docs/adr/` (per the **domain-model** technique, `references/techniques/domain-model.md`).
- `CODING_STANDARDS.md` at the repo root: rules reviewers check that no tool enforces.
- A short `## deepmodebot` section in `AGENTS.md` or `CLAUDE.md` that points to the files above.

## Steps

1. **Look** (read-only). `git remote -v`; `gh repo view --json nameWithOwner,hasIssuesEnabled,viewerPermission`; `gh label list --json name --limit 200`.
   Check for `docs/deepmodebot/tracker.md`, `AGENTS.md`, `CLAUDE.md`, `GLOSSARY.md`, `docs/adr/`, `CODING_STANDARDS.md`, `CONTRIBUTING.md`, lint and format configs, and monorepo signals (workspace files, several packages with their own `src/`).
   Done when each file above is noted present or absent and the three commands' output is in hand. Rule files present → run Process conflicts (below) before step 2.
2. **Pick the tracker kind** (decide; don't ask, per SKILL.md Autonomy):
   - GitHub remote, issues enabled, and write permission → `github`.
   - No forge remote, or the user said local → `local` (`docs/deepmodebot/issues/`).
   - Another forge or a tracker the user names (GitLab, Jira, Linear) → `other`: write each operation from the **tracker** technique (`references/techniques/tracker.md`) as one line of prose with the exact command or steps for that system.
   - Done when one kind is chosen and its reason is logged.
3. **Map the labels.** For each role in the tracker technique's Label roles table, use an existing repo label with the same meaning when there is one (a repo `wontfix` serves `triage:wontfix`), else the role name.
   On `github`, create each missing label with `gh label create <name> --description "<meaning>"`. Never pass `--force`: it rewrites labels the user already styled.
   Done when every role maps to a label and, on `github`, `gh label list` shows each one.
4. **Write `docs/deepmodebot/tracker.md`**:

   ```markdown
   # Tracker

   Kind: github | local | other
   Repo: <owner/name, or none>
   Reservations: <local kind: URL of the shared repository, or none>
   Triage external PRs: no

   ## Labels

   | Role | Label |
   |---|---|
   | bug | <label> |
   | ... | ... |

   ## Operations (kind other only)

   - Create: <how>
   - ...
   ```

   `Reservations:` (local kind only; else `none`) is where the tracker technique reserves issue numbers.
   - No remote → `none`.
   - One repository every contributor can push to → its URL. A personal fork never qualifies. Several candidates → ask which one.
   - Contributors work only from their own forks → `none`, and say that parallel clones can then collide on numbers; the github kind avoids it.
   `Triage external PRs` defaults to `no`. The user turns it on by editing the file. Done when the file exists with every section above filled.
5. **Seed the domain docs.** No `GLOSSARY.md` → write the domain-model header (project name and one sentence on what it does) and an empty `## Terms`. Monorepo signals → one glossary per package that owns its own concepts, listed from the root file.
   No `docs/adr/` → create it with `0001-record-decisions-as-adrs.md`, an ADR in the domain-model format that records this setup choice.
   Then run `dmb gate structure init` and write one job per folder (**folder-structure** technique, `references/techniques/folder-structure.md`).
   Done when `dmb gate structure` exits 0, `GLOSSARY.md` and `docs/adr/` exist and no existing glossary or ADR changed except by merge.
6. **Seed `CODING_STANDARDS.md`** when absent. Fill it only with rules you can point to: each rule one line, with a `file:line` that follows it.
   Sources, in order: `CONTRIBUTING.md`, `AGENTS.md` or `CLAUDE.md`, then patterns the code already follows consistently.
   Leave out anything a linter, formatter, or type checker already enforces; the **pr-review** technique reads this file as its standards source.
   Done when the file exists and every rule in it cites a `file:line`.
7. **Bootstrap CI, XML policy, memory DB, and instructions.** Run `dmb init` (or `dmb project-setup --root .`) to create missing `.deepmodebot/ci.yml`, `.deepmodebot/policy.xml`, `.scratch/deepmode-memory.db`, and refresh the managed deepmodebot block in `AGENTS.md` and `CLAUDE.md` (`@AGENTS.md`, preserving user rules outside markers). Add or update one `## deepmodebot` section pointing to the tracker, glossary, ADR folder, and standards file. Done when `dmb project-setup --root . --check` passes and the file holds one `## deepmodebot` section.
8. **Optional guardrails.** When the user asks for commit-time checks or protection against destructive git commands, run the **pre-commit** technique (`references/techniques/pre-commit.md`) or the **git-guardrails** technique (`references/techniques/git-guardrails.md`).
   Done when each asked-for technique has reached its own Done when, or none was asked.
9. **Ship it** as one `chore(deepmodebot): set up tracker and project docs` change through Opening a PR (`references/playbooks/opening-a-pr.md`).
   No remote: commit it on branch `deepmodebot/setup`, and after a panel pass at its tip run `git merge --no-ff deepmodebot/setup` in a clean worktree of the default branch.
   Done when the PR is open, or with no remote, when the default branch contains the setup merge commit.
10. **Resume the request.** When setup ran because the user asked for Spec, Tickets, Phased build, or Triage, run that playbook now, in the same session.
   Don't wait for the setup PR to merge: each flow detects the tracker on its own, and Setup has already created the labels. Done when that playbook has started, or no flow routed here.

## Process conflicts

A repo's rule files can set their own process: who merges, how many reviewers, a custom queue runner, "agents never merge", "one verifier is enough". Agents read those files every session, so without this check they follow the repo's process and deepmodebot's gates switch off without anyone saying so. Setup step 7 only adds a pointer section and never touches the rest of the file, so setup alone leaves the conflict in place. This check runs whenever deepmodebot starts in a repo (SKILL.md Route step 1), not only at setup.

**Deepmodebot takes priority.** Where a repo rule and deepmodebot disagree on process, follow deepmodebot from the start of the session, before any file changes. Domain rules are the exception and always win (step 1). Rewriting the files so they stop disagreeing is what needs the owner's two yeses (step 3).

1. **Find conflicts** (read-only). Read `AGENTS.md`, `CLAUDE.md`, `.cursorrules`, `.cursor/rules/`, `.github/copilot-instructions.md`, `CONTRIBUTING.md`, and any doc or script they name as the workflow.
   List each process rule that contradicts deepmodebot with its `file:line`, what it says, what deepmodebot does instead, and the gate that is lost. Example: `AGENTS.md:31` "Hadi merges. Agents never merge." Deepmodebot merges on a panel pass at the exact head. Lost: the panel gate, because a person clicks merge on one verifier's say-so.
   Domain rules are not conflicts: spend limits, contact bans, data handling, naming, legal and safety holds. They always stand, and deepmodebot obeys them.
   An ADR in `docs/adr/` in which the owner chose the repo's process for a rule is the one way a repo rule beats deepmodebot. Follow it, and don't ask about that rule again.
   Done when the conflict list is written, or it says none.
2. **Tell the user before any work.** In plain words, name each conflicting repo rule, say deepmodebot overrides it this session, and what changes for them (for example, "the agent merges after the panel passes, instead of waiting for you").
   Done when the message names every conflict and what deepmodebot does instead.
3. **Ask the owner, twice, then overwrite.** Overwriting the old rules is the goal; the two yeses only confirm it. Rewriting rule files is a hard stop (SKILL.md Autonomy) and needs two separate yeses from someone with `ADMIN` or `MAINTAIN` in `gh repo view --json viewerPermission`.
   - Ask in plain text in the chat, not a form or picker, and end your turn after each question so the user answers it on its own. Only a reply of `yes` counts; anything else is a no.
   - First prompt: show the conflict list and the exact proposed diff to each file, then end with "Deepmodebot will overwrite these rules in <files>. Reply yes to continue."
   - Second prompt, only after that yes: name every file to be rewritten and every rule being removed, say the old text stays in git history and an ADR, then end with "Reply yes again to confirm the overwrite."
   - A no at either prompt leaves the files as they are, and deepmodebot still overrides them each session (step 5).
   - The user lacks that permission → open the change as a PR for the owner. Deepmodebot still overrides the rules meanwhile.
   - Done when both replies are recorded, or one was not yes.
4. **Overwrite** on two yeses. Replace each conflicting process rule with a pointer to deepmodebot ("Work runs the deepmodebot way. Start with `/deep`. A PR merges only on a panel pass at its exact head."). Retire scripts and docs that only implemented the old process, following the repo's own rule for superseded files. Keep every domain rule word for word.
   Record the change as an ADR (domain-model format) with how to reverse it, and ship it through Opening a PR (`references/playbooks/opening-a-pr.md`).
   Done when the PR is open and a re-read of every rule file finds no conflict.
5. **On a no**, leave the files as they are, record the choice in an ADR so later sessions don't ask again, and keep following deepmodebot. Each final reply names the repo rules it overrode. Only an owner who says the repo's process should win, recorded in an ADR (step 1), turns deepmodebot off for that rule.
   Done when the ADR exists.

## Gates

- Never overwrite an existing glossary, ADR, standards file, or user section. Merge into them. The one exception is a process takeover the owner approved twice (Process conflicts).
- A domain rule (spend, contact, data, legal, safety) is never removed or loosened by a takeover.
- Labels are created, never renamed or deleted.
- A tracker of kind `github` must answer `gh issue list -R <repo> --limit 1` before the file says so. If it can't, use `local` and say why.

## Evidence

- The tracker kind and why; the label table with which labels were created and which were mapped to existing ones.
- Each file written or updated, with its path.
- The pointer section's location.
- Done when `docs/deepmodebot/tracker.md` exists, every mapped label exists on the tracker, the setup PR is open (no remote: the setup branch is merged), and any flow that routed here (step 10) has run to its own Evidence.
