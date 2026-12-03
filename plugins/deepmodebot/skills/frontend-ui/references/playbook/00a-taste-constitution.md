## 0a. Per-Project `TASTE.md` Constitution (Locked After Web + Mobile Preference Pick)

Every frontend project gets its **own** `TASTE.md` + `UX_RULES.md` in the project root—never a hardcoded brand copied blindly from another product.

### 1. When & how `TASTE.md` is created (Mandatory Preference-Lock Flow)

Do **not** invent a generic theme silently and start dumping JSX/HTML. Follow this 3-step lock flow:

1. **Present concrete Web (`1440×900`) + Mobile (`390×844`) choices first:**
   - Run `python -B <frontend-ui skill>/scripts/taste_init.py --list-presets` to inspect the built-in curated presets, or propose 2–3 tailored directions:
     - **Web (`1440×900`) visual direction:** `hardware` (Opal Tadpole / Dieter Rams carbon + single gold/orange accent), `topo` (Lando Norris alabaster paper + olive band + acid lime accent), `swiss` (Pangram Pangram / Lusion warm bone + jet ink + electric cobalt), `monograph` (Awwwards editorial serif/grotesk high-contrast bands), `brutalist` (Igloo / KPR exposed 12-col CAD grid + vermilion), or `atmospheric` (Lusion / Prometheus deep obsidian + sculptural lighting).
     - **Mobile (`390×844`) UX & navigation pattern:** `bottom-tabs` (3–5 thumb-zone tabs + bottom sheet actions for daily apps/Operate), `sheet-drawer` (compact `<= 54px` header + full-height nav sheet + stacked editorial rhythm for Persuade/landings), or `thumb-rail` (sticky compact header + swipeable view pills + floating bottom thumb CTA for dense consoles/tools).
2. **Wait for the user to finalize their preferred Web AND Mobile UI/UX design:**
   - Record their chosen mode (`operate` or `persuade`), Web preset, Mobile pattern, single signature accent, and 1-sentence visual POV.
3. **Lock `TASTE.md` + `UX_RULES.md` and wire `AGENTS.md`:**
   - Run `python -B <frontend-ui skill>/scripts/taste_init.py --root . --project "<Name>" --mode <operate|persuade> --web-preset <preset> --mobile-pattern <pattern> --pov "<1-sentence POV>"` (copies `UX_RULES.md` automatically unless `--no-ux-rules` is passed).
   - Run `python -B <deepmodebot skill>/assets/agents-md/agents_md.py build .` so `AGENTS.md`, `CLAUDE.md`, and `.omp/RULES.md` immediately enforce the project's locked `TASTE.md` and `UX_RULES.md` across every future session and worker.

---

### 2. Vibe-Code Autopsy — Banned Immediately

| Vibe-Code Tell (BANNED) | Why It Looks Cheap | Replace With (REQUIRED) |
| --- | --- | --- |
| **Indigo-slate dark mode (`#131520` / `hue 258`)** | Every LLM defaults to blue-tinted dark grey. | True neutral carbon/obsidian (`#0B0B0D`, `#111112`), warm bone (`#F2F1ED`), or intentional brand-tinted OKLCH neutrals. |
| **Rainbow badge soup (5 competing colors)** | Red + amber + cyan + purple + green pills destroy focal hierarchy. | **95% monochrome + 1 surgical brand accent.** Status states use a crisp `6px` dot + monochrome text—never candy-filled pill boxes. |
| **Card-inside-a-card (`border-radius: 12px` everywhere)** | 40+ solid bordered rounded boxes turn a UI into a wireframe. | **Exposed `1px` architectural hairlines**, flat ruled rows, whitespace, and sharp `0–2px` (or machined `6px`) corners. Max `1` border depth per region. |
| **Timid type scale (`22px` H1 over `15px` body)** | Everything reads at the same volume; no focal point. | Extreme editorial scale (`>= 3.5×` Persuade, `clamp(3rem, 6.5vw, 7rem)`, `-0.04em`, `line-height: 0.92`) beside `11px` uppercase mono specs (`+0.12em`). |
| **Dead static pages + uniform fade-up spam** | Zero physical feel; feels like a static template. | Single master ticker (**Lenis + GSAP ScrollTrigger** or **Motion**), masked line-by-line reveals, scrubbed SVG blueprint draws, `expo.out` settle curves. |
| **Fake glow washes & neon gradients** | Instant "AI startup template" tell. | Matte architectural grounds, optical `1px` top-edge rims (`oklch(1 0 0 / 0.08)`), and real high-DPI product captures or live telemetry. |

