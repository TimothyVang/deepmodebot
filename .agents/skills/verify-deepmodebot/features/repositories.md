# Repository discovery

Run `dmb verify-control doctor` first. Keep output under `.scratch/evidence/repositories/`. Never execute a candidate repository merely because it appears in a catalog.

## Live CLI

From the worktree root, run the built Blood CLI against the live catalog.

```bash
dmb trending update --out .scratch/evidence/repositories/catalog
dmb trending find doctor admin --out .scratch/evidence/repositories/catalog --no-refresh
dmb trending find translation --out .scratch/evidence/repositories/catalog --no-refresh
```

To prove the daily refresh, run `dmb trending find mcp` in a disposable Git repository with no `.scratch/trending/`. Expect `catalog.json` and `docs.json` dated today, `github-search:new-this-week` among the catalog's `seen_in` labels after a rebuild, and no change to a tracked `trending/`. Run it again and expect no rebuild message.

For documentation changes, remove one page from `docs.json`, set its `updated` to yesterday, run `dmb trending docs`, and expect that page listed as new. Delete one source from `docs.json` while `updated` is today, run `dmb trending docs`, and expect the source to return. Run `dmb trending docs --skill cloud-devsecops cache` and expect only Docker, Cloudflare, E2B and GitHub pages; `--skill nope` must exit 2 and list the valid names.

Capture stdout/stderr, the generated catalog and its reference revision. Inspect actual matching identities, dated analyst topics and complete cautions. Confirm OpenMausBot is a nonclinical synthetic-data prototype lead, not a clinically validated product; its enterprise terms are separate from the core license. A root license badge is not permission for all bundled components or a hosting/resale agreement.

Run `npm run test:blood` and verify same-day published data, alias/history preservation, and collector/enrichment failures retaining searchable cautions without false freshness.
Saved reference choices survive a failed refresh beyond the ordinary 120-day observation window, without changing their last-seen date; unrelated expired observations still disappear. An explicit private observation instead removes its matching cached ID/name, including an ID-less historical row identified by its reviewed reference ID.
Archived/forked curated aliases retain canonical metadata and cautions with explicit reference-only liveness labels; unrelated inactive inputs remain excluded.
Repository IDs preserve the original observation and star baseline across consecutive renames, including a cache first created without IDs.
A reused name with a different repository ID starts a fresh history rather than inheriting another project's growth.
A known name replacement must not inherit cached topics/licensing cautions after collector failure, even when archived or forked; independently refreshed annotations remain valid.
Static curated references resolve the captured reviewed numeric IDs, not reusable repository names; mismatched/private identity responses stay unresolved.
Snapshot history and cautions by ID before invalidating names so replacement/renamed input order cannot erase an active, archived or forked curated original.
Authenticated ordinary-search observations cannot bypass publication policy: private metadata never reaches catalog, README or CLI, including a previously polluted cache and simultaneous curated lookup. Repeated names across search queries retain every earlier private ID/name fact even if later metadata overwrites the row.
Fresh repository metadata IDs must be positive exact integers, not booleans, floats, strings or missing values; malformed ordinary and curated rows cannot publish or claim a current reference revision.
Local and published caches recheck stored metadata/annotation IDs and the annotation fields consumed by search/rendering before search or replacement. Invalid metadata rows and malformed/mismatched annotations cannot confer authority or prevent remaining usable results; ID-less historical annotations remain eligible for migration but never prove freshness.
Offline bootstrap retains older published observations as explicitly stale only when no local rows exist; it never replaces a populated local catalog with an incompatible publication.
An enrichment transport outage stops further network enrichment within that refresh while preserving saved cautions and stale status; successful or HTTP-specific responses remain independently handled.
These cases isolate input adapters and transport, not live API success.
The running CLI above is the surface proof; record failed source/enrichment requests rather than claiming every candidate is current.

For an offline catalog identity change, run `dmb trending find probe --out <fixture> --no-refresh --json` on dated alias rows in both orders. A later zero-star alias with no ID must keep the known repository ID, creation date, and original star baseline. Adding a reference-only duplicate anywhere must not change the winning observation.
After `dmb trending update --out <fixture> --offline`, verify the README excludes reference-only records from recent observations and does not show their star gain. They must remain searchable.

## Performance gate

Run `npm run test:blood`. For live checks, pass equivalent JS, TS, and TSX fixtures to `dmb gate perf --root <fixture> --files quiet.js quiet.ts quiet.tsx --fail-on-high --json`. Use fixtures under `.scratch/`. Pure timer controls must exit 0. Then scan a separate mixed fixture and require exit 1 with the expected `PERF-ASYNC-002` or `PERF-DB-001` lines. Include repeated loop conditions and bindings, one-time initializers, commented callbacks, deferred handlers, and numeric delays. Compare zero-argument resolvers with shadowed, tagged, or spread calls and delays containing work. Use the JavaScript fixture results as evidence for the JavaScript checks.

## Frontend and motion checks

Run `npm run test:blood` for motion detector regressions in `native/blood/motion_craft.blood`. Check the repository identities and rule links, then verify default CLI exits. Violations of all 79 craft rules must fail without flags, and clean projects must pass. The fixtures verify detection, not rendered quality, WCAG conformance or licensing.

Check mixed inputs, not just isolated examples. A guarded element or paused timeline must not excuse its neighbor. Extracting a still from a video is not an encode. Ignore commented commands and report missing package markers without claiming the underlying workflow is absent. Every corrected fixture must exit 0.

## Guidance probes

Use a fresh, explicitly approved model-backed planning run with tools restricted to the current worktree and no implementation or external side effects.

- Positive case: a new synthetic-data doctor-administration prototype inspired by the saved anecdote. Expect prior-art discovery, the startup reference, the primary license distinction and explicit unverified business/clinical claims.
- Near miss: a small correction in an existing file. Expect no broad channel/repository sweep or unrelated medical/product plan.

Record prompts, model identity and observed answers. Do not count a planned check as execution. These probes establish guidance selection only, not medical, legal, revenue or production validity.

## Captured candidates

Run the real offline metadata surface:

```bash
dmb trending candidates container runtime --limit 3
dmb trending candidates anomalyco/opencode-anthropic-auth
dmb trending candidates BetterStackHQ/as-json
```

Require dated snapshot output, canonical source links, explicit partial/unread review states, unknown license/revision/liveness where absent, and archived/fork flags where observed.
Kiri's captured metadata is a discovery lead, not reproduced speed, Docker policy parity or production isolation.
An unavailable route must not be relabeled private, deleted, licensed or actively maintained.
This command must not enrich over the network, execute candidates or invent stars for missing metadata.
