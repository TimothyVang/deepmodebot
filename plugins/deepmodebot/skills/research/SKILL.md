---
name: research
description: "Adversarial multi-source, university study, and SOTA repo gap research (/research): 161-source catalog, 34 live Blood adapters (OpenAlex/ROR/PubMed/Crossref/OpenReview/ClinicalTrials/arXiv/NVD/IETF/GitHub), question bank, lexical receipt support, contradiction ledger, citation audit, and SOTA-vs-repo Differential Gap Matrix."
---

# /research

Read `skill://deepmodebot` (`../deepmodebot/SKILL.md` from this folder, or `~/.gemini/config/plugins/deepmodebot/skills/deepmodebot/SKILL.md` in Antigravity) for `## Hard invariants, Containment & Autonomy`, then read `skill://deepmodebot/references/techniques/research.md` and `skill://deepmodebot/references/research-sources.md` (plus `../deepmodebot/references/techniques/prior-art.md` when evaluating repos, packages, or GitHub orgs) in full.

Run the same machine-checked workflow in every harness (`agy`, `omp`, Claude Code, Codex). `L` below is `--root . --slug <slug>`, or `--dir .scratch/research/<slug>`.

1. **Scope.** `dmb research init-research --root . --slug <slug> --question "<question>" [--scope-entities "A,B"] --json` records the repo gap baseline and named scope entities. Add sub-questions with `dmb research add-question L --question "<q>" --priority high|medium|low --json`; near-duplicates (Jaccard >= 0.55) are rejected unless you pass `--force`.
2. **Harvest.** Run `dmb research route --query "<terms>" --json`, `dmb research sources --query "<terms>" --json`, and `dmb research search --query "<terms>" [--auto-route | --preset <preset>] [--university "MIT,Stanford"] [--peer-reviewed] [--no-cache] [--cache-ttl <secs>] [--cache-dir <dir>] [--no-guard] --json`, plus `dmb trending find|org`. Scan fetched text with `dmb research guard --path <file> --strict --json` and inspect/prune cache with `dmb research cache-stats [--prune|--clear] --json`. Read root `LICENSE` text whenever SPDX is `NOASSERTION` or `NONE`.
3. **Disconfirm and record.** Probe bugs, CVEs, retractions, critiques, trial status, sample sizes, and code-vs-doc drift. Record claims with `dmb research record-claim L --id C1 --claim "<claim>" --evidence-tier <tier> --primary-receipt <receipt> --disconfirmation-probe "<probe>" --disconfirmation-result survived|qualified|refuted [--caveat "<bound>"] [--question-id Q1] [--curation raw|curated|discarded] [--tags a,b] [--counterfactual "<probe>" --specific-to-source true|false] --json`.
   Local `path:start-end` receipts return a lexical `support` score; quote the exact span. Record conflicts via `dmb research record-contradiction L --claim-a C1 --claim-b C2 --summary "<conflict>" --json` (resolve with `--id X1 --status resolved --resolution "<why>"`), and drop noise via `dmb research curate-claim L --id C3 --status discarded`.
4. **Map gaps.** Map every material upstream capability against the repo (`G1..GN`, never a 1-3 row sample) via `dmb research record-gap L --id G1 --capability "<invariant>" --source-ref <upstream> --repo-state missing|partial|stubbed|divergent|parity --repo-evidence <path:line|scan:...|missing:...> --priority P0|P1|P2 --leverage "<gate/test/module>" --json`.
5. **Close.** Mark questions with `dmb research update-question L --id Q1 --status resolved|failed|discarded --json`. Read `dmb research status L --json` until `ready` is true, then run `dmb research verify-research L --strict --render "<out.md>" --json` (`PASS`, exit 0). For hand-edited reports, run `dmb research check-citations L --file "<out.md>" --repair --strict --json`.

Apply this to what the user asked for.
