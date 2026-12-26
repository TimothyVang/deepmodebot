# 10 GitHub Repos for Code-Rendered Motion Graphics (`oqnK4XhnZYQ`)

Original synthesis for `TimothyVang/deepmodebot` from [10 GitHub Repos to 10x Your Claude Motion Graphics](https://www.youtube.com/watch?v=oqnK4XhnZYQ) (Reggie Junior, published 2026-12-02, duration 5:39) and all 11 primary-source GitHub repositories verified directly from source and license metadata.

## Coverage and evidence

- **Video:** `oqnK4XhnZYQ`, complete 58-segment English transcript across all 14 chapters (`0:00` to `5:29` of `5:39`), 63 storyboard tiles scanned, 14 unique 1080p keyframes captured (`contact_sheet.jpg`).
- **All 11 primary repositories verified via GitHub API & source inspection (2026-12-07):**
  1. `lemomo-ai/lemo-opuscar` (`github_id: 1389011744`, 26,589 stars): dual-licensed — `core/`, `tools/`, `styleboard/`, `plugin/` code is **MIT**, while `*.md` docs and style prompts are **CC BY-NC 4.0**; Clawd and third-party marks excluded.
  2. `mrdoob/three.js` (`github_id: 576201`, 120,578 stars, **MIT**): WebGL/WebGPU 3D rendering engine.
  3. `patch-gg/pixelfx` (`github_id: 1439372976`, 11,693 stars, **MIT**): 244 zero-dependency pixel art VFX with dual `color` + additive `light` buffers, 4x4 Bayer dither, seeded RNG, character `act` beats, and `tools/check.mjs` validator.
  4. `ahujasid/mcp-for-blender` (`github_id: 944414751`, 37,705 stars, **GPL-3.0**): localhost MCP server driving Blender 3D modeling, materials, lighting, camera paths, and render-inspect loops.
  5. `yihui-dev/awesome-opus5-5-videos` (`github_id: 1390273274`, 17,296 stars, **MIT**): curated viral code-rendered video prompt index.
  6. `joeseesun/opus-video-prompts` (`github_id: 1389900426`, 1,357 stars, **NONE** / unlicensed): 54 code-video prompt catalog.
  7. `JohnHeibel/ClaudeAnimationBase` (`github_id: 1384159311`, 3,515 stars, **MIT**): `p5.js` + `p5.brush` hand-painted 2D cartoon starter kit (`ANIMATION_GUIDE.md`, 12 Hz `boilSeed(key)`, flat 2D model-sheet views, zero text, *reads* storyboard, 3-zoom `render.mjs`).
  8. `pmndrs/react-three-rapier` (`github_id: 487288999`, 2,116 stars, **MIT**): Rapier rigid-body physics for React Three Fiber.
  9. `pmndrs/react-postprocessing` (`github_id: 262026124`, 1,923 stars, **MIT**): merged `EffectPass` post-processing (`Bloom`, `DepthOfField`, `Noise`, `ChromaticAberration`) for R3F.
  10. `librosa/librosa` (`github_id: 6309729`, 9,725 stars, **ISC**): audio/music analysis for percussive stem separation, least-squares beat-grid fitting, and drum transient detection.
  11. `Vincentwei1021/video-shotcraft` (`github_id: 1305663861`, 25,532 stars, **Apache-2.0**): Remotion promo-video skill with 124 shot recipe cards, `PageCam` 2.5D UI capture, Freesound CC0/CC BY SFX sourcing, `librosa` beat sync, Motion Workbench, and blind `P/F/V/S/B/D/A/Q` review.

## Adopted into deepmodebot

1. **Standalone library skill (`plugins/deepmodebot/skills/motion-graphics/`):**
   - `SKILL.md` (`as-of: 2026-12-07`), `assets/templates/STORYBOARD.md`, and 4 deep references (`repo-stack-matrix.md`, `beat-sync-and-sound.md`, `visual-craft-and-physics.md`, `review-checklist-and-storyboard.md`).
   - Registered in `LIBRARY_SKILLS` (`dev_tools.rs`), `deepmodebot/SKILL.md`, `references/README.md`, `references/catalog.md`, `frontend-ui/SKILL.md`, `NOTICE.md`, `README.md`, `assets/repo-references.json`, and `native/crates/dmb-tools/data/repo-references.json`.
2. **Automatic Rust Enforcement whenever the user does motion graphics:**
   - **Autoroute (`native/crates/dmb-orchestrate/src/autoroute.rs`):** dedicated `skill://motion-graphics` trigger regex + LLM router rule ensuring motion graphics, Remotion/HyperFrames/Three.js/Rapier/Postprocessing/pixelfx/p5.brush/Blender MCP/librosa beat-sync prompts always attach `skill://motion-graphics`.
   - **Pre-write hook guard (`native/crates/dmb-hooks/src/common.rs` + `agy.rs`, `claude.rs`, `omp.rs`):** blocks creating or substantially rewriting motion-graphics compositions until `STORYBOARD.md` (via `dmb gate motion init`) or `MOTION_SPEC.md` exists.
   - **Executable Rust determinism gate (`native/crates/dmb-gate-rules/src/motion.rs` + `dmb gate motion` + `dmb gate slop`):** blocks P0/P1 nondeterministic render bugs in motion-graphics compositions (`Math.random()`, `Date.now()`/`performance.now()`/`new Date()`, `setInterval`/`setTimeout`/`requestAnimationFrame`, CSS `transition`/`@keyframes`/Tailwind `animate-*` in Remotion, and unbaked `useFrame(..., delta)` mutation) plus `dmb gate motion init` storyboard scaffolding.
   - **Self-Grill prosecutor checks (`native/crates/dmb-orchestrate/src/self_grill.rs`):** injects 3 critical `motion-graphics` checks (`motion-storyboard-contract`, `motion-determinism-gate`, `motion-3zoom-visual-proof`) whenever motion-graphics compositions change.

## Rejected or bounded claims

- **"Copy-paste all 10 repos directly into your project" (`0:55`-`1:08`):** Rejected because licenses vary sharply — `lemo-opuscar` docs/prompts are **CC BY-NC 4.0**, `mcp-for-blender` is **GPL-3.0** (external localhost MCP only), `opus-video-prompts` has **no license**, and `Clawd` character art belongs to Anthropic. All legal boundaries are enforced in `repo-stack-matrix.md`, `repo-references.json`, and `NOTICE.md`.
- **Single-prompt "studio quality" without iteration (`3:03`):** Rejected; primary sources (`pixelfx`, `ClaudeAnimationBase`, `video-shotcraft`) agree one-shot renders fail on timing and seam pops, so `skill://motion-graphics` mandates `STORYBOARD.md` + 3-zoom visual QA (`--sheet`, `--strip`, `--crop`) + 3+ polish rounds + blind critic review.
- **Unbaked live physics & raw `librosa.beat_track` scalar tempo:** Bounded with hard Rust gates and least-squares grid fitting (`residual <= +-15 ms`) so parallel headless renders never diverge or drift off-beat.
