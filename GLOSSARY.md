# deepmodebot glossary

The words deepmodebot uses for its own parts, one per concept.

## Terms

### Work and proof

**Spec board**: The scored list of what a task must deliver. Each spec reaches 100 only when its proof runs and passes.
Not: scoreboard, spec sheet

**Proof**: A command whose exit code shows that one spec holds.
Not: evidence command

**Receipt**: A recorded result tied to the exact files it was made from. It goes stale when they change.
Not: attestation

**Work board**: The shared list of a repository's jobs. It shows who does each job, what it waits for and which jobs change the same files.
Not: kanban, task list

**Traffic light**: The one list of a machine's heavy commands. It gives each one processor cores, and lets the rest wait until cores are free.
Not: slot, throttle

**Warm worktree**: A new worktree that starts with the finished builds of another worktree, so its first build compiles only what differs.
Not: seeded worktree

**Merge queue**: The loop that tests finished jobs together, merges those that pass and sends the others back with the reason.
Not: landing train, bors

**Test world**: Running copies of the app that stay up between tests. Each test gets one copy for itself, reset to the world it asks for.
Not: fixture server

**Clash**: Two unfinished jobs that change the same file, so one waits for the other to land.
Not: collision

**Goal loop**: A run that repeats an agent turn until its check passes or its budget ends.
Not: autoloop, ralph loop

**Worker**: An agent that owns one slice of a task and the files in it.
Not: minion

### Enforcement

**Gate**: A command that reads the project and blocks when a rule is broken.
Not: blocker

**Hook**: A gate call that a harness makes by itself before or after a tool runs.
Not: interceptor

**Harness**: The program an agent runs in, such as omp, Claude Code, Codex or Antigravity.
Not: agent host

**SIM**: The append-only record of why each harness edit was made and how it turned out.
Not: edit log

### Method

**Playbook**: The ordered steps for one kind of task.
Not: runbook

**Technique**: One reusable operation that a playbook or a person can call on.
Not: recipe

**Principle**: A rule for deciding between options.
Not: guideline

### Folders

**Folder map**: The table in `AGENTS.md` that gives every top-level folder its one job.
Not: directory index

**Stage**: A numbered folder that does one step of repeated work.
Not: phase folder

**Contract**: The `CONTEXT.md` in a stage. It names what the stage reads, does and writes, and how that is checked.
Not: stage brief
