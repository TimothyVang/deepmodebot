#!/usr/bin/env python3
"""Lock a project's TASTE.md and UX_RULES.md after Web + Mobile UI/UX selection.

Usage:
    python -B taste_init.py --list-presets [--json]
    python -B taste_init.py --root . --project "My App" --mode operate \
        --web-preset hardware --mobile-pattern bottom-tabs \
        --pov "Precision machined workbench with hairline hierarchy."
    python -B taste_init.py check --root .
"""
import argparse
import datetime
import json
import re
import sys
from pathlib import Path

sys.dont_write_bytecode = True

SKILL_DIR = Path(__file__).resolve().parent.parent
TEMPLATES_DIR = SKILL_DIR / "assets" / "templates"

WEB_PRESETS = {
    "hardware": {
        "title": "OPAL HARDWARE (Opal Tadpole x Dieter Rams)",
        "canon": "Opal Tadpole (2024 Awwwards SOTY, Claudio Guglieri)",
        "default_mode": "operate",
        "vibe": "Anodized machined instrument: matte carbon surfaces, stark white numerals, one surgical Safety Gold or Signal Orange accent, flat hairline tables.",
        "fonts": "UI: `Geist` or `IBM Plex Sans` | Telemetry/Mono: `IBM Plex Mono` / `JetBrains Mono` (`tabular-nums`)",
        "default_accent": "#ffdb01",
        "accent_ink": "#0d0d0f",
        "css": """\
:root {
  --bg-ground:   #0d0d0f;
  --bg-surface:  #141417;
  --bg-recessed: #09090b;
  --hairline:    rgba(255, 255, 255, 0.09);
  --rim-top:     inset 0 1px 0 rgba(255, 255, 255, 0.06);
  --ink-1:       #ffffff;
  --ink-2:       #a1a1aa;
  --ink-3:       #63636e;
  --accent:      __ACCENT__;
  --accent-ink:  #0d0d0f;
  --signal-red:  #f04438;
  --signal-ok:   #12b76a;
  --radius:      6px;
}""",
    },
    "topo": {
        "title": "LANDO TOPO (Alabaster Paper x Deep Olive x Acid Lime)",
        "canon": "Lando Norris (2025 Awwwards SOTY, OFF+BRAND.)",
        "default_mode": "persuade",
        "vibe": "Warm alabaster paper canvas alternating with deep olive-moss contrast bands, heavy tight-tracked industrial grotesk, one surgical Acid Lime accent.",
        "fonts": "Display: `Schibsted Grotesk` (700-800, -0.045em) + `Source Serif 4` italic accents | Mono: `JetBrains Mono` (`tabular-nums`)",
        "default_accent": "#d2ff00",
        "accent_ink": "#171913",
        "css": """\
:root {
  --paper:       #f6f7f1;
  --paper-alt:   #edeede;
  --band-dark:   #282c20;
  --band-deep:   #1c1f16;
  --bone:        #f4f4ed;
  --band-muted:  #b4b8a5;
  --ink:         #171913;
  --ink-muted:   #5a5f50;
  --hairline:    rgba(23, 25, 19, 0.16);
  --band-line:   rgba(244, 244, 237, 0.16);
  --accent:      __ACCENT__;
  --accent-ink:  #171913;
  --signal-red:  #d93025;
  --radius:      8px;
}""",
    },
    "swiss": {
        "title": "SWISS DOSSIER (Pangram Pangram x Lusion Light)",
        "canon": "Pangram Pangram (2021 SOTY, Locomotive) & Lusion v3 (2023 SOTY)",
        "default_mode": "operate",
        "vibe": "Museum-grade editorial print on screen: warm archival bone paper, carbon ink, one Electric Cobalt accent, zero decorative cards—pure typography and 1px rules.",
        "fonts": "Display/UI: `Plus Jakarta Sans` or `IBM Plex Sans` | Mono: `IBM Plex Mono` (`tabular-nums`)",
        "default_accent": "#1a2ffb",
        "accent_ink": "#ffffff",
        "css": """\
:root {
  --bg-ground:   #f2f1ed;
  --bg-surface:  #faf9f6;
  --bg-recessed: #e7e5df;
  --hairline:    rgba(13, 13, 14, 0.12);
  --ink-1:       #0d0d0e;
  --ink-2:       #4b4c52;
  --ink-3:       #7c7d85;
  --accent:      __ACCENT__;
  --accent-ink:  #ffffff;
  --signal-red:  #d92d20;
  --signal-ok:   #067647;
  --radius:      2px;
}""",
    },
    "monograph": {
        "title": "EDITORIAL MONOGRAPH (High-Contrast Paper & Ink Bands)",
        "canon": "Pangram Pangram & Awwwards Flagship Monograph Canon",
        "default_mode": "persuade",
        "vibe": "Alternating archival bone and deep ink editorial bands, poster-scale display typography (4.5x-8x), hairline index lists with hover previews, monumental finale footer.",
        "fonts": "Display: `Syne` or `Cormorant Garamond` | Body: `Plus Jakarta Sans` | Mono: `JetBrains Mono` (`tabular-nums`)",
        "default_accent": "#c84b28",
        "accent_ink": "#faf8f4",
        "css": """\
:root {
  --bg-ground:   oklch(0.962 0.008 85);
  --bg-surface:  oklch(0.985 0.005 85);
  --bg-invert:   oklch(0.145 0.008 75);
  --hairline:    oklch(0.18 0.01 75 / 0.14);
  --ink-1:       oklch(0.15 0.01 75);
  --ink-2:       oklch(0.42 0.012 75);
  --accent:      __ACCENT__;
  --accent-ink:  #faf8f4;
  --radius:      2px;
}""",
    },
    "brutalist": {
        "title": "KINETIC CAD BRUTALIST (Igloo Inc. x KPR)",
        "canon": "Igloo Inc. (2024 SOTY, abeto) & KPR (2022 SOTY, Resn)",
        "default_mode": "persuade",
        "vibe": "Exposed 12-column architectural CAD grid, cold industrial monochrome, sharp 0-2px corners, bracketed index metadata (01 / 06), one Signal Vermilion accent.",
        "fonts": "Display: `Space Grotesk` or `Archivo Black` (-0.04em) | UI: `IBM Plex Sans` | Mono: `IBM Plex Mono` (`tabular-nums`)",
        "default_accent": "#ff3b1f",
        "accent_ink": "#ffffff",
        "css": """\
:root {
  --bg-ground:   #0d0f13;
  --bg-surface:  #14171e;
  --bg-paper:    #b6bac5;
  --hairline:    rgba(255, 255, 255, 0.14);
  --ink-1:       #f5f6f8;
  --ink-2:       #9aa1b0;
  --accent:      __ACCENT__;
  --accent-ink:  #ffffff;
  --radius:      0px;
}""",
    },
    "atmospheric": {
        "title": "ATMOSPHERIC SHOWCASE (Lusion v3 x Prometheus Fuels)",
        "canon": "Lusion v3 (2023 SOTY) & Prometheus Fuels (2021 SOTY, Active Theory)",
        "default_mode": "persuade",
        "vibe": "Deep tinted obsidian (never raw #000), sculptural single-source lighting, hardware-gated interactive centerpiece, quiet 2-4 item floating navigation.",
        "fonts": "Display: `Clash Display` or `Cabinet Grotesk` | Body: `DM Sans` | Mono: `DM Mono` (`tabular-nums`)",
        "default_accent": "#1a2ffb",
        "accent_ink": "#ffffff",
        "css": """\
:root {
  --bg-ground:   oklch(0.125 0.008 265);
  --bg-surface:  oklch(0.165 0.010 265);
  --hairline:    oklch(1 0 0 / 0.09);
  --rim-top:     inset 0 1px 0 oklch(1 0 0 / 0.08);
  --ink-1:       oklch(0.97 0.004 265);
  --ink-2:       oklch(0.70 0.012 265);
  --accent:      __ACCENT__;
  --accent-ink:  #ffffff;
  --radius:      6px;
}""",
    },
}

