---
name: motion-graphics
description: "Motion graphics, VFX/FX research and production: discover GitHub tools, study TikToks, Instagram Reels and long-form YouTube, and design original shots. Direct 2D and 2.5D stickman cartoons, fix poses and timing by frame, or build code-rendered promos, 3D/physics, pixel art and hand-painted animation. Blender MCP, librosa beat sync, deterministic rendering, STORYBOARD.md and dmb gate motion."
metadata:
  as-of: "2026-12-07"
---

# Motion Graphics & Code-Rendered Video

Build studio-grade code-rendered videos, promos, explainers, 3D hero shots, pixel VFX, and hand-painted cartoons. Every frame must render deterministically as a pure function of time, backed by a written storyboard, beat grid (when music-driven), and 3-zoom visual proof.

- For character shorts, read [character direction and frame repair](references/character-shorts.md). After storyboard lock, prove the opening, decisive action and ending as three stills. Check the action silently with a fixed camera before adding depth, effects or sound. For a repair, isolate the first wrong frame and preserve the approved action outside the edit.
## Non-Negotiable Production Laws (Enforced by Blood)

1. **Lock `STORYBOARD.md` (or `MOTION_SPEC.md`) BEFORE coding scenes:**
   - Run `dmb gate motion init` to scaffold `STORYBOARD.md`.
   - Commit logline, chosen engine, visual direction, color arc, explicit **Banned** list, BPM/beat map (if music-driven), and per-shot viewer *reads* with hold budgets (`0.3 s/word + 0.5 s`, last line `>= 2 s`, wordmark `>= 1 s`).
   - Active pre-write hooks block new or rewritten motion-graphics compositions until `STORYBOARD.md` or `MOTION_SPEC.md` exists.
2. **Pure function of frame/time (`f(frame)` / `f(t)`) — zero nondeterminism:**
   - Drive every transform, particle, shader uniform, camera move, and line boil from `useCurrentFrame()` (Remotion), `seek(t)` (HyperFrames/HTML), or an explicit frame counter.
   - **Hard-blocked by `dmb gate motion` and `dmb gate slop`:** `Math.random()` (use seeded PRNG / Remotion `random(seed)` / `hash(i)` / `boilSeed(key)`), `Date.now()` / `performance.now()` / `new Date()`, `setInterval` / `setTimeout` / `requestAnimationFrame` accumulation, CSS `transition:` or `@keyframes` inside Remotion compositions, and unbaked `useFrame((_, delta) => ...)` physics integration.
3. **One motion engine per composition — pick from the verified 11-repo stack:**
   - **Product launch / promo videos:** Remotion (`useCurrentFrame`, `interpolate`, `spring`) + shot-card grammar (`Vincentwei1021/video-shotcraft`, Apache-2.0) + real 2x Playwright UI captures (never hand-drawn fake UI). Use HyperFrames (Apache-2.0) if `> 3` team seats without a Remotion license.
   - **Multi-style code cinema:** Treatment-first `DIRECTOR` brief + isolated style tokens + deterministic render/post pipeline (`lemomo-ai/lemo-opuscar` MIT code architecture; docs are CC BY-NC 4.0 — follow clean-room rules only).
   - **Real 3D hero motion:** `mrdoob/three.js` (MIT) / React Three Fiber + `@remotion/three`.
   - **Real rigid-body physics:** `pmndrs/react-three-rapier` (MIT) — bake or step deterministically at fixed `1 / fps` per frame; never accumulate wall-clock `delta`.
   - **Cinematic post-processing:** `pmndrs/react-postprocessing` (MIT) — merged `EffectPass` + MSAA (`Bloom` with luminance threshold, focal `DepthOfField`, subtle `Noise`, restrained `ChromaticAberration`).
   - **Pixel art VFX & sprite sheets:** `patch-gg/pixelfx` (MIT) — dual `color` + additive `light` buffers, 4x4 Bayer dither, seeded RNG, character `act` (wind-up, release, hit-freeze, recovery), sprite-sheet export.
   - **Hand-painted 2D cartoons:** `JohnHeibel/ClaudeAnimationBase` (MIT) — `p5.js` + `p5.brush`, 12 Hz per-element `boilSeed(key)`, flat 2D drawn model-sheet views (no 3D projection), zero text ("show, don't write"), 12 animation principles.
   - **Photoreal / hero 3D modeling & camera flights:** Blender via `ahujasid/mcp-for-blender` (GPL-3.0 external MCP only, localhost, never vendored) with a render-look-fix loop.
   - **Beat-synced editing & sound:** `librosa/librosa` (ISC) — least-squares linear beat-grid fit (`residual <= +-15 ms`, never trust raw `beat_track` tempo scalar alone), 0.5x/1x/2x disambiguation, HPSS/drum-stem 3-band hits (kick/snare/hi-hat), float seconds until final `beatF()` frame conversion, post-render cut error `<= 3 frames`, `-14 LUFS / <= -1 dBTP`, SFX peak `+1 frame` after picture, dual with-BGM + SFX-only export.
   - **Prompt archetypes & viral pacing study:** `yihui-dev/awesome-opus5-5-videos` (MIT) and `joeseesun/opus-video-prompts` (no license — inspect taxonomy only, never copy prompts verbatim).
4. **Fail-closed 3-zoom visual review (never ship round 1):**
   - Run `dmb gate motion --fail-on-p1` -> must exit `0`.
   - Inspect **three zoom levels**: (1) **Contact sheet** (every shot start/mid/end), (2) **Consecutive-frame strips** (`0.1–0.2 s` around every cut, turn, hit, transition), (3) **Full-res crops** (typography floors `>= 84 px` headline / `>= 56 px` captions at 1080p, faces, contact points).
   - Watch full-speed MP4 with sound; when remaking a reference video, pair with `skill://deepmodebot/references/techniques/video-forensics.md` and `dmb gate motion-diff <ref> <cand>`.
   - Pass rendered artifacts + `STORYBOARD.md` (zero authoring excuses) to a clean-context blind critic using the `P/F/V/S/B/D/A/Q` checklist; fix the worst 3 issues per round across 3+ polish passes.

## Route by Task

| Task | Read |
| --- | --- |
| Pick engines, inspect all 11 verified repos & license boundaries | `references/repo-stack-matrix.md` |
| Direct a stickman or 2.5D short from one brief or in stages; fix contact, parallax, camera illusions or caption drift; compare @Nik7517's animation tools | `references/character-shorts.md` |
| Static motion craft findings, priorities and upstream sources | `references/motion-craft-gates.md`; for interactive UI findings see `skill://frontend-ui/references/playbook/ui-craft-gates.md` |
| Music beat-grid fitting (`librosa`), drum-band hits, SFX & `-14 LUFS` mix | `references/beat-sync-and-sound.md` |
| 3D (`three.js`), baked Rapier physics, postprocessing, `pixelfx`, `p5.brush`, Blender MCP | `references/visual-craft-and-physics.md` |
| `STORYBOARD.md` template, viewer *reads* timing, 3-zoom QA & `P/F/V/S/B/D/A/Q` rubric | `references/review-checklist-and-storyboard.md`, `assets/templates/STORYBOARD.md` |
| Deconstruct or verify a remake of an existing reference video | `skill://deepmodebot/references/techniques/video-forensics.md` |
| Product UI tokens, typography & scroll-scrubbed web landing choreography | `skill://frontend-ui` |
