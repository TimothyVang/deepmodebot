---
description: "Run multi-source adversarial SOTA, university study, and repo gap research across 161 curated sources and 34 live Rust adapters"
argument-hint: "<question, university study topic, repo, GitHub org URL, paper, or subsystem to gap-audit>"
---

Read `skill://deepmodebot` (`## Hard invariants, Containment & Autonomy`), `skill://deepmodebot/references/techniques/research.md`, and `skill://deepmodebot/references/research-sources.md` (plus `skill://deepmodebot/references/techniques/prior-art.md` when evaluating external repos or orgs) in full.

Initialize `<project-root>/.scratch/research/<slug>/ledger.json` with `dmb research init-research --root . --slug "<slug>" --question "<question>" --json`, discover domain sources (`dmb research sources --query "<terms>" --json`), and sweep live academic/university/security/standards/code APIs (`dmb research search --query "<terms>" --preset <preset> [--university "..."] [--peer-reviewed] --json`) plus repos (`dmb trending find` / `dmb trending org`).
Run mandatory code and scientific disconfirmation probes (`dmb research record-claim`), populate the complete SOTA-vs-Repo Differential Gap Matrix (`G1..GN` via `dmb research record-gap`), and enforce `dmb research verify-research --dir "<ledger-dir>" --strict --render "<out.md>" --json` before reporting.

Target: $ARGUMENTS
