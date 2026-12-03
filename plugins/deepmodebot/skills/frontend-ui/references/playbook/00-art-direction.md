## 0. Art direction, archetypes, TASTE.md / DESIGN.md & visual craft

First-draft AI interfaces look weak for one structural reason: banning clichés without choosing a positive visual system collapses output into sterile grey boxes or purple-gradient SaaS templates. Finalize the user's preferred **Web (`1440×900`)** and **Mobile (`390×844`)** UI/UX design first, then lock **`TASTE.md`** + **`UX_RULES.md`** (via `scripts/taste_init.py` and `00a-taste-constitution.md`)—or commit `DESIGN.md`—before writing UI components.

### 0. Mandatory `TASTE.md` (or `DESIGN.md`) contract (lock before first page/style)

Before creating or rewriting a frontend entry page (non-trivial M/L UI work), finalize Web + Mobile preferences and lock `TASTE.md` (plus `UX_RULES.md` from `10-ux-rules.md`) in the project root with these 7 concrete decisions:
1. **Mode & Bar:** `Operate` (daily app/dashboard/agent UI) or `Persuade / Flagship` (landing, portfolio, brand/product launch — **Awwwards 8.0+ bar**).
2. **Point of View (1 sentence):** one concept rooted in the subject's world that cannot be transplanted onto another brand.
3. **Archetype & Palette Roles:** 4–6 named OKLCH roles (`--bg-canvas`, `--bg-surface`, `--bg-raised`, `--fg-primary`, `--fg-muted`, `--border-hairline`, `--accent`) plus luminance polarity (light/dark/alternating bands).
4. **Typography Pairing:** exact display + body + optional mono families (`.woff2` / variable fonts, never lone `Inter`/system), target `h1/body` ratio (`>= 1.5x` Operate, `>= 3.0x` Persuade), and display leading/tracking.
5. **Layout & Section Map:** 12-col desktop (`1440px`) + 4-col mobile (`390px`) band sequence using distinct section families (each family at most once per page) + mobile adaptation notes.
6. **Single Motion Verb & Signature Moment:** one physical motion verb + one standout interactive moment (and whether WebGL/Lenis/GSAP is actually earned).
7. **Explicit Banned-Slop List:** clichés forbidden on this build (plus any brief-justified waivers).

### 1. Positive aesthetic archetypes (pick one; adapt hue and type to the brief)

#### Operate archetypes (apps, consoles, dashboards, tools)

| Archetype | Best for | Surface & OKLCH recipe | Curated typography pairing | Geometry & finish |
| --- | --- | --- | --- | --- |
| **Precision Workbench** | Dev tools, consoles, dashboards, agent ops | Dark: canvas `L 0.14`, surface `0.18`, raised `0.22`, sunken `0.12` (chroma `0.008–0.014` at brand hue). Light: `0.975 / 0.995` | `Plus Jakarta Sans` or `Geist` + `JetBrains Mono` / `DM Mono` (`tabular-nums`) | `6–10 px` radius, hairline low-alpha borders, dark top rim `inset 0 1px 0 oklch(1 0 0 / 0.07)`, borderless strips |
| **Warm Editorial** | Docs, reading, knowledge tools | Deep pine/ink (`oklch(0.20 0.014 165)`) + warm stone (`oklch(0.92 0.010 92)`) + single botanical/ochre accent | `Newsreader` or `Gabarito` display (`-0.03em`) + `Figtree` / `Source Sans 3` + `DM Mono` | Subtle `4–6 px` radius, inverted contrast bands, asymmetric split grids, minimal shadow |
| **High-Density Swiss** | Fintech, telemetry, dense tables, admin | Paper `oklch(0.985 0.004 95)` or graphite `oklch(0.16 0.006 255)` + equal-L/C semantic accents | `IBM Plex Sans` + `IBM Plex Mono` (`tabular-nums`, tight leading) | `4–6 px` radius, horizontal `1 px` row rules instead of cards, oversized KPI numerals beside `12 px` labels |
| **Tactile Consumer** | Mobile-first apps, media, commerce, social | Warm off-white `0.98` or tinted obsidian (`L 0.12`) + expressive single brand hue | `DM Sans` or `Outfit` display (`-0.025em`) + clean sans body | Concentric `16–24 px` radii, full-bleed media (`<= 3` lines/card), `inset 0 1px 0` lip, thumb-zone CTAs |
| **Spatial Canvas** | Creative tools, multiplayer, AI canvas | Quiet neutral ground (`L 0.15` dark / `0.965` light, chroma `<= 0.006`) so user content owns color | `Geist` / `DM Sans` + `DM Mono` | Floating frosted bars (`backdrop-filter: blur(16px) saturate(1.6)`), origin-aware popovers, quiet chrome |

#### Persuade / Awwwards Flagship archetypes (landings, portfolios, brand launches)

