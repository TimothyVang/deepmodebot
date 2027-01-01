# coworkers

**Use when:** two or more agents work at the same time: owners, workers, and verifiers under Work a queue (`references/playbooks/work-a-queue.md`), Run a goal (`references/playbooks/run-a-goal.md`), Wayfinder, or any fan-out. They work like colleagues on one team: they talk to each other directly, honestly, and only when it moves the work.

## The roster

Every brief carries the roster: each coworker's agent id, role, and the files or tickets it owns. The root also keeps the roster in the program's tracker file, so a replacement agent can find its team.

Name one integration owner and one build owner in that roster; the root may be both. A peer's "not ready" blocks taking its changes. Only the integration owner resolves overlap and accepts a handoff at an agreed revision; access to another worktree is not authority to copy or change it.

Keep each lead agent's working context scoped to one project; cross-project work moves through an explicit handoff with the destination root, owner, evidence, and authority boundary.
Meeting/chat intake produces candidate tasks with source pointers, acceptance checks, and unresolved decisions. Execute only work covered by the user's goal and permissions; route the rest to the integration owner, never treat transcribed discussion as new authority.
Done when every dispatched task has a project, owner, acceptance check, and authorized source; no task inherits another project's credentials or private context.

Before nested delegation, record one task-wide budget for descendants, depth, elapsed time, and usage; use enforceable harness limits where available.
Children inherit the remaining budget, not a fresh allowance. Track parent/child ownership and stop descendants when the owning task is cancelled or reaches its cap.
If the harness cannot enforce a needed bound, the coordinator keeps that work inline rather than relying on a prompt to contain recursive spawning.
Done when each child has a bounded parent task and a termination path; agent count alone is not accepted output.

## Shared build resources

Writing workers return their changes and diagnostics without running builds, tests or formatters mid-flight. The build owner runs the combined checks after the edit wave. Across independent active sessions on one machine, record one build lease (`owner`, `pid`, `command`, `start`, `expires`, `release`) in the tracker and grant the next only after the current process exits. Waiting workers continue non-conflicting source work; they do not start duplicate builds or kill a live peer's process.
Stale-lease recovery: if a build owner crashes or stalls past `expires` (default 30 min without progress), verify its PID is dead (or confirm with the coordinator), log a stale-lease takeover row in the tracker, and reclaim the lease cleanly. Done when each check has one owner and the lease is released on success, failure, or verified stale recovery.

## How to reach a coworker

- omp: `write agent://<id>` sends a message and wakes an idle agent. `agent://all` broadcasts; use it only for something every coworker must act on (trunk is red, a shared contract changed).
- Claude Code: `SendMessage` to the agent's name.
- Antigravity (`agy`): `send_message` to a subagent's conversation ID, or `post_message` (`@<name>` / `@all`) paired with `swarm_wait` on a swarm message board.
- Codex / other harnesses without direct peer messaging: route handoffs through the coordinator or the shared tracker file under `.scratch/`.

Use built-in coworker messaging for ordinary same-harness work.
For cross-client interoperability, read `skill://agent-harnesses/references/protocols.md` to pick between MCP, A2A, ACP and AG-UI.

Role names, memory/context separation and separate virtual screens are not credential or OS security boundaries.
Check the actual account/process owning files, browser cookies, CLI credentials and connector tokens before sharing private work.
[Grok Bot's computer/app docs](https://docs.x.ai/grok-bot/computer-and-apps) explicitly share one persistent computer across same-account personal Bots; separate coding Cloud Agents are another layer.
Do not infer per-bot tenant or clinical-data isolation from a teammate analogy or a VM diagram.
For the cited architecture and development workflow, read `skill://agent-harnesses/references/build-evidence.md`; public workflow code and reported production behavior are different evidence layers.

## When to message

- You need a fact a coworker owns → ask that owner, not the root.
- You are about to change something a coworker's work depends on (a shared type, API, schema, or a file outside your ownership) → tell the owner first and agree on the change.
- You found a bug in a coworker's area → send it with a command that reproduces it.
- A coworker blocks you → say exactly what would unblock you.
- You finished something a coworker waits on → hand it off with the SHA, path, or PR.

## How to talk

- One message: what you need, the evidence pointer (SHA, `file:line`, command, artifact), and the answer you expect.
- Answer when asked. "I don't know" plus who might is a full answer.
- Be honest and skeptical. Disagree with evidence; never agree to be agreeable. A claim without a pointer gets "show me".
- Status belongs in the tracker, not in messages. No check-in pings, no thanks-only replies.
- Change only your own files. To change a coworker's, ask the owner.

## Escalate to the root only when

- two coworkers still disagree after each has shown its evidence once;
- ownership of a file or task is unclear;
- the work reaches a hard stop (SKILL.md Autonomy).

## Exceptions

Panel verifiers (`references/techniques/panel.md`) don't message each other or the author before they vote. After the vote, a dissenting verifier sends its reproduction to the owner.

## SAFE handoffs (distributed sub-agents)

Sub-agents sharing state or mutating external systems fail like distributed systems: half-finished workers return fluent text, and multiple workers reading one shared guess create a dirty-read false quorum. When sub-agents touch real state or feed automated decisions, enforce SAFE in code (`https://www.youtube.com/watch?v=DxP5aW4VknQ`, 10:22–19:54):
- **Sourced reads:** every handed-off fact carries its source, version, and read time; separate observations from inferences and reject stale records at decision time.
- **At-most-once side effects:** bind each external write to one identity and single-use approval/fencing token; never replay an uncertain write—read back by identity (`submitted` is not `confirmed`).
- **Fan-out budgets:** cap concurrent calls per downstream service (including shared package/install caches) with bounded waits; treat capacity refusals as health failures.
- **Explicit outcomes:** return structured states (`ok`, `partial`, `stale`, `unknown`), never prose alone. Record timeouts as `unknown` without overwriting a process's real exit cause, and recompute numeric/rate claims in code before acting.

**Done when** every agreement two coworkers reached is either in the code or in one trail row written by the agent that acts on it.

Workflow inspiration: [project-isolated lead agents](https://www.youtube.com/watch?v=q6NY3KbYCAs&t=643s) and [meeting-to-task review](https://www.youtube.com/watch?v=q6NY3KbYCAs&t=695s).
The demo is not a security audit; identity separation or spending caps do not prove autonomous actions safe.
Nested-delegation synthesis: the [recursive-loop warning](https://www.youtube.com/watch?v=zOiFHo2KVgc&t=1266s) motivates task-wide limits, not a claim that this document enforces runtime caps.
