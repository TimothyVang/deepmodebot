## 5b. Awwwards choreography, scroll architecture & hardware-gated WebGL

Use this playbook on **Persuade / Flagship** sites (portfolios, studios, launches, landing pages, scrollytelling) where craft, spatial rhythm, and continuous motion earn an Awwwards 8.0+ bar. Keep daily **Operate** surfaces on `05-motion.md`.

### 1. Single ordered RAF clock (zero dual-RAF jank)

Never run competing `requestAnimationFrame` loops (`Lenis autoRaf: true` + `R3F frameloop="always"` + `GSAP ticker`). Competing loops cause 1-frame DOM/canvas desync and 60 fps idle GPU burn.

- **Ordered pipeline (Studio Freight / Darkroom pattern):** drive one master loop (`Tempus` or `gsap.ticker`) in strict ascending order:
  1. `order -1`: `lenis.raf(time)` (`autoRaf: false`, `wheel.lerp: 0.125`, `respectReducedMotion: true`).
  2. `order 1`: WebGL/R3F `advance(time / 1000)` only when awake (`frameloop="never"` or `"demand"`).
  3. `order 10`: Scroll-bound animation engine (`gsap.updateRoot(time / 1000)` with `gsap.ticker.lagSmoothing(0)`, or `animejs` `engine.update()`).
  4. `order 1000`: Batched DOM write queue (`mutate()`).
- **GSAP + Lenis minimal bridge:**
  ```ts
  lenis.on('scroll', ScrollTrigger.update);
  const tick = (t: number) => lenis.raf(t * 1000);
  gsap.ticker.add(tick);
  gsap.ticker.lagSmoothing(0);
  // Cleanup MUST pass the exact same function reference:
  return () => { gsap.ticker.remove(tick); lenis.destroy(); };
  ```
- **Never fight smooth scroll:** never combine CSS `scroll-behavior: smooth` with Lenis or GSAP `ScrollSmoother`, and never call `ScrollTrigger.killAll()` inside a component cleanup (always scope to `gsap.context()` and call `ctx.revert()`).
- **Non-passive scroll ban:** attach scroll/wheel/touchmove listeners with `{ passive: true }` unless writing a verified custom virtual-scroll engine (and document the waiver in `DESIGN.md`).

### 2. Design-frame fluid scaling & optical typography

- **Artboard-locked grids:** establish a 12-column desktop grid (`1440px` frame) and 4-column mobile grid (`375px` frame) with CSS column math (`--column-width: calc((var(--layout-width) - (var(--columns) - 1) * var(--gap)) / var(--columns))`). Hang headlines, media, and metadata on 2–3 strong vertical grid lines.
- **True viewport units:** use `100svh` for desktop hero frames and `100dvh` for dynamic mobile viewports; never rely on raw `100vh` (clips on mobile Safari) or `width: 100vw` (triggers horizontal overflow). Pair with `overflow-x: clip` and `scrollbar-gutter: stable`.
- **Display scale & optical tightness:** Persuade heroes need dramatic scale contrast (`h1 / body >= 3.0x`, often `4.5x–9.0x` on flagship posters; measured SOTY/SOTM sites: Lusion `9.0x`, Noomo `7.5x`, Lando Norris `4.46x`). Set display `line-height: 0.85–0.98`, tight negative tracking (`-0.025em` to `-0.05em`), and `text-box: trim-both cap alphabetic` on display labels and buttons.
- **Variable fonts & `document.fonts.ready`:** prefer 1 variable `.woff2` file per family (`<= 4` font files total, max 2 preloaded, `display: swap`). Defer `SplitText` or line-break calculations until `await document.fonts.ready` so masked line wrappers match final glyph metrics.
- **OKLab surface derivation:** derive subtle hover/surface shades with `color-mix(in oklab, var(--fg) 6%, var(--bg))` so theme flips stay cohesive without token sprawl.

### 3. Continuous motion choreography & LCP safety

