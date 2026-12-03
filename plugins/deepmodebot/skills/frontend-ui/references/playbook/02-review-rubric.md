## 2. Review rubric, Awwwards Jury scoring & fail-closed visual gates

Every frontend review runs **two fail-closed mechanical gates** (`ui_audit.py`/`dmb-gate ui` + `visual_gate.py`) first, then a **clean-context blind critic** scoring real `1440×900` and `390×844` screenshots (and recorded continuous video for flows/motion).

### 1. Mechanical static & runtime gates (automatic FAIL if violated)

Run both commands and require raw exit code `0`:
- Static gate: `dmb-gate ui <target> --fail-on-p1` (or `python -B scripts/ui_audit.py <target> --json`)
- Live browser gate: `python -B scripts/visual_gate.py <url-or-dir> --mode <operate|persuade> --out-dir .scratch/ui-gate`

| Gate Check | Fail-Closed Pass Bar |
| --- | --- |
| Art-direction contract | `DESIGN.md` exists before writing non-trivial frontend pages/styles (concept, palette roles, font pairing, layout map, motion verb, banned slop) |
| Static AI-slop & perf gate | `0` P0/P1 findings in `ui_audit.py` / `dmb-gate ui` (no `transition: all`, no layout transitions, no `#000`/`bg-black`, no `cursor: none`, no `bg-clip-text` purple-gradient slop, no AI buzzword copy, no `<div onClick>` without keyboard role, no `filter: blur(>=12px)`, no `@keyframes` CSS-var bombs, no non-passive scroll listeners, no `ScrollTrigger.killAll()`) |
| Responsive overflow | `scrollWidth <= innerWidth + 1` at both `1440×900` and `390×844` (excluding intentional horizontal scrollers) |
| Contrast & keyboard focus | `lowContrastSamples: []` (WCAG AA `>= 4.5:1` body, `>= 3.0:1` large), visible `:focus-visible` style on Tab stops, `0` unlabeled buttons/links, `0` broken images |
| Typography & webfonts | Intended webfonts confirmed in `loadedWebfonts` (never silent system-font fallback), `h1/body >= 1.5×` (Operate) or `>= 3.0×` (Persuade), `tabular-nums` on numeric tables/metrics |
| Reduced motion & runtime perf | `prefers-reduced-motion` leaves `0` hidden readable text elements (`hiddenText === 0`), `0` non-passive runtime scroll listeners, `CLS < 0.05`, zero console/page errors |
| Border & token discipline | `maxNestedBorderDepth <= 1`, `transitionAllCount === 0`, bounded palette/font sprawl (`<= 4` font families) |
| Collective E2E video (flows) | Multi-step or scroll-choreographed experiences recorded continuously and passing `rehearsal_gate.py verdict --strict` |

### 2. Awwwards 4-Pillar Jury Rubric (Clean-Context Visual Critique)

Hand a fresh-context critic **only** `DESIGN.md`, `1440×900` (top + mid-scroll) and `390×844` screenshots, and `ui-gate-receipt.json` (never builder code or excuses).

- **Scoring formula:** `Total = 0.40 * Design + 0.30 * Usability + 0.20 * Creativity + 0.10 * Content`
- **Calibration:** Start every category at **6.0 / 10**. Add points *only* with cited visual/receipt evidence; subtract for every flaw. Honorable Mention `>= 6.5`, SOTD average `7.2–7.6`; **deepmodebot Persuade ship bar is `>= 8.0 / 10`** (and `>= 7.5` in every individual category). Operate views must pass every high-weight Operate criterion with `0` P0/P1 findings.

| Pillar (Weight) | Earns 8.0–9.5 | Instant Fail / Caps below 6.5 |
| --- | --- | --- |
| **Design (40%)** | Poster-worthy static frame on any scroll stop; dramatic intentional type scale (`3×–9×` Persuade); disciplined 12-col alignment; cohesive OKLCH surface depth; crisp optical spacing & negative space | Generic SaaS template layout, lone `Inter`/system font, border soup, purple/indigo glow blobs, floating boxed screenshots, near-tangents (`1–3px`), repetitive card grids |
| **Usability (30%)** | Instant `< 3s` orientation; clear primary focal point on squint test; genuinely composed `390px` mobile layout; effortless keyboard & reduced-motion paths; native cursor preserved | Ambiguous hierarchy, squished desktop-on-mobile layout, clipped above-the-fold hero, `44px` mobile touch target misses, broken scroll/sticky, console errors |
| **Creativity (20%)** | Distinct point of view rooted in the subject; one memorable signature interaction/motion verb executed with restraint; continuous state transitions | Interchangeable generic brand feel; bolt-on fade-up on every section; gratuitous effects piling up without control; copycat AI template structure |
| **Content (10%)** | Specific domain copy, concrete proof, real data/imagery, honest case details, crisp microcopy | Buzzword filler (`elevate`, `seamless`, `revolutionize`), fake testimonials/metrics (`99.99%`, `10,000+`), Latin placeholder text, repeated sentences, em-dash overuse |

### 3. Six Developer Review Areas (Required on Persuade & Production Ships)

1. **Semantics / SEO:** `<html lang>`, exact 1 `<h1>`, monotonic heading levels, `<main>` landmark, unique `<title>` (`<= 70` chars) & `<meta name="description">`, OG tags, real 404.
2. **Animations / Transitions:** single-RAF order (Lenis + GSAP/WebGL), continuous state transitions, responsive hover micro-verbs on primary controls, `60 fps` scroll.
3. **Accessibility:** WCAG AA contrast, visible `:focus-visible`, keyboard-reachable interactive controls (zero clickable `<div>` without role/tabIndex), `reduced-motion` visible & still.
4. **Web Performance (WPO):** mobile LCP `< 2.5s`, CLS `< 0.05`, gzipped JS `< 300 KB`, `.woff2` variable fonts (`<= 4` files), hardware-gated WebGL (`SwiftShader`/mobile safe).
5. **Responsive:** composed across `390`, `768`, `1024`, `1440`, `1920` px with `100svh`/`100dvh` and `0` horizontal overflow.
6. **Markup & Craft:** valid `<img alt>`, clean ARIA names, zero dead `#` links or actionless forms, zero `ScrollTrigger.killAll()` or leaked listeners.

Report findings by severity (`P0` blocks task/a11y, `P1` broken hierarchy/slop/missing state/perf bomb, `P2` friction, `P3` polish). Lead with user impact, exact screenshot/DOM receipt, and concrete fix.
