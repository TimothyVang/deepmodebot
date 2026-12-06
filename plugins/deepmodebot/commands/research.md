---
description: "Run adversarial SOTA & repo gap research: verify code over docs, run disconfirmation probes, and build a SOTA-vs-repo Differential Gap Matrix"
argument-hint: "<question, repo, GitHub org URL, paper, or subsystem to gap-audit>"
---

Read `skill://deepmodebot` (**Contain the work** and **Hard invariants**) and `skill://deepmodebot/references/techniques/research.md` (plus `skill://deepmodebot/references/techniques/prior-art.md` when evaluating external repos or orgs) in full.

Initialize `<project-root>/.scratch/research/<slug>/ledger.json` with `dmb research init-research --root . --slug "<slug>" --question "<question>" --json`, inspect primary source code, specs, papers (`dmb net fetch-papers --query "<terms>" --json`), and repos (`dmb trending find` / `dmb trending org`), run mandatory disconfirmation probes (`dmb research record-claim`), populate the complete un-truncated SOTA-vs-Repo Differential Gap Matrix (`G1..GN` across all affected subsystems via `dmb research record-gap`), and enforce `dmb research verify-research --dir "<ledger-dir>" --strict --render "<out.md>" --json` before reporting.

Target: $ARGUMENTS