MOBILE_PATTERNS = {
    "bottom-tabs": {
        "title": "Bottom Tab Bar + Thumb-Zone Sheets (Daily Apps / Operate)",
        "nav": "Fixed bottom tab bar (`3-5` primary destinations, `>= 44x44px` tap targets, `padding-bottom: env(safe-area-inset-bottom)`) + compact `<= 52px` top context bar.",
        "cta": "Primary CTA anchored in lower thumb zone or bottom sheet footer (`Cancel` left, `Verb + Noun` confirm right).",
        "collapse": "Master-detail collapses into crisp list -> pushed detail view with persistent back button; wide tables pin primary identifier column or stack into key-value rows.",
        "motion": "Native-feel bottom sheets (`Vaul` / critically damped `bounce: 0`), zero hover-only controls, `100dvh` viewport framing.",
    },
    "sheet-drawer": {
        "title": "Compact Header + Full-Height Nav Sheet (Editorial / Persuade)",
        "nav": "Single compact `<= 54px` top header (wordmark + 1 primary CTA or menu trigger) opening a full-height accessible focus-trapped nav sheet.",
        "cta": "Hero primary CTA sits comfortably above the fold on `390x844` (`100svh`); secondary sticky CTA bar appears only where it adds clarity without obscuring content.",
        "collapse": "Multi-column editorial splits and horizontal filmstrips collapse to vertical rhythm or native `scroll-snap`; heavy WebGL downgrades to static/2D art with DPR capped at `1`.",
        "motion": "Scroll-triggered masked reveals with full `prefers-reduced-motion` fallback (`0` hidden text) and touch-friendly tap targets (`>= 44x44px`).",
    },
    "thumb-rail": {
        "title": "Compact Header + Scrollable View Pills + Sticky Bottom Action Bar (Dense Consoles)",
        "nav": "Compact `<= 52px` top bar with `⌘K`/Search button + horizontally scrollable view switcher pills (`overflow-x: auto`, snap-aligned) + slide-over filter sheet.",
        "cta": "Single contextual primary CTA pinned in a clean bottom thumb bar (`env(safe-area-inset-bottom)`) whenever an object or unsaved edit is active.",
        "collapse": "Dense telemetry tables keep the identifier column sticky on horizontal scroll with inline Tufte sparkbars; charts collapse into scrollable containers or stacked KPI readouts.",
        "motion": "Fast `120-220ms` `transform`/`opacity` drawer transitions, zero animation on repeated toggles, `44x44px` minimum tap zones.",
    },
}

