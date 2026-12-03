## Awwwards SOTD/SOTM/SOTY & Creative-Studio Teardowns

Empirical design and engineering DNA extracted from live Awwwards Sites of the Year / Month and open-source award-winning studio architectures. Use these as concrete structural benchmarks — adapt principles, never copy brand IP.

### 1. Live Measured Awwwards SOTY / SOTM Benchmarks (`1440×900`, Dec 2026)

| Site (Awwwards Score) | Headline / Body Scale | Loaded Typefaces | Architecture & Craft Signature |
| --- | --- | --- | --- |
| **Lusion v3** (`8.26`) | `144px / 16px` (**9.0×**) | `Aeonik`, `IBMPlexMono`, `LusionMono` | Single-viewport WebGL showcase (`overflowX: 0`), extreme typographic contrast, custom mono telemetry accents, kinetic transitions. |
| **Lando Norris** (`8.12`) | `63px / 14px` (**4.46×**) | `Brier`, `Mona Sans Variable` | Lenis smooth scroll (`15.1` viewport scroll story, `overflowX: 0`), variable sans + expressive custom display, choreographed visual chapters. |
| **Noomo Agency** (`7.93`) | `120px / 16px` (**7.5×**) | `NeueRoman`, `NeueMachina` | Deep editorial scrollytelling (`26.9` viewports, `overflowX: 0`), editorial serif + geometric tech pairing, video + WebGL hero anchor. |
| **Pangram Pangram** (`7.91`) | `36px / 14px` (**2.57×**) | `Neue Montreal`, `neue-gstaad`, `altera-carve` | Pure typographic commerce (`0` WebGL canvases, `9.7` viewports, `overflowX: 0`) proving extreme layout & type craft wins without 3D. |
| **Opal Tadpole** (`7.73`) | Full-bleed poster | `Die Grotesk C` | Focused product launch (`4.1` viewports, `overflowX: 0`), single WebGL product focal piece surrounded by restrained editorial typography. |

**Cross-winner invariants observed across top sites:**
- **0 / 8** used lone `Inter`, `Roboto`, or unstyled `system-ui`; every winner pairs a distinct display family with a disciplined body/mono companion.
- **8 / 8** had `overflowX === 0` at `1440px`.
- **19 / 19** live SOTD sites keep the native OS cursor visible (at most adding a non-blocking follower).
- **16 / 19** stay subtly alive at rest via one concept-tied motion signal (ambient video, shader `uTime`, gentle ticker) while keeping copy dead-still for reading.
- **Every editorial/agency hero** establishes immediate focal dominance (`4.5×–9.0×` headline-to-body ratio or full-bleed art-directed media) rather than a centered SaaS pill + subhead + 3-card grid.

### 2. Open-Source Studio Engineering Patterns

#### Darkroom Engineering (`satus`, `sf-website`, `lenis`, `tempus`)
- **Single RAF scheduler (`Tempus`)**: buckets callbacks by FPS and sorts strictly by numeric `order` (`-1` Lenis → `1` WebGL → `6` marquee → `10` anime/GSAP → `1000` batched DOM mutations) using one reusable mutable state object (zero per-frame GC).
- **Artboard-locked Tailwind v4 token reset**: wipes all default Tailwind spacing/color/font/ease scales (`--spacing-*: initial`) and generates exact `375px` mobile / `1440px` desktop proportional grids (`columns(n)`), 19 Penner `cubic-bezier` tokens, `svh`/`dvh` viewport split, and `button { text-box-trim: both; text-box-edge: cap alphabetic }`.
- **LCP-safe reveal hook**: skips hiding above-the-fold text if hydration arrives late (`performance.now() > 2500`), injects `[data-reveal]` only on the client so SSR/no-JS stays readable, and caps stagger delays at `600ms`.
- **Hardware-gated sleep/wake WebGL**: probes `WEBGL_debug_renderer_info` to reject `swiftshader|llvmpipe`, immediately calls `loseContext()` on the probe, disables WebGL on touch-only/reduced-motion, renders only while `isAwake()` holds a lease, and stabilizes DPR via `AdaptiveDpr` (`[1, 2]`, max 3 reversals).

#### Basement Studio (`website-2k25`, `scrollytelling`, `shader-lab`)
- **Normalized `0–100` scrollytelling timelines**: one paused GSAP timeline per scroll root padded with a dynamic rest tween so every child animation declares exact percentage windows (`start: 15, end: 40`) independent of React mount order.
- **Persistent root `<Canvas>` + `tunnel-rat` portals**: keeps one WebGL context across route changes, runs `frameloop="demand"` paused off-screen via `ResizeObserver`-cached height, and caps mobile DPR at `1` (`< 1024px`).
- **Tactile CSS micro-craft**: `.actionable` links combine `color-mix(in srgb, currentColor ...)` with pixel-snapped `round(max(0.06em, 1px), 1px)` underlines and `cursor: alias` on external links; custom display scales (`f-h0: 6.125rem / 5.5rem`, `-0.04em`, `font-feature-settings: "ss01"`).

### 3. Production Pitfalls Found in Awwwards Clone Repos (Banned in Deepmodebot)

Audit of popular community Awwwards clones surfaced 6 recurring bugs that our gates now block:
1. **Anonymous `gsap.ticker.add(fn)` leak**: never removed on unmount (must store callback reference and call `gsap.ticker.remove(fn)`).
2. **`ScrollTrigger.killAll()` inside component cleanup**: wipes every sibling section's triggers (must use `gsap.context()` + `ctx.revert()`).
3. **`getBoundingClientRect()` + React `setState` inside `mousemove`**: causes 120 Hz React re-renders and layout thrashing (use `gsap.quickTo` and cached rects).
4. **Animating `width`/`height` on scroll scrub**: forces per-frame layout reflow (use `transform` or `clip-path`).
5. **CSS `scroll-behavior: smooth` paired with Lenis / `ScrollSmoother`**: causes fighting scroll physics and stutter.
6. **Zero `prefers-reduced-motion` path**: fails WCAG and Awwwards Developer Accessibility review (`reduced.hiddenText === 0`, `reduced.moving === false`).
