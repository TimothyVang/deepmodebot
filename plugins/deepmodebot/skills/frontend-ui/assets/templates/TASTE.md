# TASTE.md — Project Frontend Design, Motion & Mobile/Web Constitution

> **Purpose:** Lock this project's approved **Web (`1440×900`)** and **Mobile (`390×844`)** UI/UX direction after the user finalizes their design preferences. Every page, component, and PR must obey this file alongside [UX_RULES.md](UX_RULES.md) (150 binary pass/fail UX rules) before shipping.
>
> **How to generate:** Run `python -B <frontend-ui skill>/scripts/taste_init.py --root . --project "<Name>" --mode <operate|persuade> --web-preset <hardware|topo|swiss|monograph|brutalist|atmospheric> --mobile-pattern <bottom-tabs|sheet-drawer|thumb-rail> --pov "<1-sentence POV>"` once the user selects their Web + Mobile preferences.

---

## 0. Locked Project Preferences (User-Approved)

- **Project:** `<project-name>`
- **Surface Mode:** `Operate` (or `Persuade / Flagship` — Awwwards 8.0+ bar)
- **Point of View (1 sentence):** `<one-sentence-pov>`
- **Locked Web Direction (`1440×900`):** `<web-preset>` (Awwwards SOTY grammar + OKLCH tokens below)
- **Locked Mobile Direction (`390×844`):** `<mobile-pattern>` (navigation, thumb-zone CTA, safe-area & collapse rules below)
- **Approved On:** `<YYYY-MM-DD>`

---

## 1. Vibe-Code Autopsy — Banned Immediately

| Vibe-Code Tell (BANNED) | Replace With (REQUIRED) |
| --- | --- |
| Indigo-slate dark mode (`#131520` / `hue 258`) | True neutral carbon/obsidian, warm bone, or intentional brand-tinted OKLCH neutrals |
| Rainbow badge soup (5 competing colors) | **95% monochrome + 1 surgical brand accent** + quiet `6px` semantic dots |
| Card-inside-a-card (`border-radius: 12px` everywhere) | Exposed `1px` hairlines, flat ruled rows, whitespace, border depth `<= 1` |
| Timid type scale (`22px` H1 over `15px` body) | `>= 3.5×` Persuade (`>= 1.5×` Operate) scale + `11px` uppercase mono specs (`tabular-nums`) |
| Dead static pages / uniform fade-up spam | Single master clock (`Lenis + GSAP` or `Motion`), masked reveals, `expo.out` settle curves |
| Fake glow washes & neon gradients | Matte architectural grounds, optical `1px` top-edge rims, real high-DPI captures |

---

## 2. Locked Web Design System (`1440×900`)

- **Reference Canon:** Opal Tadpole / Lando Norris / Igloo Inc. / KPR / Lusion v3 / Pangram Pangram / Prometheus Fuels (steal grid grammar, contrast ratio, and motion physics—never copy content).
- **Color Ratio:** `95%` monochrome neutral ground/ink + `1` surgical signature accent.
- **Typography:** Curated loaded display + body + `tabular-nums` mono (never lone `Inter` or unstyled system defaults).
- **Grid & Rhythm:** 12-column desktop alignment, `<= 1` border depth per region, zero repeated section layout families on a page.

```css
:root {
  --bg-ground:   oklch(0.145 0.004 260);
  --bg-surface:  oklch(0.185 0.005 260);
  --bg-recessed: oklch(0.115 0.004 260);
  --hairline:    oklch(1 0 0 / 0.10);
  --rim-top:     inset 0 1px 0 oklch(1 0 0 / 0.07);
  --ink-1:       oklch(0.975 0.003 95);
  --ink-2:       oklch(0.72 0.008 260);
  --ink-3:       oklch(0.52 0.008 260);
  --accent:      #ffdb01;
  --accent-ink:  #0d0d0f;
  --radius:      6px;
}
```

---

## 3. Locked Mobile Design System (`390×844`)