UNFILLED_RE = re.compile(r"<(?:project-name|one-sentence-pov|web-preset|mobile-pattern|YYYY-MM-DD)>")


def render_taste_md(project, mode, web_key, mobile_key, pov, accent=None, approved_on=None):
    web = WEB_PRESETS[web_key]
    mob = MOBILE_PATTERNS[mobile_key]
    chosen_accent = accent or web["default_accent"]
    date_str = approved_on or datetime.date.today().isoformat()
    mode_label = "Persuade / Flagship (Awwwards 8.0+ bar)" if mode == "persuade" else "Operate (Daily App / Console)"
    css_block = web["css"].replace("__ACCENT__", chosen_accent)
    scale_rule = "`>= 3.5x` hero-to-body ratio" if mode == "persuade" else "`>= 1.5x` heading-to-body hierarchy"

    return f"""# TASTE.md — {project} Frontend Design, Motion & Mobile/Web Constitution

> **Purpose:** Locked visual, motion, and UX constitution for **{project}**, generated after finalizing the user's preferred **Web (`1440×900`)** and **Mobile (`390×844`)** UI/UX direction. Every page, component, and PR must obey this file alongside [UX_RULES.md](UX_RULES.md) (150 binary pass/fail UX rules) before shipping.

---

## 0. Locked Project Preferences (User-Approved)

- **Project:** `{project}`
- **Surface Mode:** `{mode_label}`
- **Point of View (1 sentence):** {pov}
- **Locked Web Direction (`1440×900`):** `{web_key}` — **{web["title"]}**
- **Locked Mobile Direction (`390×844`):** `{mobile_key}` — **{mob["title"]}**
- **Signature Accent:** `{chosen_accent}` (95% monochrome neutral ground/ink + 1 surgical accent)
- **Approved On:** `{date_str}`

---

## 1. Vibe-Code Autopsy — Banned Immediately

| Vibe-Code Tell (BANNED) | Replace With (REQUIRED) |
| --- | --- |
| Indigo-slate dark mode (`#131520` / `hue 258`) | Locked neutral surfaces from Section 2 |
| Rainbow badge soup (5 competing colors) | **95% monochrome + 1 surgical accent (`{chosen_accent}`)** + quiet `6px` status dots |
| Card-inside-a-card (`border-radius: 12px` everywhere) | Exposed `1px` hairlines, flat ruled rows, whitespace, border depth `<= 1` |
| Timid type scale (`22px` H1 over `15px` body) | {scale_rule} + `11px` uppercase mono specs (`tabular-nums`) |
| Dead static pages / uniform fade-up spam | Single master clock (`Lenis + GSAP` or `Motion`), masked reveals, `expo.out` settle curves |
| Fake glow washes & neon gradients | Matte architectural grounds, optical `1px` top-edge rims, real high-DPI captures |

---

## 2. Locked Web Design System (`1440×900`)

- **Awwwards Reference Canon:** {web["canon"]} (steal structural grammar, contrast ratio, and motion physics—never copy content).
- **Visual Character:** {web["vibe"]}
- **Typography:** {web["fonts"]}
- **Grid & Border Discipline:** 12-column desktop alignment, max `1` border depth per region, zero repeated section layout families on a page.

```css
{css_block}
```

---

## 3. Locked Mobile Design System (`390×844`)

- **Pattern:** **{mob["title"]}**
- **Navigation:** {mob["nav"]}
- **Thumb-Zone Primary CTA:** {mob["cta"]}
- **Responsive Collapse:** {mob["collapse"]}
- **Mobile Motion & Viewport:** {mob["motion"]} Always use `100dvh`/`100svh`, `overflow-x: clip`, and `env(safe-area-inset-*)`; zero horizontal overflow and zero hover-only critical state.

---

## 4. Motion Choreography & Single-Clock Physics

- **Operate UI:** `120-240ms`, `cubic-bezier(0.16, 1, 0.3, 1)`, exits ~20% faster than enters, `bounce: 0`, zero animation on `⌘K`/`Esc`/100+/day actions.
- **Persuade / Flagship:** Single master RAF ticker (`Lenis autoRaf: false` synced inside `gsap.ticker` with `lagSmoothing(0)`), masked line-by-line headline reveals, scroll-scrubbed SVG blueprint draws, exposed index bars with `1px` hairline wipes.
- **Safety:** Animate `transform` and `opacity` only (never `transition: all`); full `@media (prefers-reduced-motion: reduce)` support leaving `0` hidden text.

---

## 5. Non-Vibe-Coded Data Visualization Constitution

1. **Orthogonal Schematics & Matrices (FT Visual Vocabulary):** Use Manhattan-routed orthogonal SVG swimlanes for `<= 25` entities and Coverage/Adjacency Matrices for many × many comparisons—never spider-web hairballs.
2. **Dim Healthy, Spotlight Signal (NYT Graphics):** Default non-selected marks to quiet monochrome (`opacity: 0.22-0.35`); illuminate only the focal node and its active path in `{chosen_accent}`.
3. **Maximize Data-Ink & Direct Labeling (Edward Tufte):** Kill legends, vertical gridlines, drop shadows, 3D tilts, and neon gradients; print direct `tabular-nums` values beside marks; use log-scale Cleveland dot plots for skewed distributions and inline micro-bars in tables.
4. **Temporal Scrubbing (The Pudding):** Provide clickable step rails or time scrubbers for chronological flows.
5. **Preferred Open-Source Stack:** `d3/d3` or `airbnb/visx`, `observablehq/plot`, `jacomyal/sigma.js` (10k+ WebGL), `apache/echarts` (monochrome canvas).

---

## 6. Hard Pre-Ship Taste Gate (Mandatory Before Saying "Done")

1. **Color Discipline:** `<= 1` brand accent (`{chosen_accent}`) + quiet semantic dots; 95% monochrome ground/ink.
2. **Border Budget:** Zero nested bordered cards (`depth <= 1`).
3. **Typography Contrast:** {scale_rule}; `font-variant-numeric: tabular-nums` on every metric and table column.
4. **Zero AI Cliché Copy or Icons:** Specific domain nouns, `Verb + Noun` CTAs, zero hype adjectives or decorative Sparkle/Shield icons.
5. **UX & Accessibility Floor:** All 150 rules in [UX_RULES.md](UX_RULES.md), WCAG AA contrast, `:focus-visible`, `>= 44x44px` mobile touch targets, `0` overflow at `1440×900` and `390×844`, `prefers-reduced-motion` safe.
6. **Fail-Closed Verification:** Pass `dmb-gate ui --fail-on-p1` (`0 P0/P1`), run `visual_gate.py` (`contact-sheet.png` + fresh content-hashed `.scratch/ui-gate/ui-gate-receipt.json`), and complete a blind Round 2 critique before shipping.
"""


