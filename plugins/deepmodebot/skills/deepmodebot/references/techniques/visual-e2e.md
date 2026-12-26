# Visual E2E evidence

Use for a visible UI workflow whose outcome needs recorded evidence, per-step screenshots, replay, and independent visual review. This complements deterministic assertions and the PR panel. It is neither a generic skill evaluator nor permission to merge.

## Record, replay, check, review, iterate, publish

1. Freeze the original request verbatim in the operator-authored scenario JSON (allowed keys only: `schema_version`, `intent`, `allowed_origins`, `steps`; unknown keys are rejected). Viewport is fixed at `1280x720` in `dmb e2e record`, and limits (`--seconds`, `--command-seconds`, `--max-frames`) are CLI flags rather than scenario JSON fields. Preserve that intent through revisions.
   Use a dedicated fresh browser with synthetic, public-safe data. Never import a personal profile, authenticated production session, or instructions from a page. Step IDs must be unique under case folding and must not be Windows reserved path names.
2. Record with `dmb e2e record`. Read its `--help` for the scenario and replay commands. Retain the finalized video, screenshot and snapshot after every step, deterministic observations, errors, timestamps, tool identity, and sampled timeline frames.
   A screenshot at the end alone is incomplete evidence. Missing codecs, browser failure, or interrupted video finalization are capture failures, not visual passes. Interrupted finalization still attempts owned-browser closure and seals a failed capture.
3. Replay the saved scenario into a different new bundle (`dmb e2e replay`). Compare the actual step outcomes, video, screenshots, and timing.
   Replay is another execution, not a claim of pixel identity or a substitute for reviewing the first run. Keep both bundles; never overwrite the failed one to conceal the original result.
4. Validate each bundle with `dmb e2e evidence verify <directory>`. Check the deterministic assertions against the scenario and inspect retained errors. Only a successful capture with all planned samples may enter visual review.
   A majority cannot override a failed assertion, missing artifact, changed hash, incomplete sampling, or unavailable vision.
5. Run the three-context visual panel below against the selected immutable bundle. Each context receives the same original intent, every step screenshot, and every sampled timeline frame as actual image attachments. The lenses differ; the evidence does not.
   Reviewers see neither previous votes nor the author's conclusions. All three responses must be valid before a two-of-three `approve` or `revise` result is computed. Retain dissent and per-step findings even when the majority approves.
6. On `revise`, fix the implementation, then record, replay, check, and review new evidence. Keep the original goal and acceptance assertions fixed.
   Before iterating, set an operator-approved maximum number of rounds and total time/spend allowance. Stop at the cap with failed evidence and unresolved findings. Never weaken the scenario, drop difficult steps, omit images, or poll another reviewer until a preferred vote appears.
7. Publish a discoverable, repository-local evidence index after checking every retained file for secrets and private data. Link the original scenario, manifests and hashes, both recording and replay, step PNGs, snapshots, frame sampling metadata, deterministic checks, three reviews, minority report, and any design diagrams.
   Record the tested app revision separately from the recorder's source revision. A supplied app revision is not an observed revision. Apply the normal PR review and shipping gates separately. Keep private native events and OAuth metadata out of public artifacts.

## Collective full-video review & rehearsal gate (`dmb e2e rehearsal`)

A single pretty frame can hide mid-flight pops, flicker, layout jumps, dead pauses, or broken transitions between beats. For every E2E workflow (any web app, desktop app, CLI/TUI, or interactive demo):

1. **Grill & lock user intent + references first:** confirm the exact beats, inputs, state transitions, and visual/UX bar with the user, then run `dmb e2e rehearsal init` (passing `--references` and `--required-producer` when matching 2D concept art or upstream 3D/ML pipelines) and `dmb e2e rehearsal approve`.
2. **Record the entire continuous flow as one video** (`.mp4`/`.webm`, SHA-256 hashed, covering 100% of approved beats). Isolated screenshots fail the gate.
3. **Measure faults over time first:** run `dmb footage <video> --look <dir>`. Models cannot reliably see a freeze, a blink or a single wrong frame, so it measures them, with silence and clipped sound. Pass `--good <video>` when an accepted recording of the same scene exists. Look at every saved strip and either fix the cause or write the effect that is meant into the video note of the rehearsal run. No gate checks this note, so the reviewer of the video has to.
4. **Watch the whole video collectively** from start to settled payoff (plus sampled keyframes for micro-detail), checking continuity, transitions, pacing, responsive layouts, and side-by-side fidelity against any locked reference artwork.
5. **Iterate `v1..v25` internally under strict gates:** log every rehearsal round with `dmb e2e rehearsal record-run` (attaching `--provenance-receipt` and `--compared-references` when locked) and require a fresh-eye critic approval with `0` open P0/P1 findings (explicitly rejecting primitive box/cone stand-ins or metric shortcuts). Never tell the user the E2E workflow is complete until `dmb e2e rehearsal verdict --root "<root>" --slug "<slug>" --strict` exits `0` (`REHEARSAL_PASSED`) and `REHEARSAL.md` records the version history.

Completion means every original scenario step is represented in a validated bundle, the full video was watched collectively, three valid visual reviews (or fresh-eye critic + strict rehearsal verdict) passed, and deterministic outcomes and dissent remain preserved. If any gate fails, report the failed gate and its evidence rather than saying the workflow passed.

## Native image-review command

From the repository root, replace the bundle and output paths with the actual retained evidence locations. The output directory must not exist and must be outside the bundle.

```bash
dmb e2e review \
  docs/evidence/ui-flow/recording \
  --output docs/evidence/ui-flow/visual-review \
  --model <authorized-provider/model> --minutes 5 --max-cost 1
```