- **Viewport & Safe Areas:** Use `100dvh`/`100svh`, `overflow-x: clip`, and `env(safe-area-inset-top)` / `env(safe-area-inset-bottom)` on all sticky headers, bottom tabs, and sheets.
- **Navigation Pattern:** Choose one locked pattern (`bottom-tabs` 3–5 thumb tabs, `sheet-drawer` compact `<= 54px` header + drawer, or `thumb-rail` sticky header + swipeable pills + thumb CTA).
- **Thumb-Zone Ergonomics:** Primary CTA reachable in the lower thumb zone or sticky bottom action bar; all coarse-pointer hit targets `>= 44×44px` (`@media (pointer: coarse)`).
- **Touch Parity:** Every desktop hover reveal has an explicit visible or tap equivalent on mobile; zero hover-only critical state.
- **Dense Content Collapse:** Wide tables pin the primary column in `overflow-x: auto` or collapse to stacked key-value rows; horizontal filmstrips collapse to vertical stack or native `scroll-snap`; heavy WebGL downgrades to static/2D fallback with mobile DPR capped at `1`.

---

## 4. Motion Choreography & Single-Clock Physics

- **Operate UI:** `120–240ms`, `cubic-bezier(0.16, 1, 0.3, 1)`, exits ~20% faster than enters, `bounce: 0`, zero animation on `⌘K`/`Esc`/100+/day actions.
- **Persuade / Flagship:** Single ordered RAF clock (`Lenis autoRaf: false` inside `gsap.ticker` with `lagSmoothing(0)`), masked line-by-line headline reveals, scroll-scrubbed SVG blueprint draws, exposed index bars with `1px` hairline wipes.
- **Safety:** Animate `transform` and `opacity` only (never `transition: all`); full `@media (prefers-reduced-motion: reduce)` support leaving `0` hidden text.

---

## 5. Non-Vibe-Coded Data Visualization Constitution

1. **Orthogonal Schematics & Matrices (FT Visual Vocabulary):** Use Manhattan-routed orthogonal SVG swimlanes for `<= 25` entities and Coverage/Adjacency Matrices for many × many comparisons—never spider-web hairballs.
2. **Dim Healthy, Spotlight Signal (NYT Graphics):** Default context marks to quiet monochrome (`opacity: 0.22–0.35`); illuminate only the focal node and its active path.
3. **Maximize Data-Ink & Direct Labeling (Edward Tufte):** Kill legends, vertical gridlines, drop shadows, 3D tilts, and neon gradients; label values directly in `tabular-nums`; use log-scale Cleveland dot plots for skewed distributions and inline micro-bars in tables.
4. **Temporal Scrubbing (The Pudding):** Provide clickable step rails or time scrubbers for chronological flows.
5. **Preferred Open-Source Stack:** `d3/d3` or `airbnb/visx`, `observablehq/plot`, `jacomyal/sigma.js` (10k+ WebGL), `apache/echarts` (stripped monochrome canvas).

---

## 6. Hard Pre-Ship Taste Gate (Mandatory Before Saying "Done")

1. **Color Discipline:** `<= 1` brand accent (+ quiet semantic dots); 95% neutral ground/ink.
2. **Border Budget:** Zero nested bordered cards (`depth <= 1`).
3. **Typography Contrast:** Hero `>= 3.5×` body on Persuade (`>= 1.5×` Operate); `tabular-nums` on every metric/table column.
4. **Zero AI Cliché Copy or Icons:** Specific domain nouns, result-naming CTAs, zero buzzwords or decorative Sparkle/Shield icons.
5. **UX & Accessibility Floor:** All 150 rules in [UX_RULES.md](UX_RULES.md), WCAG AA contrast, `:focus-visible`, `>= 44px` mobile touch targets, `0` overflow at `1440×900` and `390×844`, `prefers-reduced-motion` safe.
6. **Fail-Closed Verification:** Pass `dmb-gate ui --fail-on-p1` (`0 P0/P1`), run `visual_gate.py` (`contact-sheet.png` + fresh content-hashed `.scratch/ui-gate/ui-gate-receipt.json`), and complete a blind Round 2 critique before shipping.
