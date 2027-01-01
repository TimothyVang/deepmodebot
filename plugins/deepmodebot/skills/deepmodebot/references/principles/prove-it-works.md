# prove-it-works

Group: verification. When: after a task, before declaring done.
- **Rule.** Before testing, name the domain and its user and expert success criteria; verify the real artifact against them, not a proxy or self-report.
- **Domain.** Games: play from discovering the feature through its end; judge noticeability, understanding, readability, fair pacing and balance, feel and fun (use the `game-critic-loop` skill if installed; otherwise play it through and judge these points yourself).
  - Websites/apps: complete real user journeys; assess usability, accessibility and presentation (`skill://frontend-ui`; discovery: `skill://seo-and-geo`).
  - Video/motion: watch timing, continuity and visual storytelling (`skill://motion-graphics`).
  - Documents/slides/sheets: inspect legibility, layout and meaningful calculations (`skill://office-documents`).
  - Data/analysis: inspect representative inputs, provenance, assumptions and conclusions (`skill://research`).
  - Audio: listen for clarity, balance, clipping and repetition (use the `audio-design` skill if installed). Performance: measure user-visible responsiveness before and after on the same input (use the `performance-optimization` skill if installed).
  - Other domains: use their matching skill and user-facing outcomes.
- **Multimodal.** Look at proof at real display sizes; inspect short films or frame series for motion and timing, and listen where sound matters. Compare side by side with any reference; end with a plain **KEEP**, **TUNE**, or **FIX** verdict.
- **Checks.** Code checks are the safety net for types, saved data, security and shared state, not completion by themselves. Check process liveness and values directly; suspect the observation method when verification fails. A new test or gate counts only after you have seen it go red on the state it guards against. For a new test, check or helper script of your own, use Go instead of Python when the project does not already dictate a language; keep existing project tools and languages.
- **Field-shaped fixtures.** A green suite on tidy fixtures (absolute paths, LF files, one job at a time) still misses field bugs. Run the real path once after the suite passes; when it finds a bug the suite missed, reshape the fixture so the suite catches it next time.
- **Script the check.** Where useful, keep a deterministic comparison and its output as a rerunnable artifact alongside domain and multimodal judgment (the **show-me-your-work** technique).
- **Anti-patterns.** File mtimes, output freshness, agent self-reports, cached screenshots as proof.
