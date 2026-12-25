# Folder structure and names

Run `dmb verify-control doctor` first. Use a disposable git repository under `.scratch/`.

1. `git init` a project with one source folder, then run `dmb init`. Expect a `Folder` table with `{one job}` rows in `AGENTS.md`, a `GLOSSARY.md`, and `<structure required="true" .../>` in `.deepmodebot/policy.xml`.
2. Run `dmb gate slop --root .`. Expect `folder-job-missing`. Write the jobs and expect the finding to go.
3. Add a file in a new top-level folder. Expect `folder-unlisted` from both `dmb gate structure` and `dmb gate slop`.
4. Copy `assets/structure/stage-CONTEXT.md` into `stages/01_plan/` unfilled, then filled. Expect contract findings, then none.
5. Write `fail: <why>` in `stages/01_plan/output/check.md` and a file in `stages/02_write/output/`. Expect `check-bypassed`.
6. Add a term with a `Not:` word to `GLOSSARY.md`, then a file named after that word. Expect `rejected-synonym`.
7. Remove the `<structure>` line. Expect `dmb gate slop` to report no structure finding.

These checks prove the gate. They do not prove that a coding agent picks better folders; that needs an agent run on a real task.
