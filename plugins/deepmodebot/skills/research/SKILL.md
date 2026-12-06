---
name: research
description: "Adversarial SOTA & repo gap research (/research): primary-source code verification, mandatory disconfirmation probes, and SOTA-vs-repo Differential Gap Matrix across agy, omp, Claude Code, and Codex."
---

# /research

Read `skill://deepmodebot` (`../deepmodebot/SKILL.md` from this folder, or `~/.gemini/config/plugins/deepmodebot/skills/deepmodebot/SKILL.md` in Antigravity) for **Contain the work** and **Non-negotiables**, then read `skill://deepmodebot/references/techniques/research.md` (`../deepmodebot/references/techniques/research.md`, plus `../deepmodebot/references/techniques/prior-art.md` when evaluating repos, packages, or GitHub orgs) in full.

Execute the identical 4-stage machine-checked workflow in every harness (`agy`, `omp`, `Claude Code`, `Codex`):

1. Initialize the ledger and baseline repo gap scan:
   `dmb research init-research --root . --slug <slug> --question "<question>" --json` (baseline negative-space scan via `dmb gate gap --root . --json`).
2. Harvest primary code, specs, papers (`dmb net fetch-papers --query "<terms>" --json`), and repo/org SOTA (`dmb trending find <terms> --json` / `dmb trending org <org> --json` / `dmb net trending`), inspecting root `LICENSE` text directly whenever SPDX is `NOASSERTION` or `NONE`.
3. Run adversarial disconfirmation probes (open GitHub bug issues, changelogs, CVEs, code-vs-README contradictions, and small-$n$ boundary checks) and record every claim via `dmb research record-claim`.
4. Map **100% of material upstream SOTA capabilities and invariants** across every affected subsystem (`G1..GN`, never capped at 1-3 sample rows) against the active repository (`missing`, `partial`, `stubbed`, `divergent`, `parity`) via `dmb research record-gap`, then enforce `dmb research verify-research --dir "<ledger-dir>" --strict --render "<out.md>" --json` (`PASS`, exit 0) before replying.

Apply this to what the user asked for.