def find_taste_file(root: Path):
    for rel in ("TASTE.md", ".deepmodebot/taste.md", "docs/TASTE.md"):
        cand = root / rel
        if cand.is_file():
            return cand
    return None


def cmd_check(root: Path):
    taste = find_taste_file(root)
    errors = []
    if taste is None:
        errors.append("Missing TASTE.md (finalize Web + Mobile UI/UX preferences and run taste_init.py).")
    else:
        text = taste.read_text(encoding="utf-8")
        if UNFILLED_RE.search(text):
            errors.append(f"{taste.name} still contains unfilled template placeholders.")
        if "1440" not in text or "Web" not in text:
            errors.append(f"{taste.name} is missing a locked Web (1440x900) design section.")
        if "390" not in text or "Mobile" not in text:
            errors.append(f"{taste.name} is missing a locked Mobile (390x844) design section.")
    ux_rules = next((root / r for r in ("UX_RULES.md", "docs/UX_RULES.md") if (root / r).is_file()), None)
    if ux_rules is None:
        errors.append("Missing UX_RULES.md (copy via taste_init.py so AGENTS.md enforces the 150 UX rules).")
    if errors:
        for err in errors:
            print(f"FAIL: {err}", file=sys.stderr)
        return 1
    print(f"OK: {taste.relative_to(root)} and {ux_rules.relative_to(root)} are locked and valid.")
    return 0


