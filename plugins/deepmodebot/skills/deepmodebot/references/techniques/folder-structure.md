# folder-structure

**Use when:** laying out a new project or a repeating workflow, adding a top-level folder, turning an existing folder, repo or vault into something agents can navigate, or fixing a `dmb gate structure` finding. Example requests: "where should this live", "structure this for agents", "audit this folder", "make this a workspace", "map this repo".

The folder tree tells an agent what to read, in what order, and where to stop. Adapted from the Interpretable Context Methodology ([icm-architect](https://github.com/RinDig/icm-architect), MIT; paper `arXiv:2603.16021`). The method comes from its authors' own workspaces. Treat its numbers (60 lines, 8,000 tokens) as defaults, not measured limits.

## Rules, and what enforces each

| Rule | Enforced by `dmb gate structure` |
|---|---|
| One folder, one job. The folder map in `AGENTS.md` gives each top-level folder one row. | `folder-unlisted`, `folder-map-stale`, `folder-job-missing`, `folder-job-duplicate`, `folder-name-vague` |
| The entry file is a short map. It routes and holds no content. Other agents' files point at it. | `entry-missing`, `entry-too-long`, `entry-pointer-missing` |
| Numbers give the order of steps (`01_research`, `02_draft`). | `stage-number-duplicate` |
| Every stage has a contract, `CONTEXT.md`, with Inputs, Process, Outputs and Check. | `stage-contract-missing`, `contract-section-missing`, `contract-placeholder`, `contract-input-missing` |
| Every step ends at a check. A failed check stops the run there. | `contract-check-vague`, `check-verdict-invalid`, `check-bypassed` |
| A step loads only what it needs. | `step-context-too-large` |
| Links resolve, and indexes are generated. | `link-broken`, `index-stale` |
| Note types are a closed set, each with a home. | `note-type-unknown`, `note-untyped`, `note-misplaced`, `schema-has-no-types` |
| One word per concept. | `glossary-missing`, `glossary-term-duplicate`, `rejected-synonym` |
| Stable rules (`_shared/`, `references/`) stay apart from each run's work (`output/`). | You. Check it in the walk test. |
| One home per fact. Link to it, never copy it. | You. Check it in the walk test. |
| New work is a copy of a template, not a blank page. | You. Templates are in `assets/structure/`. |

The gate runs inside `dmb gate slop` when `.deepmodebot/policy.xml` has `<structure required="true" entry="AGENTS.md" glossary="GLOSSARY.md"/>`. `dmb init` adds that line to new projects. Optional attributes: `entry-lines` (default 60, not counting the generated block) and `step-tokens` (default 8000).

## Steps

1. **Decide whether folders are the answer.** A job that fits in one saved prompt needs no workspace. Real-time collaboration, many concurrent users and automatic branching need code instead. For a code repo, stop after step 3 unless it also holds a repeating workflow or a set of notes.
   Done when you can name the repeating unit of work, or have said there is none.
2. **Read what is there before you propose anything.** Run `dmb gate structure --root .` and list the tree. In an existing project, sort each area into one of five roles: map, contract, stable rule, run output, or dead. Then find what points at each file, including things outside the tree such as scheduled jobs and other repos. Nothing in the tree names those, so ask the owner.
   Done when every top-level folder has a role and every planned move has its list of referrers.
3. **Write the folder map.** Run `dmb gate structure init`, then replace each `{one job}` with one line. Two folders with the same job should be one folder. A folder whose job needs "and" is often two.
   Done when the gate reports no `folder-*` finding.
4. **Pick the form that fits the work.** Build only the folders that hold something today.

   | Form | Use it when | Shape |
   |---|---|---|
   | Pipeline | the same steps run again and something is delivered each time | `stages/01_x/{CONTEXT.md, references/, output/}`, `_shared/`, root `CONTEXT.md` |
   | Record library | people, clients or sessions build up over time | `records/<name>/CONTEXT.md` with a `status:` line, `_templates/`, generated `records/_index.md` |
   | Knowledge bundle | the product is the knowledge itself | `sources/raw/` (never edited), `concepts/`, `claims/`, `plans/`, `_meta/schema.md` |
   | Context map | the subject is an organization | `teams/<team>/{processes,data}/`, linked by `consumes:` and `produces:`, `_meta/schema.md` |
   | System map | others will edit a codebase or vault they don't know | `map/{objects,processes,effects}/`, `_meta/schema.md`. For code alone, try `dmb map` first. |

5. **Write the contracts and the schema.** Copy `assets/structure/stage-CONTEXT.md` into each stage and `assets/structure/schema.md` to `_meta/schema.md` when notes have types. Put a stage boundary where the person already stops to look. Name one concrete check: a person, a command, or a small model with a question. A check that isn't a person writes `output/check.md`, first line `pass` or `fail: <why>`.
   Done when the gate reports no `contract-*`, `stage-*`, `schema-*` or `note-*` finding.
6. **Name things with the project's words.** Put each project-specific term in `GLOSSARY.md` with the synonyms it replaces, using the **domain-model** technique. The gate then rejects those synonyms in file names, folder names and new type names.
7. **Move files only after a yes.** Show the target tree and a table of old path, new path and referrers. Then copy, compare counts and hashes, update every referrer in the same change, and only then remove the original. On Windows and macOS, check for an existing file that differs only in case before you write one.
   Done when the owner approved the table and the gate passes.
8. **Walk it cold.** Give a fresh agent only the root folder, or do it yourself from the files alone:
   - From the entry file and at most two more reads, can it say where it is and where the current task goes?
   - Does a stage's contract name its exact inputs, its job, its output and its check?
   - Can it state the status from what is on disk?
   - Does a map file hold content, or does a fact live in two places? Move it and link to it.

   Fix a failure by moving or splitting files, not by adding an explanation.

## When a rule doesn't fit

Break it on purpose and say why next to the thing that breaks it. Raise `entry-lines` or `step-tokens` in `policy.xml` in a reviewed change. Never delete a row, a check or a glossary term to get past the gate.

## Done when

`dmb gate structure --root .` exits 0, and the cold walk answered all four questions from the files alone.
