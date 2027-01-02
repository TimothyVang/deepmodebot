# Public video source metadata

Read the verification skill and run `dmb verify-control doctor` first. Keep fixtures and outputs under `.scratch/evidence/sources/`; never execute source/tutorial code or use a signed-in browser for convenience.

## Author descriptions and identity

Run the actual `dmb yt-meta IDS_JSON OUT_JSONL` against one requested public source.
Seed its output with an old metadata row to exercise the real append/resume migration.
Require current-revision matched-player descriptions to preserve complete repository URLs, including `microsoft/TokenEconomizer` rather than the displayed `microsoft/TokenEco...` label.
An empty authoritative description must remain empty, not be replaced with stale displayed text.
A different player video ID must not be attributed to the requested ID.
If only displayed text is available, require `description_complete: false`, its explicit origin and a partial-description count; do not claim full capture.
Legacy/partial rows remain eligible for a later explicit invocation, not an infinite retry loop.

The permanent parser regressions use minimal conflicting-source inputs, not raw transcript/description corpus or test-pinned prose.
A real same-response public fixture independently captured from the native UI supplies the canonical-link counterexample.
Inspect actual CLI output and resulting rows; passing parser tests alone is not live HTTP proof.

## Source coverage and publication

Inventory regular videos, Shorts, live uploads and relevant primary source links separately.
Observe actual continuation exhaustion; an arbitrary scroll cutoff and ranked-search exhaustion are not all-source completeness.
Deduplicate by exact video ID and distinguish original recordings, restreams, commentary and hash-verified transcript reuse.
Record full/partial/unread text ranges and explicit native-caption or login boundaries.
Screenshots must be actual source frames with video/time/URL/hash and visual inspection, not generated substitutes.
Only positive rights-qualified allowlists enter immutable Drive archives; verify downloaded bytes, member hashes/CRC and representative text/images.
Export authored summaries, factual indexes/citations and limited source-frame quotations; full captions and unknown-license copied prose remain analysis-only.
Full third-party code/docs require verified redistribution terms and required notices, not merely public accessibility.
Never publish credential-shaped links, sealed tokens, cookies, headers, signed media URLs or personal/session configs, even when found in a public source.
Private source capture is not public-code adoption, original proprietary implementation proof, a security audit or reproduced performance.

## Repository and documentation refresh

Use `dmb trending find <terms> --out DIR --json` with a stale fixture catalog. On failed refresh, require a warning, retained search results and byte-identical catalog files. Use `--no-refresh` to prove the same catalog stays usable without network access.
Use `dmb trending docs <terms> --skill NAME --out DIR --no-refresh --json` with saved source state. Check the source restriction, result order and saved failure warnings. Only bundled HTTPS documentation hosts may be contacted; prove first fetch, changes and restamp suppression with synthetic index responses.
Use `dmb trending candidates <terms> --limit 1 --json` to distinguish the total metadata matches from displayed rows. The snapshot neither approves licensing nor establishes that a repository is suitable.

## HAR minimization

Run `dmb har sanitize --har INPUT --output NEW` on a synthetic capture. Check removal of headers, cookies, fragment, query values and opaque bodies; check the ordered query names and JSON shapes that remain. Refuse credential-bearing or non-HTTP(S) URLs. Run again against the existing output and verify that its original bytes survive. Review paths, names and shapes before sharing even a sanitized capture.