def cmd_list_presets(as_json: bool):
    payload = {
        "web_presets": {
            k: {"title": v["title"], "canon": v["canon"], "default_mode": v["default_mode"], "default_accent": v["default_accent"]}
            for k, v in WEB_PRESETS.items()
        },
        "mobile_patterns": {k: {"title": v["title"], "nav": v["nav"]} for k, v in MOBILE_PATTERNS.items()},
    }
    if as_json:
        print(json.dumps(payload, indent=2))
        return 0
    print("Web Presets (1440x900):")
    for k, v in payload["web_presets"].items():
        print(f"  - {k:12s} [{v['default_mode']}] {v['title']} (accent {v['default_accent']})")
    print("\nMobile Patterns (390x844):")
    for k, v in payload["mobile_patterns"].items():
        print(f"  - {k:12s} {v['title']}")
    return 0


def build_parser():
    parser = argparse.ArgumentParser(description="Lock project TASTE.md and UX_RULES.md after Web + Mobile UI/UX selection.")
    parser.add_argument("action", nargs="?", choices=("init", "check"), default="init",
                        help="Action: init (default) writes TASTE.md + UX_RULES.md; check validates them.")
    parser.add_argument("--root", default=".", help="Project root directory.")
    parser.add_argument("--project", default="", help="Project display name (defaults to root folder name).")
    parser.add_argument("--mode", choices=("operate", "persuade"), default="",
                        help="Surface mode: operate or persuade (defaults to web preset's default mode).")
    parser.add_argument("--web-preset", choices=tuple(WEB_PRESETS), default="hardware",
                        help="Approved Web (1440x900) design system preset.")
    parser.add_argument("--mobile-pattern", choices=tuple(MOBILE_PATTERNS), default="bottom-tabs",
                        help="Approved Mobile (390x844) navigation and ergonomics pattern.")
    parser.add_argument("--pov", default="", help="One-sentence visual point of view rooted in the product domain.")
    parser.add_argument("--accent", default="", help="Optional single signature accent override (hex or oklch).")
    parser.add_argument("--approved-on", default="", help="Optional approval date YYYY-MM-DD (defaults to today).")
    parser.add_argument("--no-ux-rules", action="store_true", help="Do not install UX_RULES.md alongside TASTE.md.")
    parser.add_argument("--force", action="store_true", help="Overwrite existing TASTE.md / UX_RULES.md.")
    parser.add_argument("--list-presets", action="store_true", help="List available Web and Mobile presets and exit.")
    parser.add_argument("--json", action="store_true", help="Emit JSON output with --list-presets.")
    return parser