---

### 3. Awwwards SOTY Reference Canon (Grammar to Steal, Never Content)

| SOTY Winner & Studio | Color Brand Grammar | Layout & Motion Mechanics | Best Fit |
| --- | --- | --- | --- |
| **Igloo Inc.** *(2024 SOTY · abeto)* | Cold industrial monochrome (`#B6BAC5`, `#383E4E`, `#0D0F13`) + pure white | Exposed CAD grid hairlines, monospace coordinates, hardware-gated pointer/scroll canvas, zero rounded cards | Architecture, topology, systems showcases |
| **Opal Tadpole** *(2024 SOTY · Claudio Guglieri)* | Matte carbon (`#0B0B0C`) + stark white + single **Safety Gold (`#FFDB01`)** | Dieter Rams hardware precision, scroll-scrubbed exploded SVG line draws, macro product close-ups | Hardware, developer consoles, product launches |
| **Lando Norris** *(2025 SOTY · OFF+BRAND.)* | Alabaster paper (`#F6F7F1`) + deep olive (`#282C20`) + single **Acid Lime (`#D2FF00`)** | Aggressive industrial grotesques, asymmetric editorial grids, ScrollTrigger telemetry locked to velocity | Scoreboards, telemetry, kinetic launches |
| **KPR** *(2022 SOTY · Resn)* | High-contrast jet black + bone white + single **Signal Vermilion (`#FF3B1F`)** | Cybernetic Swiss dossier, sharp `0–2px` corners, micro-grid index numbers (`01 / 06`), bracketed metadata | Dossiers, security/audit reports, editorial apps |
| **Lusion v3** *(2023 SOTY · Lusion)* | Off-white (`#F0F1F5`) / obsidian (`#090A0D`) + single **Electric Cobalt (`#1A2FFB`)** | Object-carried page transitions, kinetic masked line reveals, responsive shader canvas | Interactive demos, agency/flagship portfolios |
| **Pangram Pangram** *(2021 SOTY · Locomotive)* | Warm bone paper (`#F3F2EE`) + carbon ink (`#0E0E0F`) | Zero decorative borders; type scale, weight, and spacing carry 100% of hierarchy; interactive specimen sliders | Docs, living wikis, editorial benchmarks |
| **Prometheus Fuels** *(2021 SOTY · Active Theory)* | Deep scientific obsidian + atmospheric single-source light | Deliberate slow scroll pacing, scientific instrumentation telemetry, calm authority | Executive explainers, deep-tech storytelling |

---

### 4. Motion, Scroll & Component Primitives (Copy-Ready Single-Clock Stack)

- **Scroll & choreography:** `darkroomengineering/lenis` + `greensock/GSAP` (`ScrollTrigger`), `motiondivision/motion` (`visualDuration`, `bounce: 0`), `radix-ui/primitives`, `emilkowalski/sonner`, `emilkowalski/vaul`.
- **Single master ticker (never run competing `requestAnimationFrame` loops):**

```ts
import Lenis from "lenis";
import gsap from "gsap";
import { ScrollTrigger } from "gsap/ScrollTrigger";

gsap.registerPlugin(ScrollTrigger);

export function initMasterMotion() {
  if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) return () => {};
  const lenis = new Lenis({ lerp: 0.09, smoothWheel: true, syncTouch: false });
  lenis.on("scroll", ScrollTrigger.update);
  const tick = (time: number) => lenis.raf(time * 1000);
  gsap.ticker.add(tick);
  gsap.ticker.lagSmoothing(0);
  return () => {
    gsap.ticker.remove(tick);
    lenis.destroy();
  };
}
```