| Archetype | Best for | Surface & scale recipe | Curated display + body pairing | Signature rhythm |
| --- | --- | --- | --- | --- |
| **Editorial Monograph** | Studios, architects, luxury, editorial brands | High-contrast paper/ink bands (`L 0.96` ↔ `L 0.13`), single sharp accent, `h1/body 4.5×–8×`, `line-height: 0.88` | `Syne` / `Bricolage Grotesque` / `Cormorant Garamond` + `Satoshi` / `Plus Jakarta Sans` + `JetBrains Mono` | Poster hero, index list with inline hover media, asymmetric `7fr / 5fr` case chapters, monumental footer finale |
| **Kinetic Swiss / Brutalist** | Tech launches, foundries, creative agencies | Strict 12-col architectural grid, crisp `1px` structural rules, stark monochrome + 1 industrial signal hue, `h1/body 4×–9×` | `Space Grotesk` / `Oswald` / `Archivo Black` (`-0.04em`) + `IBM Plex Sans` + `IBM Plex Mono` | Giant fluid `clamp()` statements, tabular index tables, pinned horizontal filmstrip (vertical stack on mobile) |
| **Atmospheric Showcase** | Hardware, games, music, 3D product launches | Deep tinted obsidian (`L 0.11–0.15`, never `#000`), sculptural lighting, full-bleed video or hardware-gated WebGL focal centerpiece | `Clash Display` / `Cabinet Grotesk` / `Unbounded` + `General Sans` / `DM Sans` | Continuous loader-to-hero entry, scroll-scrubbed focal reveal, quiet 2–4 item floating nav |
| **Interactive Narrative** | Scrollytelling, annual reports, data stories | Paced contrast chapters with sticky visual pane + scrolling narrative rail, single `0–100` normalized timeline | `Fraunces` (only if art-directed) or `Playfair Display` + `Source Sans 3` + `DM Mono` | Sticky split narrative, clip-path media unveils, scroll-linked milestones with graceful reduced-motion fallback |

### 2. Break the centered-card-grid default (10 section layout families)

Never repeat the same section layout twice on a page. Choose from 10 distinct compositions:
1. **Poster hero:** full-viewport (`100svh`) statement (`clamp(3rem, 1.4rem + 7vw, 10rem)`, `line-height: 0.88`, `text-wrap: balance`), one concrete value prop, one primary CTA, anchored by real product UI or art-directed media.
2. **Asymmetric split (`5fr / 7fr` or `4fr / 8fr`):** sticky narrow narrative/controls rail beside wide live artifact, case study, or showcase pane.
3. **Editorial index list:** full-width ruled rows (year/index, title, role, outcome) with hover media reveal (inline thumbnail on `390px` mobile).
4. **Borderless metric strip:** 3–5 KPIs separated by `1px` vertical hairlines and whitespace, never individual bordered tiles stacked over bordered cards.
5. **Master-detail workbench (Operate):** filterable list on left/top + inline live inspector on right (eliminates modal hopping).
6. **Gallery wall:** staggered asymmetric aspect ratios (`4:5`, `16:10`, `1:1`) aligned to 2–3 strong 12-col grid lines.
7. **Horizontal filmstrip / pan:** sticky desktop track translating horizontally; automatically collapses to vertical stack or native `scroll-snap` on `< 768px`.
8. **Sticky narrative:** pinned visual proof paired with short scrolling chapters (`45–65ch` measure).
9. **Typographic statement / manifesto:** oversized typographic interlude with generous vertical breathing room (`18–28` spacing units).
10. **Footer as finale:** deliberate closing composition with oversized brand wordmark or decisive primary action, not a cramped 5-column link dump.

### 3. Surface depth, lighting & border budget

- **Border budget (`<= 1` depth):** never nest a bordered card inside a bordered section inside a bordered panel. Separate groups with `24–64 px` spacing, alignment, or ground shifts (`2–4%` L).
- **Dark-mode lighting:** top edges catch subtle light (`box-shadow: inset 0 1px 0 oklch(1 0 0 / 0.07)`); recessed inputs/wells sit darker (`--bg-sunken`). Never use `#000000` / `bg-black` surfaces.
- **Light-mode elevation:** pair a `1 px` low-alpha border (`oklch(0 0 0 / 0.08)`) with soft 3-layer OKLCH ambient shadow (`0 1px 2px oklch(0 0 0 / 0.03), 0 4px 12px oklch(0 0 0 / 0.04)`), never harsh `rgba(0,0,0,0.15)` shadows.
- **Sticky chrome:** frosted translucent surface (`backdrop-filter: blur(14px) saturate(1.5)`), `<= 4` top-level nav items on Persuade sites.
- **Starter CSS kits:** for Operate surfaces, seed tokens from `assets/themes/{workbench,editorial,swiss,tactile,canvas}.css` + `assets/themes/layouts.css`; for Persuade/Flagship sites, start from `assets/themes/awwwards-monograph.css` or `assets/themes/awwwards-brutalist.css` and adapt hue/type/rhythm to `DESIGN.md`.

### 4. Mandatory 2-round enforced visual polish gate (never ship round 1)

1. **Static gate first:** run `dmb-gate ui <target> --fail-on-p1` (or `python -B scripts/ui_audit.py <target> --json`) — must exit `0` with zero P0/P1 AI-slop, a11y, or animation-perf violations.
2. **Deterministic browser & runtime gate:** run `python -B scripts/visual_gate.py <url-or-dir> --mode <operate|persuade> --out-dir .scratch/ui-gate` — verifies `1440×900`, `390×844`, and `prefers-reduced-motion`, checks loaded webfonts, `h1/body` ratio, live hover response, WCAG AA contrast, zero overflow, keyboard Tab focus, non-passive listeners, LoAF/CLS/LCP, and emits `contact-sheet.png` + content-hashed `.scratch/ui-gate/ui-gate-receipt.json`.
3. **Blind clean-context Awwwards Jury critique:** hand *only* `TASTE.md` (or `DESIGN.md`), `contact-sheet.png`, and `ui-gate-receipt.json` (never implementation rationale) to a fresh critic subagent scoring `02-review-rubric.md` and `10-ux-rules.md`. Fix all findings below `8.0/10` and re-run `visual_gate.py` to prove Round 2 delta.