def main(argv=None):
    opts = build_parser().parse_args(argv)
    if opts.list_presets:
        return cmd_list_presets(opts.json)
    root = Path(opts.root).resolve()
    if opts.action == "check":
        return cmd_check(root)

    root.mkdir(parents=True, exist_ok=True)
    project = opts.project.strip() or root.name
    mode = opts.mode or WEB_PRESETS[opts.web_preset]["default_mode"]
    pov = opts.pov.strip() or f"{project} pairs {WEB_PRESETS[opts.web_preset]['title']} web craft with {MOBILE_PATTERNS[opts.mobile_pattern]['title']} mobile ergonomics."

    taste_path = root / "TASTE.md"
    if taste_path.exists() and not opts.force:
        print(f"ERROR: {taste_path} already exists (pass --force to overwrite).", file=sys.stderr)
        return 1
    taste_path.write_text(
        render_taste_md(project, mode, opts.web_preset, opts.mobile_pattern, pov,
                        accent=opts.accent.strip() or None, approved_on=opts.approved_on.strip() or None),
        encoding="utf-8",
        newline="\n",
    )
    written = ["TASTE.md"]

    if not opts.no_ux_rules:
        ux_src = TEMPLATES_DIR / "UX_RULES.md"
        ux_dst = root / "UX_RULES.md"
        if not ux_dst.exists() or opts.force:
            ux_dst.write_text(ux_src.read_text(encoding="utf-8"), encoding="utf-8", newline="\n")
            written.append("UX_RULES.md")

    print(f"Locked {', '.join(written)} in {root} (web={opts.web_preset}, mobile={opts.mobile_pattern}, mode={mode}).")
    print("Next: run `python -B <deepmodebot skill>/assets/agents-md/agents_md.py build .` so AGENTS.md enforces TASTE.md and UX_RULES.md.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