- **Five signature motion patterns (skip generic fade-up spam):**
  1. **Masked line-by-line reveal:** Wrap headline lines in `overflow: hidden`; slide inner spans from `translateY(110%)` to `0%` with `cubic-bezier(0.16, 1, 0.3, 1)`, staggered `70ms`, then dead still.
  2. **Scrubbed SVG blueprint draw:** Tie `stroke-dashoffset` directly to `ScrollTrigger` (`scrub: 0.6`) or step transitions—never static dashed boxes.
  3. **Exposed index coordinates + hairline wipe:** Lead each section with an index bar (`01 // ARCHITECTURE`) over a `1px` rule drawing `scaleX(0 -> 1)` from `transform-origin: left`.
  4. **Zero-overshoot Operate UI springs:** Drawers, inspectors, and tab indicators animate `transform`/`opacity` only (`120–240ms`, exits ~20% faster than enters, `bounce: 0`, never `transition: all`).
  5. **High-DPI camera zoom on live proof:** Crop focal product captures `1.4×–1.7×` from 2× renders so telemetry stays readable on `390px` phones.

---

### 5. Non-Vibe-Coded Data Visualization Constitution

Synthesized from **Financial Times Visual Vocabulary**, **Edward Tufte**, **NYT Graphics**, and **The Pudding**:

1. **Orthogonal schematics & matrices beat spider-web hairballs (FT):** For `<= 25` nodes, draw a Manhattan-routed orthogonal SVG swimlane schematic with zero crossing text. For many entities × many events, use a crisp Coverage/Adjacency Matrix.
2. **Dim the healthy, spotlight the signal (NYT Graphics):** Default non-selected marks to quiet monochrome (`opacity: 0.22–0.35`). On hover/selection, illuminate only the focal node and its exact upstream/downstream path.
3. **Maximize data-ink & direct labeling (Edward Tufte):** Kill legends, vertical gridlines, drop shadows, 3D tilts, and neon gradients. Print direct `tabular-nums` values beside marks; use log-scale Cleveland dot plots for skewed latencies and inline horizon micro-bars inside tables.
4. **Temporal scrubbing & progressive disclosure (The Pudding):** Open with one focal hook and provide a clickable step rail or time scrubber so chronological flows unfold interactively.
5. **Recommended open-source viz stack:** `d3/d3` or `airbnb/visx` (bespoke editorial/Manhattan SVGs), `observablehq/plot` (statistical dot plots/matrices/small multiples), `jacomyal/sigma.js` (10k+ WebGL graphs), `apache/echarts` (high-throughput streaming canvas stripped of corporate defaults).

---

### 6. Hard Pre-Ship Taste Gate (6 Mandatory Checks)

1. **Color discipline:** Count saturated hues on screen. If more than **1 brand accent** (+ quiet semantic status dots) dominates, strip back to monochrome.
2. **Border budget (`depth <= 1`):** Zero nested bordered cards. Replace card grids with `1px` hairline tables, asymmetric `4fr / 8fr` splits, or unified metric strips.
3. **Typography contrast:** Hero display `>= 3.5×` body on Persuade (`>= 1.5×` Operate); every numeral/timestamp/table column uses `font-variant-numeric: tabular-nums`.
4. **Zero AI cliché copy or icons:** Kill generic buzzwords, emoji badges, and decorative Sparkle/Shield icons. Name real objects, real metrics, and result-naming CTAs.
5. **Web (`1440×900`) + Mobile (`390×844`) + A11y safety:** WCAG AA contrast, `:focus-visible`, `>= 44×44px` coarse touch targets, `100dvh` + `env(safe-area-inset-*)`, zero horizontal overflow, full `prefers-reduced-motion` support.
6. **Fail-closed static + visual verification:** Pass `dmb-gate ui --fail-on-p1` (`0 P0/P1`), run `scripts/visual_gate.py` (`contact-sheet.png` + fresh content-hashed `.scratch/ui-gate/ui-gate-receipt.json`), and complete a blind Round 2 critique before shipping.