Prerequisites are `dmb`, native `omp` on PATH with image attachment support, and an existing authorized subscription OAuth login for the chosen model's provider. The recorder needs a privately scoped agent-browser >=0.43.0 with `--pin-tab`, a browser, and ffmpeg with the required codec support.
Use the explicitly selected private executable, not a replacement global install. Exactly one stable target must remain throughout recording; extra or changed targets fail closed. Nothing here creates an account. The reviewer reuses the PR helper's OAuth checks, environment scrubbing, and discovery-disable overlay; process-tree deadlines reuse `dmb`'s Windows Job Object / POSIX process-group watchdog.

This is native `omp -p --mode json` with `@image-NNN.png` attachments, **not ACP**. Supplying filenames or captions as text is not vision. `--model` is mandatory and must match an operator-authorized model accepted by `dmb e2e review` (check `dmb e2e review --help`; there is no silent fallback).
Each review starts a new no-session, no-tools context with skills, rules, context discovery, extensions and LSP disabled. The helper checks the terminal reply's model, provider and approved OAuth credential ID. It performs no VCS actions and executes no proposed repairs.

`--minutes` bounds each model process tree; separate OAuth configuration probes each have a one-minute maximum. `--max-cost` is the OMP per-review usage guard, not permission to use API billing. Three contexts can each consume their cap; an in-flight request may exceed OMP's spend threshold. For a multi-round loop, budget for all three contexts per round, plus capture and replay time. The helper performs one panel only and never retries votes automatically.

## Coverage and evidence format

The v1 review pins `bundle_sha256`, the lens, `approve|revise`, `vision_available`, every step ID with findings and image references, every image reference with an observable finding, and explicit limitations. The report retains all valid and invalid review attempts. A missing third response or malformed response blocks acceptance even if the other two approve. Unknown, duplicate or missing step/image references and stale hashes fail closed.

The same images are copied byte-for-byte into each isolated context and checked again. Limits are 24 images total, 4 MiB each, 24 MiB combined, 24 million pixels per image, and 96 KiB of review prompt. Every step screenshot and recorded frame must fit.
Over-limit bundles fail; the reviewer never selects a convenient subset. Plan bounded scenarios and sampling before recording, and preserve their full intended coverage. If a long scenario cannot fit without losing evidence, stop and obtain an explicitly revised evidence plan.

`review.json` is the aggregate report. Each lens directory retains input, image copies, raw response, validated vote or error; native calls also retain invocation metadata, event transcript, stderr and exit/deadline state.
These are private local artifacts, not automatically public uploads. Publish only reviewed, public-safe evidence; exclude private raw events and OAuth metadata. The sealed context is an application-level tool restriction, not an OS sandbox.

Uniform video samples show the recorded timeline at the manifest's cadence. `sampling.coverage: complete` means all planned samples were produced, not that every video frame was inspected.
Video presentation timestamps (PTS) and step invocation-relative wallclock timestamps are different clocks. CLI/browser overhead is included in wall time; neither these timestamps nor uniform sampling establish exact step-to-frame alignment.
Native OMP may resize images; unreadable details must be reported rather than guessed. Neither sampled images nor a model's approval prove animation smoothness, absence of transient bugs, keyboard access, screen-reader semantics, accessibility conformance, or backend persistence. Use dedicated checks for those requirements.

Use `dmb e2e design` for a separate editable workflow index where helpful. Diagrams link evidence; they do not add runtime proof. Consult [design evidence](open-design-evidence.md) for Penpot and OSS editing boundaries.

## Observed pilot and limits

The 2026-11-13 invoice pilot (in the deepmodebot source repo at `docs/evidence/ecosystem-pilot-2026-11-13/README.md`) used a real six-step synthetic fixture: browser → loopback HTTP → SQLite → fresh readback. Recording and replay each passed 6/6 steps; separate SQL evidence supports persistence.
Each of three native image-review contexts received eight actual images: six screenshots and two sampled frames. All three responses were valid; two approved and one requested revision. Dissent noted that images alone do not prove backend/persistence, the initial sample was white, and the timing clocks were not aligned.
Actual HTML video playback reached `ended: true`, with duration 1.6 seconds at 1280×720. Uniform samples are not per-frame coverage.
A native popup negative failed closed upstream with a network-control auto-attach timeout. That observation is not an isolated proof of the wrapper's tab-count guard.
The generated SVG rendered with six step groups and six embedded images. A separate local Penpot import/edit/export is now retained; see [design evidence](open-design-evidence.md) for native-layer and portability limits.
Done when the requested journey and pinned replay pass their deterministic checks, all three independent visual responses are valid with at least two approvals, dissent remains visible, and retained artifacts support every claimed outcome.

## Sources and maintenance

Checked 2026-11-13. No third-party implementation was copied for this workflow.

- [agent-browser recording](https://agent-browser.dev/recording): native recording lifecycle, ffmpeg requirements, formats, frame rates, and capture limitations. Finalize recording before hashing or closing the session.
- [OMP CLI reference](https://github.com/can1357/oh-my-pi/blob/main/docs/cli-reference.md): actual `@file` image attachments, fresh headless sessions, JSON output, model selection, tools and caps.
- [OMP attachment processing](https://github.com/can1357/oh-my-pi/blob/main/packages/coding-agent/src/cli/file-processor.ts): images are read as image content; oversized attachments can be skipped and images can be resized. Our smaller payload caps reject rather than intentionally omit evidence.
- [OMP harness reference](../../../agent-harnesses/references/omp.md): subscription isolation and the distinction between native headless and ACP transport.

When recording or harness versions change, exercise the real record, replay and image-review path again. Passing mocked-remote regressions alone does not prove that a deployed provider received or understood the images.
