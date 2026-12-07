---
name: research
description: "Adversarial multi-source, university study, and SOTA repo gap research (/research): 161-source catalog, 34 live Rust adapters (OpenAlex/ROR/PubMed/Crossref/OpenReview/ClinicalTrials/arXiv/NVD/IETF/GitHub), scientific and code disconfirmation, and SOTA-vs-repo Differential Gap Matrix."
---

# /research

Read `skill://deepmodebot` (`../deepmodebot/SKILL.md` from this folder, or `~/.gemini/config/plugins/deepmodebot/skills/deepmodebot/SKILL.md` in Antigravity) for `## Hard invariants, Containment & Autonomy`, then read `skill://deepmodebot/references/techniques/research.md` and `skill://deepmodebot/references/research-sources.md` (plus `../deepmodebot/references/techniques/prior-art.md` when evaluating repos, packages, or GitHub orgs) in full.

Execute the identical 4-stage machine-checked workflow in every harness (`agy`, `omp`, `Claude Code`, `Codex`):

1. Initialize the ledger and baseline repo gap scan:
   `dmb research init-research --root . --slug <slug> --question "<question>" --json` (baseline negative-space scan via `dmb gate gap --root . --json`).
2. Route across the **161 primary sources** (`dmb research sources --query "<terms>" --json`) and run concurrent zero-key Rust searches (`dmb research search --preset university|academic|biomed|cs-ai|econ-edu|security|standards|packages|practitioner|gov-policy|datasets|all-academic [--university "MIT,Stanford"] [--peer-reviewed] --query "<terms>" --json`), plus repo/org SOTA (`dmb trending find` / `dmb trending org`), inspecting root `LICENSE` text directly whenever SPDX is `NOASSERTION` or `NONE`.
3. Run adversarial code AND scientific disconfirmation probes (open GitHub bug issues, CVEs/KEV/OSV, OpenAlex retractions, OpenReview critiques/rebuttals, ClinicalTrials terminated/enrollment checks, sample-size/confounder checks, and code-vs-README diffs) and record every claim via `dmb research record-claim` (`peer-reviewed`, `code-verified`, `spec-rfc`, `measured`, `preprint`, `docs-only`; receipts `doi:`, `pmid:`, `arxiv:`, `nct:`, `rfc:`, `cve:`, `path:line`, `url`).
4. Map **100% of material upstream SOTA capabilities and invariants** across every affected subsystem (`G1..GN`, never capped at 1-3 sample rows) against the active repository (`missing`, `partial`, `stubbed`, `divergent`, `parity`) via `dmb research record-gap`, then enforce `dmb research verify-research --dir "<ledger-dir>" --strict --render "<out.md>" --json` (`PASS`, exit 0) before replying.

Apply this to what the user asked for.
