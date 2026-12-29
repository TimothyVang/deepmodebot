---
description: "Run multi-source adversarial SOTA, university study, and repo gap research across 161 curated sources and 34 live Blood adapters"
argument-hint: "<question, university study topic, repo, GitHub org URL, paper, or subsystem to gap-audit>"
---

Read `skill://deepmodebot` (`## Hard invariants, Containment & Autonomy`), `skill://deepmodebot/references/techniques/research.md`, and `skill://deepmodebot/references/research-sources.md` (plus `skill://deepmodebot/references/techniques/prior-art.md` when evaluating external repos or orgs) in full.

Initialize `<project-root>/.scratch/research/<slug>/ledger.json` with `dmb research init-research --root . --slug "<slug>" --question "<question>" --json`, then seed the question bank with `dmb research add-question --dir "<ledger-dir>" --question "<sub-question>" --priority high|medium|low --json`. Plan sources with `dmb research route --query "<terms>" --json` and `dmb research sources --query "<terms>" --json`. Sweep live academic, university, security, standards, and code APIs with `dmb research search --query "<terms>" --preset <preset> [--university "..."] [--peer-reviewed] --json`, plus repos via `dmb trending find` / `dmb trending org`.
Run mandatory code and scientific disconfirmation probes and record each claim with `dmb research record-claim` (`path:start-end` receipts, `--counterfactual`, `--specific-to-source`, `--question-id`). Log conflicts with `dmb research record-contradiction` and drop noise with `dmb research curate-claim`. Populate the complete SOTA-vs-Repo Differential Gap Matrix (`G1..GN`) with `dmb research record-gap`, and close questions with `dmb research update-question`.
Before reporting, confirm `dmb research status --dir "<ledger-dir>" --json` shows `ready: true`. Then enforce `dmb research verify-research --dir "<ledger-dir>" --strict --render "<out.md>" --json` and `dmb research check-citations --dir "<ledger-dir>" --file "<out.md>" --repair --strict --json`.

Target: $ARGUMENTS
