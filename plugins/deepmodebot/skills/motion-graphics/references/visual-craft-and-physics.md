# Visual Craft, 3D, Physics, Pixel VFX & Hand-Painted Animation

Clean-room engineering mechanics distilled from `mrdoob/three.js` (MIT), `pmndrs/react-three-rapier` (MIT), `pmndrs/react-postprocessing` (MIT), `patch-gg/pixelfx` (MIT), `JohnHeibel/ClaudeAnimationBase` (MIT), `lemomo-ai/lemo-opuscar` (MIT code layer), and `ahujasid/mcp-for-blender` (GPL-3.0 external tool).

## 1. Real 3D (`three.js` / R3F + `@remotion/three`)

- **Deterministic camera & time:** derive camera spline position, target, FOV, and object transforms directly from `frame / fps` (`useCurrentFrame()`). Never mutate scene state cumulatively inside `useFrame` without resetting from `t`.
- **Lighting hierarchy over flat ambient:** establish a motivated key light, subtle cool/warm rim separation, grounded shadows, and PBR roughness contrast (matte ground vs specular hero).
- **Procedural assembly choreography:** stagger sub-part arrivals by spatial index or radial distance with long-tailed `expo.out` / spring curves (`damping 0.75–0.9`) rather than moving all sub-meshes linearly in unison.
- **Keep 3D typography crisp:** render UI panels at 2x+ texture resolution with mipmaps/anisotropy tuned, or composite razor-sharp 2D DOM/SVG titles over the 3D canvas.

## 2. Deterministic Rigid-Body Physics (`react-three-rapier`)

- **Never step live wall-clock physics during parallel frame renders.** Headless renderers render frame 42 and frame 180 on separate workers — unbaked Rapier worlds diverge and flicker.
- **Two approved deterministic patterns:**
  1. **Pre-bake simulation to JSON keyframes:** run a fixed-timestep Rapier simulation (`dt = 1 / fps`, fixed seed, deterministic initial transforms) offline into `physics_bake.json`, then interpolate transforms purely by `frame` at render time.
  2. **Deterministic single-thread fixed-step replay:** when rendering sequentially, step the Rapier world exactly `step(1 / fps)` per frame with `paused` auto-stepping disabled and deterministic body ordering.
- **Tactile mass cues:** vary restitution, friction, and angular damping so heavy objects settle with minimal bounce while light pieces scatter and ring out.

## 3. Cinematic Post-Processing (`react-postprocessing`)

- Combine effects inside a single merged `<EffectComposer multisampling={4}>` so passes merge into one shader pass without banding or jagged edges.
- **Restraint rules:**
  - `Bloom`: set `luminanceThreshold >= 0.85` with `mipmapBlur` so only intentional emissives/highlights glow — never wash out UI text or midtones.
  - `DepthOfField`: use focal distance to direct the viewer's eye to the active read, never blur the subject the viewer is supposed to read.
  - `Noise` / `Vignette` / `ChromaticAberration`: keep subtle (`opacity <= 0.04`, micro-pixel offset only on peak impacts) to kill sterile CG banding without looking like cheap filter soup.

## 4. Dual-Buffer Pixel Art VFX (`pixelfx` Pattern)

- **Two buffers per frame:** draw hard-stepped palette pixels into a `color` buffer (opaque, 4x4 Bayer dithered, or true translucent smoke) and additive glow into a separate `light` buffer; composite once at the end and display with `image-rendering: pixelated`.
- **Zero `Math.random()`:** every particle, spark, and noise lookup uses a seeded deterministic PRNG; looping VFX use phase-periodic noise (`sin(phase * TAU * n)` / `tileNoise`) so frame `N` wraps seamlessly into frame `0`.
- **Give VFX an `act`:** never trigger a hero blast on a frozen sprite. Stage anticipation wind-up before `t = 0`, pose snap on release, `1–2` white hero impact frames + brief hit-freeze (`<= 0.2 s`), target reaction/shake, and follow-through recovery.
- **Visual defect fixes at 1x resolution:**
  - Mushy read -> fewer ramp steps, bolder silhouette, single focal point.
  - Speckle -> remove single-pixel noise on small shapes; quantize cleanly.
  - Floaty -> faster attack (`outQuart` / `outExpo`), shorter total duration, brighter core + darker edge steps.
  - Washed out -> lower additive light strength (`0.2–0.5`), reserve pure white for the hottest core pixel only.
- **Export:** deliver transparent grid sprite sheets + Aseprite-compatible JSON metadata for Godot, Unity, Phaser, or Canvas, and run automated checks (bounds, empty one-shot ending, loop seam, zero unseeded RNG, frame budget).

## 5. Hand-Painted 2D Cartoon Craft (`ClaudeAnimationBase` / `p5.brush` Pattern)

- **Medium authenticity:** paint fills as soft watercolor washes and outlines as ink strokes (`p5.brush` / textured brushes), never flat vector `rect`/`ellipse`. Avoid pure `#000000` / `#ffffff`; use warm ink and paper cream tones.
- **Controlled 12 Hz line boil:** reseed jitter at 12 fps (`BOIL`), assigning **every independent object its own deterministic `boilSeed(key)`** so one moving prop never causes static background elements to randomly jitter. Use `hash(i)` for elements that must stay locked (stars, landmarks).
- **Flat 2D model-sheet turns (no fake 3D):** rotate characters through drawn key views (`front -> 3/4 -> side -> back 3/4 -> back`). Convey depth via overlap, scale, and atmospheric desaturation — never 3D projection.
- **Zero text in narrative cartoons:** show emotions and cause-and-effect through acting, silhouettes, and painted symbolic marks (`!`, `?`, sweat drops, hearts), never explanatory signs or captions.
- **12 Animation Principles against mechanical code motion:**
  - Anticipation before every major move; squash & stretch preserving volume; slow-in / slow-out (`easeOut` / `backOut`, never raw linear `lerp`); arcs instead of straight lines; overlapping action & follow-through (eyes lead -> body -> arms/props settle last); **anti-twinning** (offset arm angles, blinks, and crowd phases so code never mirrors symmetrically); exaggerated silhouettes; alive idle motion (`feel`) and subtle camera drift so no frame looks dead/frozen.

## 6. External Blender MCP Workflow (`ahujasid/mcp-for-blender` — GPL-3.0 Tool)

- Treat Blender MCP strictly as an external localhost authoring server (never vendor GPL-3.0 code into MIT projects; keep socket bound to `127.0.0.1`).
- Follow a **blockout -> light -> render -> inspect -> refine** loop: verify one joined seam and camera framing on a fast viewport/Eevee still before committing Cycles sample budgets or multi-second camera flythroughs.
- Lock animation timing to the shared BPM / shot clock (`STORYBOARD.md`) before exporting PNG sequences or EXRs for final audio muxing.