- **One motion verb, not ten:** derive one physical motion verb from the brand concept (e.g., curtain wipe, editorial slip-mask, architectural snap, tension spring). Keep every section loyal to that verb; never bolt uniform `opacity: 0; translateY(20px)` fade-ups onto every block.
- **Timing baseline:**
  - Interactive hover/micro-verb: `220–450 ms` (`power3.out` / `cubic-bezier(0.22, 1, 0.36, 1)`).
  - SplitText masked line reveal: `900–1300 ms`, `60–100 ms` stagger (`expo.out`), with `padding-bottom: 0.08em` so descenders never clip.
  - Media clip-path unveil: `1100–1500 ms` (`expo.out`).
  - Page transition curtain: `700–1050 ms` (`expo.inOut`), or native `::view-transition` (`150–250 ms` opacity crossfade with `pointer-events: none`).
  - Scroll-scrubbed timelines: `ease: "none"` with `scrub: true` or `0.5–1.0`.
- **LCP-safe reveals (never hide SSR hero text):**
  - Guard initial hiding behind a late-hydration check (`performance.now() > 2500` skips hiding).
  - Apply `[data-reveal]` attributes via JS layout effect so no-JS renders visible.
  - Cap list staggers (`min(calc(var(--i) * 60ms), 600ms)`) so deep rows never stall.
  - Keep a permanent `.sr-only` copy beside `aria-hidden="true"` split-text spans.
  - Promote compositor layers (`will-change: transform`) *only* while `data-scrubbing="true"` is active; never sprinkle >5 static `will-change` declarations across a stylesheet.
- **Pointer micro-verbs:** drive magnetic buttons or contextual followers with `gsap.quickTo` (zero per-frame allocations, zero React `setState` on `mousemove`). Wrap hover effects in `@media (hover: hover)`, mirror on `:focus-visible`, and **never** hide the native cursor (`cursor: none` is a hard P1 fail; 19/19 live SOTD winners keep the native cursor visible).
- **Sticky over JS pinning:** prefer CSS `position: sticky` inside a tall parent container plus scroll progress callbacks over heavy JS `pin: true` whenever possible; collapse horizontal pans to vertical stack or native `overflow-x: auto; scroll-snap-type: x mandatory` on `< 768px`.

### 4. Hardware-gated, render-on-demand WebGL & shaders

Only add WebGL/Canvas when it directly carries the site's concept. When used:

- **Single persistent root `<Canvas>`:** mount one root canvas and portal per-page meshes (`tunnel-rat` pattern) to avoid Chrome's ~16-context cap and route-change context thrash. Lazy-load Three.js/OGL only on routes with active consumers.
- **Render on demand + sleep lease:** run `frameloop="demand"` (or `"never"` under Tempus). Wake on scroll/pointer/resize with a short grace window (`~2s`), pause immediately when `document.hidden` or scrolled past the canvas (`ResizeObserver`-cached height, never reading `clientHeight` inside scroll).
- **Zero-jank DOM-to-WebGL sync:** align an `OrthographicCamera` at `1 world unit = 1 CSS px` and update mesh rects only on scroll/resize/transform events (diff against cached rect; wake only when geometry changes).
- **Mandatory hardware & accessibility gates:**
  - Reject CPU software renderers (`/swiftshader|llvmpipe|softpipe|software/i` via `WEBGL_debug_renderer_info`) and immediately call `WEBGL_lose_context?.loseContext()` on the probe canvas.
  - Gate heavy shaders off on touch-only mobile (`(any-pointer: coarse) and (hover: none)`), `prefers-reduced-motion: reduce`, or slow networks; render a crisp static art-directed fallback (`[data-canvas-unavailable="true"]`).
  - Cap mobile DPR at `1`, step desktop DPR in `[1, 2]` with reversal lock (`max 3`), and handle `webglcontextlost` (`e.preventDefault()`) + `webglcontextrestored`.
- **Forbidden perf bombs:** never animate `width`/`height`/`top`/`left`/`margin`/`padding`, never use `filter: blur(>=12px)` on animated elements, and never animate CSS custom properties (`--*`) inside `@keyframes` without `@property { inherits: false }`.
