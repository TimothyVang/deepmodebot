use dmb_gate_base::util::{normalize_rel, SKIP_DIRS};
use dmb_core::crypto::sha256_hex;
use dmb_core::process::{new_command, which};
use dmb_core::time::now_iso8601;
use regex::Regex;
use serde::Serialize;
use serde_json::{json, Value};
use std::collections::BTreeMap;
use std::fs;
use std::io::{BufRead, BufReader, Write};
use std::net::{TcpListener, TcpStream};
use std::path::{Path, PathBuf};
use std::process::{ExitCode, Stdio};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, OnceLock};
use std::thread;
use std::time::{Duration, Instant};

const UX_RULES_MD: &str = include_str!("../../../plugins/deepmodebot/skills/frontend-ui/assets/templates/UX_RULES.md");

// ============================================================================
// 1. TASTE-INIT (parity with frontend-ui/scripts/taste_init.py)
// ============================================================================

#[derive(Clone, Copy)]
struct WebPreset {
    key: &'static str,
    title: &'static str,
    canon: &'static str,
    default_mode: &'static str,
    vibe: &'static str,
    fonts: &'static str,
    default_accent: &'static str,
    css: &'static str,
}

#[derive(Clone, Copy)]
struct MobilePattern {
    key: &'static str,
    title: &'static str,
    nav: &'static str,
    cta: &'static str,
    collapse: &'static str,
    motion: &'static str,
}

const WEB_PRESETS: &[WebPreset] = &[
    WebPreset {
        key: "hardware",
        title: "OPAL HARDWARE (Opal Tadpole x Dieter Rams)",
        canon: "Opal Tadpole (2024 Awwwards SOTY, Claudio Guglieri)",
        default_mode: "operate",
        vibe: "Anodized machined instrument: matte carbon surfaces, stark white numerals, one surgical Safety Gold or Signal Orange accent, flat hairline tables.",
        fonts: "UI: `Geist` or `IBM Plex Sans` | Telemetry/Mono: `IBM Plex Mono` / `JetBrains Mono` (`tabular-nums`)",
        default_accent: "#ffdb01",
        css: ":root {\n  --bg-ground:   #0d0d0f;\n  --bg-surface:  #141417;\n  --bg-recessed: #09090b;\n  --hairline:    rgba(255, 255, 255, 0.09);\n  --rim-top:     inset 0 1px 0 rgba(255, 255, 255, 0.06);\n  --ink-1:       #ffffff;\n  --ink-2:       #a1a1aa;\n  --ink-3:       #63636e;\n  --accent:      __ACCENT__;\n  --accent-ink:  #0d0d0f;\n  --signal-red:  #f04438;\n  --signal-ok:   #12b76a;\n  --radius:      6px;\n}",
    },
    WebPreset {
        key: "topo",
        title: "LANDO TOPO (Alabaster Paper x Deep Olive x Acid Lime)",
        canon: "Lando Norris (2025 Awwwards SOTY, OFF+BRAND.)",
        default_mode: "persuade",
        vibe: "Warm alabaster paper canvas alternating with deep olive-moss contrast bands, heavy tight-tracked industrial grotesk, one surgical Acid Lime accent.",
        fonts: "Display: `Schibsted Grotesk` (700-800, -0.045em) + `Source Serif 4` italic accents | Mono: `JetBrains Mono` (`tabular-nums`)",
        default_accent: "#d2ff00",
        css: ":root {\n  --paper:       #f6f7f1;\n  --paper-alt:   #edeede;\n  --band-dark:   #282c20;\n  --band-deep:   #1c1f16;\n  --bone:        #f4f4ed;\n  --band-muted:  #b4b8a5;\n  --ink:         #171913;\n  --ink-muted:   #5a5f50;\n  --hairline:    rgba(23, 25, 19, 0.16);\n  --band-line:   rgba(244, 244, 237, 0.16);\n  --accent:      __ACCENT__;\n  --accent-ink:  #171913;\n  --signal-red:  #d93025;\n  --radius:      8px;\n}",
    },
    WebPreset {
        key: "swiss",
        title: "SWISS DOSSIER (Pangram Pangram x Lusion Light)",
        canon: "Pangram Pangram (2021 SOTY, Locomotive) & Lusion v3 (2023 SOTY)",
        default_mode: "operate",
        vibe: "Museum-grade editorial print on screen: warm archival bone paper, carbon ink, one Electric Cobalt accent, zero decorative cards—pure typography and 1px rules.",
        fonts: "Display/UI: `Plus Jakarta Sans` or `IBM Plex Sans` | Mono: `IBM Plex Mono` (`tabular-nums`)",
        default_accent: "#1a2ffb",
        css: ":root {\n  --bg-ground:   #f2f1ed;\n  --bg-surface:  #faf9f6;\n  --bg-recessed: #e7e5df;\n  --hairline:    rgba(13, 13, 14, 0.12);\n  --ink-1:       #0d0d0e;\n  --ink-2:       #4b4c52;\n  --ink-3:       #7c7d85;\n  --accent:      __ACCENT__;\n  --accent-ink:  #ffffff;\n  --signal-red:  #d92d20;\n  --signal-ok:   #067647;\n  --radius:      2px;\n}",
    },
    WebPreset {
        key: "monograph",
        title: "EDITORIAL MONOGRAPH (High-Contrast Paper & Ink Bands)",
        canon: "Pangram Pangram & Awwwards Flagship Monograph Canon",
        default_mode: "persuade",
        vibe: "Alternating archival bone and deep ink editorial bands, poster-scale display typography (4.5x-8x), hairline index lists with hover previews, monumental finale footer.",
        fonts: "Display: `Syne` or `Cormorant Garamond` | Body: `Plus Jakarta Sans` | Mono: `JetBrains Mono` (`tabular-nums`)",
        default_accent: "#c84b28",
        css: ":root {\n  --bg-ground:   oklch(0.962 0.008 85);\n  --bg-surface:  oklch(0.985 0.005 85);\n  --bg-invert:   oklch(0.145 0.008 75);\n  --hairline:    oklch(0.18 0.01 75 / 0.14);\n  --ink-1:       oklch(0.15 0.01 75);\n  --ink-2:       oklch(0.42 0.012 75);\n  --accent:      __ACCENT__;\n  --accent-ink:  #faf8f4;\n  --radius:      2px;\n}",
    },
    WebPreset {
        key: "brutalist",
        title: "KINETIC CAD BRUTALIST (Igloo Inc. x KPR)",
        canon: "Igloo Inc. (2024 SOTY, abeto) & KPR (2022 SOTY, Resn)",
        default_mode: "persuade",
        vibe: "Exposed 12-column architectural CAD grid, cold industrial monochrome, sharp 0-2px corners, bracketed index metadata (01 / 06), one Signal Vermilion accent.",
        fonts: "Display: `Space Grotesk` or `Archivo Black` (-0.04em) | Mono: `IBM Plex Mono` (`tabular-nums`)",
        default_accent: "#ff3b1d",
        css: ":root {\n  --bg-ground:   #0d0f13;\n  --bg-surface:  #14171e;\n  --bg-paper:    #b6bac5;\n  --hairline:    rgba(255, 255, 255, 0.14);\n  --ink-1:       #f5f6f8;\n  --ink-2:       #9aa1b0;\n  --accent:      __ACCENT__;\n  --accent-ink:  #ffffff;\n  --radius:      0px;\n}",
    },
    WebPreset {
        key: "atmospheric",
        title: "ATMOSPHERIC SHOWCASE (Lusion v3 x Prometheus Fuels)",
        canon: "Lusion v3 (2023 SOTY) & Prometheus Fuels (2021 SOTY, Active Theory)",
        default_mode: "persuade",
        vibe: "Deep tinted obsidian (never raw #000), sculptural single-source lighting, hardware-gated interactive centerpiece, quiet 2-4 item floating navigation.",
        fonts: "Display: `Clash Display` or `Cabinet Grotesk` | Body: `DM Sans` | Mono: `DM Mono` (`tabular-nums`)",
        default_accent: "#1a2ffb",
        css: ":root {\n  --bg-ground:   oklch(0.125 0.008 265);\n  --bg-surface:  oklch(0.165 0.010 265);\n  --hairline:    oklch(1 0 0 / 0.09);\n  --rim-top:     inset 0 1px 0 oklch(1 0 0 / 0.08);\n  --ink-1:       oklch(0.97 0.004 265);\n  --ink-2:       oklch(0.70 0.012 265);\n  --accent:      __ACCENT__;\n  --accent-ink:  #ffffff;\n  --radius:      6px;\n}",
    },
];

const MOBILE_PATTERNS: &[MobilePattern] = &[
    MobilePattern {
        key: "bottom-tabs",
        title: "Bottom Tab Bar + Thumb-Zone Sheets (Daily Apps / Operate)",
        nav: "Fixed bottom tab bar (`3-5` primary destinations, `>= 44x44px` tap targets, `padding-bottom: env(safe-area-inset-bottom)`) + compact `<= 52px` top context bar.",
        cta: "Primary CTA anchored in lower thumb zone or bottom sheet footer (`Cancel` left, `Verb + Noun` confirm right).",
        collapse: "Master-detail collapses into crisp list -> pushed detail view with persistent back button; wide tables pin primary identifier column or stack into key-value rows.",
        motion: "Native-feel bottom sheets (`Vaul` / critically damped `bounce: 0`), zero hover-only controls, `100dvh` viewport framing.",
    },
    MobilePattern {
        key: "sheet-drawer",
        title: "Compact Header + Full-Height Nav Sheet (Editorial / Persuade)",
        nav: "Single compact `<= 54px` top header (wordmark + 1 primary CTA or menu trigger) opening a full-height accessible focus-trapped nav sheet.",
        cta: "Hero primary CTA sits comfortably above the fold on `390x844` (`100svh`); secondary sticky CTA bar appears only where it adds clarity without obscuring content.",
        collapse: "Multi-column editorial splits and horizontal filmstrips collapse to vertical rhythm or native `scroll-snap`; heavy WebGL downgrades to static/2D art with DPR capped at `1`.",
        motion: "Scroll-triggered masked reveals with full `prefers-reduced-motion` fallback (`0` hidden text) and touch-friendly tap targets (`>= 44x44px`).",
    },
    MobilePattern {
        key: "thumb-rail",
        title: "Compact Header + Scrollable View Pills + Sticky Bottom Action Bar (Dense Consoles)",
        nav: "Compact `<= 52px` top bar with `⌘K`/Search button + horizontally scrollable view switcher pills (`overflow-x: auto`, snap-aligned) + slide-over filter sheet.",
        cta: "Single contextual primary CTA pinned in a clean bottom thumb bar (`env(safe-area-inset-bottom)`) whenever an object or unsaved edit is active.",
        collapse: "Dense telemetry tables keep the identifier column sticky on horizontal scroll with inline Tufte sparkbars; charts collapse into scrollable containers or stacked KPI readouts.",
        motion: "Fast `120-220ms` `transform`/`opacity` drawer transitions, zero animation on repeated toggles, `44x44px` minimum tap zones.",
    },
];

pub fn render_taste_md(
    project: &str,
    mode: &str,
    web_key: &str,
    mobile_key: &str,
    pov: &str,
    accent: Option<&str>,
    approved_on: Option<&str>,
) -> Result<String, String> {
    let web = WEB_PRESETS
        .iter()
        .find(|w| w.key == web_key)
        .ok_or_else(|| format!("unknown --web-preset '{web_key}'"))?;
    let mob = MOBILE_PATTERNS
        .iter()
        .find(|m| m.key == mobile_key)
        .ok_or_else(|| format!("unknown --mobile-pattern '{mobile_key}'"))?;
    let chosen_accent = accent.filter(|s| !s.is_empty()).unwrap_or(web.default_accent);
    let today = chrono::Utc::now().format("%Y-%m-%d").to_string();
    let date_str = approved_on.filter(|s| !s.is_empty()).unwrap_or(&today);
    let mode_label = if mode == "persuade" {
        "Persuade / Flagship (Awwwards 8.0+ bar)"
    } else {
        "Operate (Daily App / Console)"
    };
    let css_block = web.css.replace("__ACCENT__", chosen_accent);
    let scale_rule = if mode == "persuade" {
        "`>= 3.5x` hero-to-body ratio"
    } else {
        "`>= 1.5x` heading-to-body hierarchy"
    };

    Ok(format!(
        "# TASTE.md — {project} Frontend Design, Motion & Mobile/Web Constitution\n\n\
         > **Purpose:** Locked visual, motion, and UX constitution for **{project}**, generated after finalizing the user's preferred **Web (`1440×900`)** and **Mobile (`390×844`)** UI/UX direction. Every page, component, and PR must obey this file alongside [UX_RULES.md](UX_RULES.md) (150 binary pass/fail UX rules) before shipping.\n\n\
         ---\n\n\
         ## 0. Locked Project Preferences (User-Approved)\n\n\
         - **Project:** `{project}`\n\
         - **Surface Mode:** `{mode_label}`\n\
         - **Point of View (1 sentence):** {pov}\n\
         - **Locked Web Direction (`1440×900`):** `{web_key}` — **{web_title}**\n\
         - **Locked Mobile Direction (`390×844`):** `{mobile_key}` — **{mob_title}**\n\
         - **Signature Accent:** `{chosen_accent}` (95% monochrome neutral ground/ink + 1 surgical accent)\n\
         - **Approved On:** `{date_str}`\n\n\
         ---\n\n\
         ## 1. Vibe-Code Autopsy — Banned Immediately\n\n\
         | Vibe-Code Tell (BANNED) | Replace With (REQUIRED) |\n\
         | --- | --- |\n\
         | Indigo-slate dark mode (`#131520` / `hue 258`) | Locked neutral surfaces from Section 2 |\n\
         | Rainbow badge soup (5 competing colors) | **95% monochrome + 1 surgical accent (`{chosen_accent}`)** + quiet `6px` status dots |\n\
         | Card-inside-a-card (`border-radius: 12px` everywhere) | Exposed `1px` hairlines, flat ruled rows, whitespace, border depth `<= 1` |\n\
         | Timid type scale (`22px` H1 over `15px` body) | {scale_rule} + `11px` uppercase mono specs (`tabular-nums`) |\n\
         | Dead static pages / uniform fade-up spam | Single master clock (`Lenis + GSAP` or `Motion`), masked reveals, `expo.out` settle curves |\n\
         | Fake glow washes & neon gradients | Matte architectural grounds, optical `1px` top-edge rims, real high-DPI captures |\n\n\
         ---\n\n\
         ## 2. Locked Web Design System (`1440×900`)\n\n\
         - **Awwwards Reference Canon:** {canon} (steal structural grammar, contrast ratio, and motion physics—never copy content).\n\
         - **Visual Character:** {vibe}\n\
         - **Typography:** {fonts}\n\
         - **Grid & Border Discipline:** 12-column desktop alignment, max `1` border depth per region, zero repeated section layout families on a page.\n\n\
         ```css\n\
         {css_block}\n\
         ```\n\n\
         ---\n\n\
         ## 3. Locked Mobile Design System (`390×844`)\n\n\
         - **Pattern:** **{mob_title}**\n\
         - **Navigation:** {mob_nav}\n\
         - **Thumb-Zone Primary CTA:** {mob_cta}\n\
         - **Responsive Collapse:** {mob_collapse}\n\
         - **Mobile Motion & Viewport:** {mob_motion} Always use `100dvh`/`100svh`, `overflow-x: clip`, and `env(safe-area-inset-*)`; zero horizontal overflow and zero hover-only critical state.\n\n\
         ---\n\n\
         ## 4. Motion Choreography & Single-Clock Physics\n\n\
         - **Operate UI:** `120-240ms`, `cubic-bezier(0.16, 1, 0.3, 1)`, exits ~20% faster than enters, `bounce: 0`, zero animation on `⌘K`/`Esc`/100+/day actions.\n\
         - **Persuade / Flagship:** Single master RAF ticker (`Lenis autoRaf: false` synced inside `gsap.ticker` with `lagSmoothing(0)`), masked line-by-line headline reveals, scroll-scrubbed SVG blueprint draws, exposed index bars with `1px` hairline wipes.\n\
         - **Safety:** Animate `transform` and `opacity` only (never `transition: all`); full `@media (prefers-reduced-motion: reduce)` support leaving `0` hidden text.\n\n\
         ---\n\n\
         ## 5. Non-Vibe-Coded Data Visualization Constitution\n\n\
         1. **Orthogonal Schematics & Matrices (FT Visual Vocabulary):** Use Manhattan-routed orthogonal SVG swimlanes for `<= 25` entities and Coverage/Adjacency Matrices for many × many comparisons—never spider-web hairballs.\n\
         2. **Dim Healthy, Spotlight Signal (NYT Graphics):** Default non-selected marks to quiet monochrome (`opacity: 0.22-0.35`); illuminate only the focal node and its active path in `{chosen_accent}`.\n\
         3. **Maximize Data-Ink & Direct Labeling (Edward Tufte):** Kill legends, vertical gridlines, drop shadows, 3D tilts, and neon gradients; print direct `tabular-nums` values beside marks; use log-scale Cleveland dot plots for skewed distributions and inline micro-bars in tables.\n\
         4. **Temporal Scrubbing (The Pudding):** Provide clickable step rails or time scrubbers for chronological flows.\n\
         5. **Preferred Open-Source Stack:** `d3/d3` or `airbnb/visx`, `observablehq/plot`, `jacomyal/sigma.js` (10k+ WebGL), `apache/echarts` (monochrome canvas).\n\n\
         ---\n\n\
         ## 6. Hard Pre-Ship Taste Gate (Mandatory Before Saying \"Done\")\n\n\
         1. **Color Discipline:** `<= 1` brand accent (`{chosen_accent}`) + quiet semantic dots; 95% monochrome ground/ink.\n\
         2. **Border Budget:** Zero nested bordered cards (`depth <= 1`).\n\
         3. **Typography Contrast:** {scale_rule}; `font-variant-numeric: tabular-nums` on every metric and table column.\n\
         4. **Zero AI Cliché Copy or Icons:** Specific domain nouns, `Verb + Noun` CTAs, zero hype adjectives or decorative Sparkle/Shield icons.\n\
         5. **UX & Accessibility Floor:** All 150 rules in [UX_RULES.md](UX_RULES.md), WCAG AA contrast, `:focus-visible`, `>= 44x44px` mobile touch targets, `0` overflow at `1440×900` and `390×844`, `prefers-reduced-motion` safe.\n\
         6. **Fail-Closed Verification:** Pass `dmb-gate ui --fail-on-p1` (`0 P0/P1`), run `dmb-gate visual-gate` (`contact-sheet.png` + fresh content-hashed `.scratch/ui-gate/ui-gate-receipt.json`), and complete a blind Round 2 critique before shipping.\n",
        web_title = web.title,
        mob_title = mob.title,
        canon = web.canon,
        vibe = web.vibe,
        fonts = web.fonts,
        mob_nav = mob.nav,
        mob_cta = mob.cta,
        mob_collapse = mob.collapse,
        mob_motion = mob.motion,
    ))
}

pub fn check_taste(root: &Path) -> Vec<String> {
    static UNFILLED: OnceLock<Regex> = OnceLock::new();
    let unfilled = UNFILLED.get_or_init(|| {
        Regex::new(r"<(?:project-name|one-sentence-pov|web-preset|mobile-pattern|YYYY-MM-DD)>")
            .expect("valid regex")
    });
    let mut errors = Vec::new();
    let taste = ["TASTE.md", ".deepmodebot/taste.md", "docs/TASTE.md"]
        .iter()
        .map(|r| root.join(r))
        .find(|p| p.is_file());
    match taste {
        None => errors.push("Missing TASTE.md (finalize Web + Mobile UI/UX preferences and run `dmb-gate taste-init`).".to_string()),
        Some(path) => {
            let text = fs::read_to_string(&path).unwrap_or_default();
            let name = path.file_name().and_then(|s| s.to_str()).unwrap_or("TASTE.md");
            if unfilled.is_match(&text) {
                errors.push(format!("{name} still contains unfilled template placeholders."));
            }
            if !text.contains("1440") || !text.contains("Web") {
                errors.push(format!("{name} is missing a locked Web (1440x900) design section."));
            }
            if !text.contains("390") || !text.contains("Mobile") {
                errors.push(format!("{name} is missing a locked Mobile (390x844) design section."));
            }
        }
    }
    let ux = ["UX_RULES.md", "docs/UX_RULES.md"]
        .iter()
        .map(|r| root.join(r))
        .find(|p| p.is_file());
    if ux.is_none() {
        errors.push("Missing UX_RULES.md (install via `dmb-gate taste-init` so AGENTS.md enforces the 150 UX rules).".to_string());
    }
    errors
}

pub fn run_taste_init(args: &[String]) -> ExitCode {
    let options = match args.split_first() { Some((cmd, rest)) if matches!(cmd.as_str(), "init" | "check") => rest, _ => args };
    if let Some(code) = dmb_gate_base::util::gate_args("taste-init", options, "dmb gate taste-init [init|check] [--root DIR] [--project NAME] [--mode MODE] [--web-preset PRESET] [--mobile-pattern PATTERN] [--pov TEXT] [--accent COLOR] [--approved-on DATE] [--no-ux-rules] [--force] [--list-presets] [--json]", &["--no-ux-rules", "--force", "--list-presets", "--json"], &["--root", "--project", "--mode", "--web-preset", "--mobile-pattern", "--pov", "--accent", "--approved-on"], 0, false, false) { return code; }
    let mut action = "init";
    let mut root = PathBuf::from(".");
    let mut project = String::new();
    let mut mode = String::new();
    let mut web_preset = "hardware".to_string();
    let mut mobile_pattern = "bottom-tabs".to_string();
    let mut pov = String::new();
    let mut accent = String::new();
    let mut approved_on = String::new();
    let mut no_ux_rules = false;
    let mut force = false;
    let mut list_presets = false;
    let mut as_json = false;

    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "init" | "check" if i == 0 => {
                action = args[i].as_str();
                i += 1;
            }
            "--root" if i + 1 < args.len() => {
                root = PathBuf::from(&args[i + 1]);
                i += 2;
            }
            "--project" if i + 1 < args.len() => {
                project = args[i + 1].clone();
                i += 2;
            }
            "--mode" if i + 1 < args.len() => {
                mode = args[i + 1].clone();
                i += 2;
            }
            "--web-preset" if i + 1 < args.len() => {
                web_preset = args[i + 1].clone();
                i += 2;
            }
            "--mobile-pattern" if i + 1 < args.len() => {
                mobile_pattern = args[i + 1].clone();
                i += 2;
            }
            "--pov" if i + 1 < args.len() => {
                pov = args[i + 1].clone();
                i += 2;
            }
            "--accent" if i + 1 < args.len() => {
                accent = args[i + 1].clone();
                i += 2;
            }
            "--approved-on" if i + 1 < args.len() => {
                approved_on = args[i + 1].clone();
                i += 2;
            }
            "--no-ux-rules" => {
                no_ux_rules = true;
                i += 1;
            }
            "--force" => {
                force = true;
                i += 1;
            }
            "--list-presets" => {
                list_presets = true;
                i += 1;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            _ => i += 1,
        }
    }

    if list_presets {
        let mut wp = serde_json::Map::new();
        for w in WEB_PRESETS {
            wp.insert(
                w.key.to_string(),
                json!({
                    "title": w.title,
                    "canon": w.canon,
                    "default_mode": w.default_mode,
                    "default_accent": w.default_accent,
                }),
            );
        }
        let mut mp = serde_json::Map::new();
        for m in MOBILE_PATTERNS {
            mp.insert(
                m.key.to_string(),
                json!({"title": m.title, "nav": m.nav}),
            );
        }
        if as_json {
            println!(
                "{}",
                serde_json::to_string_pretty(&json!({"web_presets": wp, "mobile_patterns": mp}))
                    .expect("valid json")
            );
        } else {
            println!("Web Presets (1440x900):");
            for w in WEB_PRESETS {
                println!(
                    "  - {:12} [{}] {} (accent {})",
                    w.key, w.default_mode, w.title, w.default_accent
                );
            }
            println!("\nMobile Patterns (390x844):");
            for m in MOBILE_PATTERNS {
                println!("  - {:12} {}", m.key, m.title);
            }
        }
        return ExitCode::SUCCESS;
    }

    let resolved = dmb_core::paths::real_path(&root);
    if action == "check" {
        let errs = check_taste(&resolved);
        if as_json {
            println!(
                "{}",
                serde_json::to_string_pretty(&json!({"ok": errs.is_empty(), "errors": errs})).expect("valid json")
            );
        } else if errs.is_empty() {
            println!("OK: TASTE.md and UX_RULES.md are locked and valid.");
        } else {
            for e in &errs {
                eprintln!("FAIL: {e}");
            }
        }
        return if errs.is_empty() {
            ExitCode::SUCCESS
        } else {
            ExitCode::from(1)
        };
    }

    if let Err(e) = fs::create_dir_all(&resolved) {
        eprintln!("ERROR: cannot create {}: {e}", resolved.display());
        return ExitCode::from(1);
    }
    let Some(web) = WEB_PRESETS.iter().find(|w| w.key == web_preset) else {
        eprintln!("ERROR: unknown --web-preset '{web_preset}'");
        return ExitCode::from(2);
    };
    let Some(mob) = MOBILE_PATTERNS.iter().find(|m| m.key == mobile_pattern) else {
        eprintln!("ERROR: unknown --mobile-pattern '{mobile_pattern}'");
        return ExitCode::from(2);
    };
    let eff_project = if project.trim().is_empty() {
        resolved
            .file_name()
            .and_then(|s| s.to_str())
            .unwrap_or("app")
            .to_string()
    } else {
        project.trim().to_string()
    };
    let eff_mode = if mode.is_empty() {
        web.default_mode.to_string()
    } else {
        mode
    };
    let eff_pov = if pov.trim().is_empty() {
        format!(
            "{eff_project} pairs {} web craft with {} mobile ergonomics.",
            web.title, mob.title
        )
    } else {
        pov.trim().to_string()
    };

    let taste_path = resolved.join("TASTE.md");
    if taste_path.exists() && !force {
        eprintln!(
            "ERROR: {} already exists (pass --force to overwrite).",
            taste_path.display()
        );
        return ExitCode::from(1);
    }
    let rendered = match render_taste_md(
        &eff_project,
        &eff_mode,
        &web_preset,
        &mobile_pattern,
        &eff_pov,
        if accent.trim().is_empty() { None } else { Some(accent.trim()) },
        if approved_on.trim().is_empty() { None } else { Some(approved_on.trim()) },
    ) {
        Ok(s) => s,
        Err(e) => {
            eprintln!("ERROR: {e}");
            return ExitCode::from(2);
        }
    };
    if let Err(e) = dmb_core::paths::atomic_write_text(&taste_path, &rendered) {
        eprintln!("ERROR: failed to write TASTE.md: {e}");
        return ExitCode::from(1);
    }
    let mut written = vec!["TASTE.md"];
    if !no_ux_rules {
        let ux_dst = resolved.join("UX_RULES.md");
        if !ux_dst.exists() || force {
            if let Err(e) = dmb_core::paths::atomic_write_text(&ux_dst, UX_RULES_MD) {
                eprintln!("ERROR: failed to write UX_RULES.md: {e}");
                return ExitCode::from(1);
            }
            written.push("UX_RULES.md");
        }
    }
    if as_json {
        println!(
            "{}",
            serde_json::to_string_pretty(&json!({
                "ok": true,
                "written": written,
                "root": resolved.to_string_lossy(),
                "web_preset": web_preset,
                "mobile_pattern": mobile_pattern,
                "mode": eff_mode,
            }))
            .expect("checked invariant")
        );
    } else {
        println!(
            "Locked {} in {} (web={}, mobile={}, mode={}).",
            written.join(", "),
            resolved.display(),
            web_preset,
            mobile_pattern,
            eff_mode
        );
        println!("Next: run `dmb-gate agents build --root .` so AGENTS.md enforces TASTE.md and UX_RULES.md.");
    }
    ExitCode::SUCCESS
}

// ============================================================================
// 2. VISUAL-GATE (pure-Rust parity with frontend-ui/scripts/visual_gate.py)
// ============================================================================

const HASH_EXTS: &[&str] = &["html", "htm", "css", "scss", "jsx", "tsx", "vue", "svelte", "astro"];
const GENERIC_FONTS: &[&str] = &[
    "inter",
    "roboto",
    "arial",
    "helvetica",
    "helvetica neue",
    "sans-serif",
    "serif",
    "monospace",
    "system-ui",
    "-apple-system",
    "blinkmacsystemfont",
    "segoe ui",
    "times new roman",
    "times",
    "",
];

#[derive(Clone, Debug, Serialize)]
pub struct VisualFinding {
    pub severity: &'static str,
    pub rule: String,
    pub message: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub evidence: Option<Value>,
}

pub fn compute_local_file_hashes(target: &Path) -> (BTreeMap<String, String>, String) {
    let base = if target.is_file() {
        target.parent().unwrap_or(target)
    } else {
        target
    };
    let files = if target.is_file() {
        vec![target.to_path_buf()]
    } else {
        dmb_gate_base::util::walk_files(target, Some(HASH_EXTS), SKIP_DIRS)
    };
    let mut map = BTreeMap::new();
    let mut agg_buf = String::new();
    for p in files.into_iter().take(200) {
        let Ok(bytes) = fs::read(&p) else { continue };
        let rel = normalize_rel(base, &p);
        let digest = sha256_hex(&bytes);
        agg_buf.push_str(&format!("{rel}:{digest}\n"));
        map.insert(rel, digest);
    }
    (map, sha256_hex(agg_buf.as_bytes()))
}

fn non_empty_arr<'a>(v: &'a Value, key: &str) -> Option<&'a Vec<Value>> {
    v.get(key).and_then(Value::as_array).filter(|a| !a.is_empty())
}

fn audit_viewport_findings(vp_name: &str, data: &Value, findings: &mut Vec<VisualFinding>) {
    let mut add = |sev: &'static str, rule: String, msg: String, ev: Option<Value>| {
        findings.push(VisualFinding {
            severity: sev,
            rule,
            message: msg,
            evidence: ev,
        });
    };
    let overflow_x = data.get("overflowX").and_then(Value::as_f64).unwrap_or(0.0);
    if overflow_x > 1.0 {
        let vp = data.get("viewport").and_then(Value::as_str).unwrap_or(vp_name);
        add(
            "P0",
            format!("{vp_name}-horizontal-overflow"),
            format!("Horizontal overflow of {}px at {vp}.", overflow_x as i64),
            data.get("overflowOffenders").cloned(),
        );
    }
    if let Some(arr) = non_empty_arr(data, "brokenImages") {
        add(
            "P0",
            format!("{vp_name}-broken-images"),
            format!("{} broken image(s) failed to load.", arr.len()),
            Some(Value::Array(arr.clone())),
        );
    }
    if let Some(arr) = non_empty_arr(data, "unlabeledControls") {
        add(
            "P1",
            format!("{vp_name}-unlabeled-controls"),
            format!("{} interactive control(s) lack accessible names.", arr.len()),
            Some(Value::Array(arr.clone())),
        );
    }
    if let Some(arr) = non_empty_arr(data, "lowContrastSamples") {
        add(
            "P1",
            format!("{vp_name}-low-contrast"),
            format!("{} text sample(s) fail WCAG AA contrast.", arr.len()),
            Some(Value::Array(arr.iter().take(4).cloned().collect())),
        );
    }
    if let Some(arr) = non_empty_arr(data, "pureBlackSurfaces") {
        add(
            "P1",
            format!("{vp_name}-pure-black-surface"),
            "Large pure #000000 surface detected; use tinted dark OKLCH surfaces.".to_string(),
            Some(Value::Array(arr.clone())),
        );
    }
    if let Some(arr) = non_empty_arr(data, "cursorNoneElements") {
        add(
            "P1",
            format!("{vp_name}-cursor-none"),
            "Native OS cursor hidden via `cursor: none`.".to_string(),
            Some(Value::Array(arr.clone())),
        );
    }
    if let Some(arr) = non_empty_arr(data, "aiSlopCopyHits") {
        add(
            "P1",
            format!("{vp_name}-ai-slop-copy"),
            "Generic AI-slop buzzword copy rendered on page.".to_string(),
            Some(Value::Array(arr.clone())),
        );
    }
    let ta = data.get("transitionAllCount").and_then(Value::as_u64).unwrap_or(0);
    if ta > 0 {
        add(
            "P1",
            format!("{vp_name}-transition-all"),
            format!("{ta} element(s) use `transition: all`."),
            None,
        );
    }
    let bdepth = data.get("maxNestedBorderDepth").and_then(Value::as_u64).unwrap_or(0);
    if bdepth >= 3 {
        add(
            "P1",
            format!("{vp_name}-border-soup"),
            format!("Nested bordered container depth is {bdepth} (max 1–2)."),
            None,
        );
    } else if bdepth == 2 {
        add(
            "P2",
            format!("{vp_name}-border-depth"),
            "Nested bordered container depth is 2; prefer spacing or hairlines.".to_string(),
            None,
        );
    }
    if let Some(arr) = non_empty_arr(data, "cardGridSoup") {
        add(
            "P2",
            format!("{vp_name}-symmetrical-card-grid-soup"),
            "Symmetrical 3+ bordered icon+heading+paragraph SaaS card grid detected; use asymmetric or distinct layout families.".to_string(),
            Some(Value::Array(arr.clone())),
        );
    }
    if data.get("templatePillEyebrow").and_then(Value::as_bool).unwrap_or(false) {
        add(
            "P2",
            format!("{vp_name}-template-pill-eyebrow"),
            "Centered rounded pill eyebrow above H1 (generic SaaS template chrome).".to_string(),
            None,
        );
    }
}

pub fn evaluate_visual_metrics(
    desktop: &Value,
    mobile: &Value,
    reduced: &Value,
    mode: &str,
    console_errors: &[String],
    page_errors: &[String],
    invisible_focus_stops: usize,
    hover_probe: Option<&Value>,
) -> (bool, BTreeMap<String, usize>, Vec<VisualFinding>) {
    let mut findings = Vec::new();
    if !page_errors.is_empty() {
        findings.push(VisualFinding {
            severity: "P0",
            rule: "runtime-page-errors".to_string(),
            message: format!("{} uncaught page error(s) in browser.", page_errors.len()),
            evidence: Some(json!(page_errors.iter().take(4).collect::<Vec<_>>())),
        });
    }
    if !console_errors.is_empty() {
        findings.push(VisualFinding {
            severity: "P1",
            rule: "runtime-console-errors".to_string(),
            message: format!("{} console error(s) in browser.", console_errors.len()),
            evidence: Some(json!(console_errors.iter().take(4).collect::<Vec<_>>())),
        });
    }

    audit_viewport_findings("desktop", desktop, &mut findings);
    audit_viewport_findings("mobile", mobile, &mut findings);

    if let Some(arr) = non_empty_arr(mobile, "tinyMobileTargets") {
        findings.push(VisualFinding {
            severity: "P1",
            rule: "mobile-tiny-tap-targets".to_string(),
            message: format!("{} mobile tap target(s) smaller than 24px.", arr.len()),
            evidence: Some(Value::Array(arr.clone())),
        });
    } else if let Some(arr) = non_empty_arr(mobile, "smallMobileTargets") {
        findings.push(VisualFinding {
            severity: "P2",
            rule: "mobile-sub44-tap-targets".to_string(),
            message: format!("{} mobile tap target(s) smaller than 44px.", arr.len()),
            evidence: Some(Value::Array(arr.clone())),
        });
    }
    if let Some(arr) = non_empty_arr(mobile, "smallText") {
        findings.push(VisualFinding {
            severity: "P2",
            rule: "mobile-small-text".to_string(),
            message: format!("{} text node(s) smaller than 12px on mobile.", arr.len()),
            evidence: Some(Value::Array(arr.clone())),
        });
    }

    let h1_size = desktop.get("h1SizePx").and_then(Value::as_f64).unwrap_or(0.0);
    let ratio = desktop.get("h1ToBodyRatio").and_then(Value::as_f64);
    let min_ratio = if mode == "persuade" { 3.0 } else { 1.5 };
    if h1_size <= 0.0 {
        findings.push(VisualFinding {
            severity: "P1",
            rule: "missing-visible-h1".to_string(),
            message: "No visible `<h1>` found on desktop viewport.".to_string(),
            evidence: None,
        });
    } else if let Some(r) = ratio {
        if r < min_ratio {
            findings.push(VisualFinding {
                severity: "P1",
                rule: "timid-type-hierarchy".to_string(),
                message: format!("Desktop h1/body ratio is {r}x (minimum {min_ratio}x for {mode} mode)."),
                evidence: None,
            });
        }
    }

    let loaded: Vec<String> = desktop
        .get("loadedWebfonts")
        .and_then(Value::as_array)
        .map(|a| {
            a.iter()
                .filter_map(Value::as_str)
                .map(|s| s.trim().to_ascii_lowercase())
                .filter(|s| !s.is_empty())
                .collect()
        })
        .unwrap_or_default();
    let used: Vec<String> = desktop
        .get("fonts")
        .and_then(Value::as_array)
        .map(|a| {
            a.iter()
                .filter_map(Value::as_str)
                .map(|s| s.trim().to_ascii_lowercase())
                .filter(|s| !s.is_empty())
                .collect()
        })
        .unwrap_or_default();
    if mode == "persuade"
        && loaded.is_empty()
        && !used.is_empty()
        && used.iter().all(|f| GENERIC_FONTS.contains(&f.as_str()))
    {
        findings.push(VisualFinding {
            severity: "P1",
            rule: "generic-unloaded-typography".to_string(),
            message: "Persuade page loaded 0 webfonts and fell back to generic/system/Inter fonts only.".to_string(),
            evidence: Some(json!({
                "fonts": desktop.get("fonts"),
                "loadedWebfonts": desktop.get("loadedWebfonts"),
            })),
        });
    }

    let cls = desktop.get("cls").and_then(Value::as_f64).unwrap_or(0.0);
    if cls >= 0.1 {
        findings.push(VisualFinding {
            severity: "P1",
            rule: "high-cls".to_string(),
            message: format!("Cumulative Layout Shift is {cls} (must be < 0.05)."),
            evidence: None,
        });
    } else if cls >= 0.05 {
        findings.push(VisualFinding {
            severity: "P2",
            rule: "elevated-cls".to_string(),
            message: format!("Cumulative Layout Shift is {cls} (target < 0.05)."),
            evidence: None,
        });
    }

    if let Some(arr) = non_empty_arr(desktop, "nonPassiveScrollListeners") {
        findings.push(VisualFinding {
            severity: "P1",
            rule: "runtime-nonpassive-scroll".to_string(),
            message: "Non-passive scroll/wheel/touchmove listener attached at runtime.".to_string(),
            evidence: Some(Value::Array(arr.clone())),
        });
    }
    let loaf = desktop
        .get("loafMaxBlockingMs")
        .and_then(Value::as_f64)
        .unwrap_or(0.0);
    if loaf > 150.0 {
        findings.push(VisualFinding {
            severity: "P1",
            rule: "long-animation-frame".to_string(),
            message: format!("Long Animation Frame blocking duration reached {loaf}ms (> 150ms)."),
            evidence: None,
        });
    }
    let hidden_cnt = reduced
        .get("hiddenTextCount")
        .and_then(Value::as_u64)
        .unwrap_or(0);
    if hidden_cnt > 0 {
        findings.push(VisualFinding {
            severity: "P1",
            rule: "reduced-motion-hidden-text".to_string(),
            message: format!("{hidden_cnt} readable text node(s) remain hidden under prefers-reduced-motion: reduce."),
            evidence: reduced.get("hiddenText").cloned(),
        });
    }
    if invisible_focus_stops > 0 {
        findings.push(VisualFinding {
            severity: "P1",
            rule: "invisible-keyboard-focus".to_string(),
            message: format!("{invisible_focus_stops} keyboard Tab stop(s) landed on hidden/0-size elements."),
            evidence: None,
        });
    }
    if let Some(hp) = hover_probe {
        let probed = hp.get("probed").and_then(Value::as_u64).unwrap_or(0);
        let responsive = hp.get("responsive").and_then(Value::as_u64).unwrap_or(0);
        if probed >= 2 && responsive == 0 {
            findings.push(VisualFinding {
                severity: "P1",
                rule: "desktop-dead-hover-targets".to_string(),
                message: format!("0/{probed} primary interactive controls showed any visual hover change."),
                evidence: hp.get("targets").cloned(),
            });
        }
    }

    let mut counts = BTreeMap::new();
    counts.insert("P0".to_string(), 0usize);
    counts.insert("P1".to_string(), 0usize);
    counts.insert("P2".to_string(), 0usize);
    for f in &findings {
        *counts.entry(f.severity.to_string()).or_insert(0) += 1;
    }
    let ok = counts["P0"] == 0 && counts["P1"] == 0;
    (ok, counts, findings)
}

fn find_chromium_binary() -> Option<PathBuf> {
    for name in ["chrome", "chromium", "chromium-browser", "google-chrome", "msedge"] {
        if let Some(p) = which(name) {
            return Some(p);
        }
    }
    #[cfg(windows)]
    {
        for cand in [
            r"C:\Program Files\Google\Chrome\Application\chrome.exe",
            r"C:\Program Files (x86)\Google\Chrome\Application\chrome.exe",
            r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe",
            r"C:\Program Files\Microsoft\Edge\Application\msedge.exe",
        ] {
            let p = PathBuf::from(cand);
            if p.is_file() {
                return Some(p);
            }
        }
    }
    #[cfg(target_os = "macos")]
    {
        for cand in [
            "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
            "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
        ] {
            let p = PathBuf::from(cand);
            if p.is_file() {
                return Some(p);
            }
        }
    }
    None
}

struct StaticHttpServer {
    stop: Arc<AtomicBool>,
    url: String,
}

impl Drop for StaticHttpServer {
    fn drop(&mut self) {
        self.stop.store(true, Ordering::SeqCst);
    }
}

fn content_type_for(path: &Path) -> &'static str {
    match path.extension().and_then(|e| e.to_str()).unwrap_or("").to_ascii_lowercase().as_str() {
        "html" | "htm" => "text/html; charset=utf-8",
        "css" => "text/css; charset=utf-8",
        "js" | "mjs" => "application/javascript; charset=utf-8",
        "json" => "application/json; charset=utf-8",
        "svg" => "image/svg+xml",
        "png" => "image/png",
        "jpg" | "jpeg" => "image/jpeg",
        "webp" => "image/webp",
        "woff2" => "font/woff2",
        _ => "application/octet-stream",
    }
}

fn start_static_server(target: &Path) -> Result<StaticHttpServer, String> {
    let serve_dir = if target.is_dir() {
        target.to_path_buf()
    } else {
        target.parent().unwrap_or(target).to_path_buf()
    };
    let rel_file = if target.is_dir() {
        String::new()
    } else {
        target
            .file_name()
            .and_then(|s| s.to_str())
            .unwrap_or("")
            .to_string()
    };
    let listener = TcpListener::bind("127.0.0.1:0").map_err(|e| e.to_string())?;
    let port = listener.local_addr().map_err(|e| e.to_string())?.port();
    let _ = listener.set_nonblocking(true);
    let stop = Arc::new(AtomicBool::new(false));
    let stop_c = Arc::clone(&stop);
    let root_c = dmb_core::paths::real_path(&serve_dir);
    thread::spawn(move || {
        while !stop_c.load(Ordering::SeqCst) {
            match listener.accept() {
                Ok((mut stream, _)) => {
                    let _ = stream.set_nonblocking(false);
                    let _ = stream.set_read_timeout(Some(Duration::from_secs(2)));
                    let mut req = String::new();
                    let mut reader = BufReader::new(&stream);
                    let _ = reader.read_line(&mut req);
                    let raw_path = req
                        .split_whitespace()
                        .nth(1)
                        .unwrap_or("/")
                        .split('?')
                        .next()
                        .unwrap_or("/");
                    let rel = raw_path.trim_start_matches('/');
                    let mut cand = if rel.is_empty() {
                        root_c.join("index.html")
                    } else {
                        root_c.join(rel)
                    };
                    if cand.is_dir() {
                        cand = cand.join("index.html");
                    }
                    if dmb_core::paths::inside(&cand, &root_c) && cand.is_file() {
                        if let Ok(body) = fs::read(&cand) {
                            let ctype = content_type_for(&cand);
                            let hdr = format!(
                                "HTTP/1.1 200 OK\r\nContent-Type: {ctype}\r\nContent-Length: {}\r\nConnection: close\r\n\r\n",
                                body.len()
                            );
                            let _ = stream.write_all(hdr.as_bytes());
                            let _ = stream.write_all(&body);
                            continue;
                        }
                    }
                    let _ = stream.write_all(b"HTTP/1.1 404 Not Found\r\nContent-Length: 9\r\nConnection: close\r\n\r\nNot Found");
                }
                Err(ref e) if e.kind() == std::io::ErrorKind::WouldBlock => {
                    thread::sleep(Duration::from_millis(15));
                }
                Err(_) => break,
            }
        }
    });
    Ok(StaticHttpServer {
        stop,
        url: format!("http://127.0.0.1:{port}/{rel_file}"),
    })
}

fn capture_chrome_screenshot(chrome: &Path, url: &str, out_png: &Path, w: u32, h: u32, wait_ms: u64) -> Result<(), String> {
    let mut cmd = new_command(&chrome.to_string_lossy());
    cmd.args([
        "--headless=new",
        "--disable-gpu",
        "--no-sandbox",
        "--hide-scrollbars",
        &format!("--window-size={w},{h}"),
        &format!("--virtual-time-budget={}", wait_ms.max(800)),
        &format!("--screenshot={}", out_png.display()),
        url,
    ]);
    cmd.stdout(Stdio::null()).stderr(Stdio::null());
    let status = cmd.status().map_err(|e| format!("failed to launch browser: {e}"))?;
    if !status.success() || !out_png.is_file() {
        return Err(format!("headless screenshot failed for {url} ({w}x{h})"));
    }
    Ok(())
}

fn validate_measured_probe(probe: &Value) -> Result<(Value, Value, Value, Vec<String>, Vec<String>, usize, Option<Value>, BTreeMap<String, String>), String> {
    let desktop = probe
        .get("desktop")
        .filter(|v| v.is_object())
        .cloned()
        .ok_or_else(|| "metrics JSON missing `desktop` object".to_string())?;
    let mobile = probe
        .get("mobile")
        .filter(|v| v.is_object())
        .cloned()
        .ok_or_else(|| "metrics JSON missing `mobile` object".to_string())?;
    if desktop.get("overflowX").and_then(Value::as_f64).is_none()
        || desktop.get("bodySizePx").and_then(Value::as_f64).is_none()
    {
        return Err("metrics JSON `desktop` object must include numeric `overflowX` and `bodySizePx` from a live browser probe".to_string());
    }
    if mobile.get("overflowX").and_then(Value::as_f64).is_none() {
        return Err("metrics JSON `mobile` object must include numeric `overflowX` from a live browser probe".to_string());
    }
    let reduced = probe
        .get("reduced_motion")
        .or_else(|| probe.get("reduced"))
        .filter(|v| v.is_object())
        .cloned()
        .unwrap_or_else(|| json!({}));
    let console_errors: Vec<String> = probe
        .get("console_errors")
        .and_then(Value::as_array)
        .map(|a| a.iter().filter_map(Value::as_str).map(String::from).collect())
        .unwrap_or_default();
    let page_errors: Vec<String> = probe
        .get("page_errors")
        .and_then(Value::as_array)
        .map(|a| a.iter().filter_map(Value::as_str).map(String::from).collect())
        .unwrap_or_default();
    let invisible_focus_stops = probe
        .get("invisible_focus_stops")
        .and_then(Value::as_u64)
        .unwrap_or(0) as usize;
    let hover_probe = probe.get("hover_probe").filter(|v| v.is_object()).cloned();
    let mut screenshots = BTreeMap::new();
    if let Some(obj) = probe.get("screenshots").and_then(Value::as_object) {
        for (k, v) in obj {
            if let Some(s) = v.as_str() {
                screenshots.insert(k.clone(), s.to_string());
            }
        }
    }
    Ok((
        desktop,
        mobile,
        reduced,
        console_errors,
        page_errors,
        invisible_focus_stops,
        hover_probe,
        screenshots,
    ))
}

pub fn run_visual_gate(args: &[String]) -> ExitCode {
    if let Some(code) = dmb_gate_base::util::gate_args("visual-gate", args, "dmb gate visual-gate [URL_OR_PATH] [--mode MODE] [--out-dir DIR] [--wait-ms MS] [--metrics-json FILE] [--verify-receipt FILE] [--no-screenshots] [--json]", &["--no-screenshots", "--json"], &["--mode", "--out-dir", "--wait-ms", "--metrics-json", "--verify-receipt"], 1, false, false) { return code; }
    let mut target: Option<String> = None;
    let mut mode = "persuade".to_string();
    let mut out_dir = PathBuf::from(".scratch/ui-gate");
    let mut wait_ms: u64 = 1200;
    let mut as_json = false;
    let mut verify_receipt: Option<PathBuf> = None;
    let mut metrics_json: Option<PathBuf> = None;
    let mut skip_screenshots = false;

    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--mode" if i + 1 < args.len() => {
                mode = args[i + 1].clone();
                i += 2;
            }
            "--out-dir" if i + 1 < args.len() => {
                out_dir = PathBuf::from(&args[i + 1]);
                i += 2;
            }
            "--wait-ms" if i + 1 < args.len() => {
                wait_ms = args[i + 1].parse().unwrap_or(1200);
                i += 2;
            }
            "--metrics-json" if i + 1 < args.len() => {
                metrics_json = Some(PathBuf::from(&args[i + 1]));
                i += 2;
            }
            "--verify-receipt" if i + 1 < args.len() => {
                verify_receipt = Some(PathBuf::from(&args[i + 1]));
                i += 2;
            }
            "--no-screenshots" => {
                skip_screenshots = true;
                i += 1;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            other if !other.starts_with('-') && target.is_none() => {
                target = Some(other.to_string());
                i += 1;
            }
            _ => i += 1,
        }
    }

    if let Some(rp) = verify_receipt {
        let Ok(raw) = fs::read_to_string(&rp) else {
            eprintln!("visual-gate error: cannot read receipt {}", rp.display());
            return ExitCode::from(2);
        };
        let Ok(val) = serde_json::from_str::<Value>(&raw) else {
            eprintln!("visual-gate error: invalid receipt JSON {}", rp.display());
            return ExitCode::from(2);
        };
        let ok = val.get("ok").and_then(Value::as_bool).unwrap_or(false);
        let schema_ok = val.get("schema").and_then(Value::as_str) == Some("deepmodebot.ui-gate-receipt.v1");
        let probe_ok = matches!(
            val.get("probe_source").and_then(Value::as_str),
            Some("metrics-json" | "chrome-cdp")
        ) && validate_measured_probe(&val).is_ok();
        let findings_ok = val
            .get("findings")
            .and_then(Value::as_array)
            .is_some_and(|arr| {
                arr.iter().all(|f| {
                    !matches!(
                        f.get("severity").and_then(Value::as_str),
                        Some("P0" | "P1")
                    )
                })
            });
        let screenshots_ok = val
            .get("screenshots")
            .and_then(Value::as_object)
            .is_some_and(|m| {
                !m.is_empty()
                    && ["desktop_top", "mobile_top"].iter().all(|req| {
                        m.get(*req)
                            .and_then(Value::as_str)
                            .is_some_and(|p| !p.trim().is_empty() && Path::new(p).is_file())
                    })
                    && m.values().all(|v| {
                        v.as_str()
                            .is_some_and(|p| !p.trim().is_empty() && Path::new(p).is_file())
                    })
            });
        let effective_target = target.clone().or_else(|| {
            val.get("target")
                .and_then(Value::as_str)
                .map(str::trim)
                .filter(|s| !s.is_empty())
                .map(String::from)
        });
        let fresh_ok = if let Some(ref t) = effective_target {
            if !t.starts_with("http://") && !t.starts_with("https://") {
                let (_, live_sha) = compute_local_file_hashes(Path::new(t));
                val.get("source_sha256").and_then(Value::as_str) == Some(live_sha.as_str())
            } else {
                true
            }
        } else {
            false
        };
        let valid = ok && schema_ok && probe_ok && findings_ok && screenshots_ok && fresh_ok;
        if as_json {
            println!(
                "{}",
                serde_json::to_string_pretty(&json!({
                    "ok": valid,
                    "schema_ok": schema_ok,
                    "probe_ok": probe_ok,
                    "findings_ok": findings_ok,
                    "screenshots_ok": screenshots_ok,
                    "fresh_ok": fresh_ok,
                    "receipt": val
                }))
                .expect("valid json")
            );
        } else {
            println!(
                "visual-gate verify [{}]: schema_ok={} probe_ok={} findings_ok={} screenshots_ok={} fresh_ok={}",
                if valid { "PASS" } else { "FAIL" },
                schema_ok,
                probe_ok,
                findings_ok,
                screenshots_ok,
                fresh_ok
            );
        }
        return if valid { ExitCode::SUCCESS } else { ExitCode::from(1) };
    }

    let Some(target) = target else {
        eprintln!("visual-gate error: target URL or local HTML path is required");
        return ExitCode::from(2);
    };

    let mut file_hashes = BTreeMap::new();
    let mut source_sha256 = String::new();
    let mut _server: Option<StaticHttpServer> = None;
    let url = if target.starts_with("http://") || target.starts_with("https://") {
        target.clone()
    } else {
        let p = dmb_core::paths::real_path(Path::new(&target));
        if !p.exists() {
            eprintln!("visual-gate error: target does not exist: {}", p.display());
            return ExitCode::from(2);
        }
        let (fh, sha) = compute_local_file_hashes(&p);
        file_hashes = fh;
        source_sha256 = sha;
        if metrics_json.is_some() && !skip_screenshots {
            match start_static_server(&p) {
                Ok(srv) => {
                    let u = srv.url.clone();
                    _server = Some(srv);
                    u
                }
                Err(e) => {
                    eprintln!("visual-gate error: {e}");
                    return ExitCode::from(2);
                }
            }
        } else {
            target.clone()
        }
    };

    let _ = fs::create_dir_all(&out_dir);
    let receipt_path = out_dir.join("ui-gate-receipt.json");

    // Fail closed when no live browser DOM probe metrics JSON was provided.
    let Some(metrics_path) = metrics_json else {
        let msg = "No real browser DOM probe metrics provided. Pass `--metrics-json <file>` captured from a live browser probe (1440x900 desktop, 390x844 mobile, prefers-reduced-motion: reduce) or Chrome CDP session; visual-gate refuses to emit `ok: true` from fabricated dummy metrics.";
        let findings = vec![VisualFinding {
            severity: "P0",
            rule: "visual-gate-no-live-metrics".to_string(),
            message: msg.to_string(),
            evidence: Some(json!({
                "required_flag": "--metrics-json <file>",
                "fix": "Run a live browser DOM probe (Chrome CDP / Playwright / browser relay) to collect real desktop, mobile, and reduced-motion metrics and pass `--metrics-json <file>`."
            })),
        }];
        let mut counts = BTreeMap::new();
        counts.insert("P0", 1usize);
        counts.insert("P1", 0usize);
        counts.insert("P2", 0usize);
        let receipt = json!({
            "schema": "deepmodebot.ui-gate-receipt.v1",
            "timestamp_utc": now_iso8601(),
            "target": target,
            "mode": mode,
            "probe_source": "none",
            "ok": false,
            "counts": counts,
            "findings": findings,
            "source_sha256": source_sha256,
            "file_hashes": file_hashes,
            "screenshots": {},
            "receipt_path": receipt_path.to_string_lossy(),
        });
        let _ = dmb_core::paths::atomic_write_text(
            &receipt_path,
            &serde_json::to_string_pretty(&receipt).expect("valid json"),
        );
        if as_json {
            println!("{}", serde_json::to_string_pretty(&receipt).expect("valid json"));
        } else {
            eprintln!("visual-gate [FAIL] ({mode}): {msg}");
            println!("  receipt: {}", receipt_path.display());
        }
        return ExitCode::from(1);
    };

    let raw_metrics = match fs::read_to_string(&metrics_path) {
        Ok(s) => s,
        Err(e) => {
            eprintln!("visual-gate error: cannot read --metrics-json {}: {e}", metrics_path.display());
            return ExitCode::from(1);
        }
    };
    let probe_val: Value = match serde_json::from_str(&raw_metrics) {
        Ok(v) => v,
        Err(e) => {
            eprintln!("visual-gate error: invalid JSON in --metrics-json {}: {e}", metrics_path.display());
            return ExitCode::from(1);
        }
    };
    let (desktop, mobile, reduced, console_errors, page_errors, invisible_focus_stops, hover_probe, mut screenshots) =
        match validate_measured_probe(&probe_val) {
            Ok(parsed) => parsed,
            Err(e) => {
                eprintln!("visual-gate [FAIL]: {e}");
                return ExitCode::from(1);
            }
        };

    if screenshots.is_empty() && !skip_screenshots {
        if let Some(chrome) = find_chromium_binary() {
            let d_png = out_dir.join("desktop-top.png");
            let m_png = out_dir.join("mobile-top.png");
            if capture_chrome_screenshot(&chrome, &url, &d_png, 1440, 900, wait_ms).is_ok() {
                screenshots.insert("desktop_top".to_string(), d_png.to_string_lossy().into_owned());
            }
            if capture_chrome_screenshot(&chrome, &url, &m_png, 390, 844, wait_ms).is_ok() {
                screenshots.insert("mobile_top".to_string(), m_png.to_string_lossy().into_owned());
            }
        }
    }

    let (ok, counts, findings) = evaluate_visual_metrics(
        &desktop,
        &mobile,
        &reduced,
        &mode,
        &console_errors,
        &page_errors,
        invisible_focus_stops,
        hover_probe.as_ref(),
    );

    let receipt = json!({
        "schema": "deepmodebot.ui-gate-receipt.v1",
        "timestamp_utc": now_iso8601(),
        "target": target,
        "mode": mode,
        "probe_source": "metrics-json",
        "ok": ok,
        "counts": counts,
        "findings": findings,
        "source_sha256": source_sha256,
        "file_hashes": file_hashes,
        "desktop": desktop,
        "mobile": mobile,
        "reduced_motion": reduced,
        "console_errors": console_errors,
        "page_errors": page_errors,
        "invisible_focus_stops": invisible_focus_stops,
        "screenshots": screenshots,
        "receipt_path": receipt_path.to_string_lossy(),
    });
    if let Err(e) = dmb_core::paths::atomic_write_text(
        &receipt_path,
        &serde_json::to_string_pretty(&receipt).expect("valid json"),
    ) {
        eprintln!(
            "visual-gate error: failed to write receipt {}: {e}",
            receipt_path.display()
        );
        return ExitCode::from(1);
    }

    if as_json {
        println!("{}", serde_json::to_string_pretty(&receipt).expect("valid json"));
    } else {
        let status = if ok { "PASS" } else { "FAIL" };
        println!(
            "visual-gate [{}] ({}): P0:{} P1:{} P2:{}",
            status,
            mode,
            counts.get("P0").copied().unwrap_or(0),
            counts.get("P1").copied().unwrap_or(0),
            counts.get("P2").copied().unwrap_or(0),
        );
        for f in &findings {
            println!("  [{}] {}: {}", f.severity, f.rule, f.message);
        }
        println!("  receipt: {}", receipt_path.display());
    }
    if ok {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    }
}

// ============================================================================
// 3. MOTION-DIFF (parity with frontend-ui/scripts/motion_diff.py)
// ============================================================================

#[derive(Clone, Debug, Serialize)]
pub struct MotionWindow {
    pub start_frame: usize,
    pub end_frame: usize,
    pub start_s: f64,
    pub end_s: f64,
    pub duration_s: f64,
    pub peak_s: f64,
    pub easing_family: String,
    #[serde(skip_serializing)]
    pub curve_20: Vec<f64>,
}

#[derive(Clone, Debug, Serialize)]
pub struct MotionDiffReport {
    pub ok: bool,
    pub mode: String,
    pub fps: f64,
    pub offset_s: f64,
    pub timing_errors_s: BTreeMap<String, f64>,
    pub reference: MotionWindow,
    pub candidate: MotionWindow,
    pub activity_curve_rmse: f64,
    pub rest_jitter: f64,
    pub pixel_mismatch: BTreeMap<String, f64>,
    pub failures: Vec<String>,
}

fn round4(v: f64) -> f64 {
    (v * 10_000.0).round() / 10_000.0
}

fn frame_diff_fraction(a: &[u8], b: &[u8], pixel_tol: u8) -> f64 {
    if a.is_empty() || a.len() != b.len() {
        return 1.0;
    }
    let changed = a
        .iter()
        .zip(b.iter())
        .filter(|(&x, &y)| x.abs_diff(y) > pixel_tol)
        .count();
    changed as f64 / a.len() as f64
}

fn activity_series(frames: &[Vec<u8>], pixel_tol: u8) -> Vec<f64> {
    if frames.len() < 2 {
        return Vec::new();
    }
    (1..frames.len())
        .map(|i| frame_diff_fraction(&frames[i - 1], &frames[i], pixel_tol))
        .collect()
}

fn classify_easing(window_activity: &[f64]) -> &'static str {
    let total: f64 = window_activity.iter().sum();
    if window_activity.is_empty() || total <= 1e-9 {
        return "static";
    }
    let n = window_activity.len() as f64;
    let centroid: f64 = window_activity
        .iter()
        .enumerate()
        .map(|(i, &v)| ((i as f64 + 0.5) / n) * v)
        .sum::<f64>()
        / total;
    let peak_idx = window_activity
        .iter()
        .enumerate()
        .max_by(|a, b| a.1.total_cmp(b.1))
        .map(|(i, _)| i)
        .unwrap_or(0);
    let peak_pos = (peak_idx as f64 + 0.5) / n;
    let mean_v = total / n;
    let var = window_activity
        .iter()
        .map(|&v| (v - mean_v).powi(2))
        .sum::<f64>()
        / n;
    let cv = var.sqrt() / mean_v.max(1e-9);
    if cv < 0.22 {
        return "linear";
    }
    if centroid < 0.43 || peak_pos <= 0.30 {
        return "ease-out";
    }
    if centroid > 0.57 || peak_pos >= 0.70 {
        return "ease-in";
    }
    "ease-in-out"
}

fn resample_curve(values: &[f64], bins: usize) -> Vec<f64> {
    let total: f64 = values.iter().sum();
    if values.is_empty() || total <= 1e-9 {
        return vec![0.0; bins];
    }
    let norm: Vec<f64> = values.iter().map(|&v| v / total).collect();
    let n = norm.len();
    let mut out = Vec::with_capacity(bins);
    for b in 0..bins {
        let lo = (b as f64 / bins as f64) * n as f64;
        let hi = ((b + 1) as f64 / bins as f64) * n as f64;
        let mut acc = 0.0;
        let idx_lo = lo.floor() as usize;
        let idx_hi = (hi.ceil() as usize).min(n);
        for idx in idx_lo..idx_hi {
            let overlap = (hi.min(idx as f64 + 1.0) - lo.max(idx as f64)).max(0.0);
            acc += norm[idx] * overlap;
        }
        out.push(acc);
    }
    out
}

fn motion_window(activity: &[f64], fps: f64, noise_floor: f64) -> MotionWindow {
    let active: Vec<usize> = activity
        .iter()
        .enumerate()
        .filter(|(_, &v)| v > noise_floor)
        .map(|(i, _)| i)
        .collect();
    if active.is_empty() {
        return MotionWindow {
            start_frame: 0,
            end_frame: 0,
            start_s: 0.0,
            end_s: 0.0,
            duration_s: 0.0,
            peak_s: 0.0,
            easing_family: "static".to_string(),
            curve_20: vec![0.0; 20],
        };
    }
    let s_idx = active[0];
    let e_idx = *active.last().expect("checked invariant");
    let sub = &activity[s_idx..=e_idx];
    let p_rel = sub
        .iter()
        .enumerate()
        .max_by(|a, b| a.1.total_cmp(b.1))
        .map(|(i, _)| i)
        .unwrap_or(0);
    let p_idx = s_idx + p_rel;
    MotionWindow {
        start_frame: s_idx + 1,
        end_frame: e_idx + 1,
        start_s: round4(s_idx as f64 / fps),
        end_s: round4((e_idx + 1) as f64 / fps),
        duration_s: round4((e_idx - s_idx + 1) as f64 / fps),
        peak_s: round4((p_idx as f64 + 0.5) / fps),
        easing_family: classify_easing(sub).to_string(),
        curve_20: resample_curve(sub, 20),
    }
}

pub fn analyze_frames(
    ref_frames: &[Vec<u8>],
    cand_frames: &[Vec<u8>],
    fps: f64,
    mode: &str,
) -> Result<MotionDiffReport, String> {
    if !fps.is_finite() || fps <= 0.0 {
        return Err(format!("fps must be finite and > 0 (got {fps})"));
    }
    if !matches!(mode, "motion" | "pixel") {
        return Err(format!("invalid mode {mode:?} (expected \"motion\" or \"pixel\")"));
    }
    if ref_frames.len() < 2 || cand_frames.len() < 2 {
        return Err("both clips must contain at least 2 decoded frames".to_string());
    }
    let timing_tol_s = 0.08;
    let curve_rmse_tol = 0.08;
    let rest_tol = 0.005;
    let mean_pixel_tol = 0.02;
    let max_pixel_tol = 0.05;

    let ref_act = activity_series(ref_frames, 6);
    let cand_act = activity_series(cand_frames, 6);
    let ref_win = motion_window(&ref_act, fps, 0.002);
    let cand_win = motion_window(&cand_act, fps, 0.002);

    let offset_s = round4(cand_win.start_s - ref_win.start_s);
    let start_err_s = offset_s.abs();
    let end_err_s = round4((cand_win.end_s - ref_win.end_s).abs());
    let dur_err_s = round4((cand_win.duration_s - ref_win.duration_s).abs());
    let peak_err_s = round4((cand_win.peak_s - ref_win.peak_s).abs());

    let curve_rmse = round4(
        (ref_win
            .curve_20
            .iter()
            .zip(cand_win.curve_20.iter())
            .map(|(a, b)| (a - b).powi(2))
            .sum::<f64>()
            / ref_win.curve_20.len() as f64)
            .sqrt(),
    );

    let shift: isize = if ref_win.start_frame > 0 && cand_win.start_frame > 0 {
        cand_win.start_frame as isize - ref_win.start_frame as isize
    } else {
        0
    };
    let mut aligned_pairs = Vec::new();
    for i in 0..ref_frames.len() {
        let j = i as isize + shift;
        if j >= 0 && (j as usize) < cand_frames.len() {
            aligned_pairs.push((i, j as usize));
        }
    }
    let per_frame_mismatch: Vec<f64> = if aligned_pairs.is_empty() {
        vec![0.0]
    } else {
        aligned_pairs
            .iter()
            .map(|&(i, j)| frame_diff_fraction(&ref_frames[i], &cand_frames[j], 6))
            .collect()
    };
    let rest_indices: Vec<usize> = aligned_pairs
        .iter()
        .enumerate()
        .filter(|(_, &(i, j))| {
            (i == 0 && j == 0)
                || (i > 0
                    && j > 0
                    && i - 1 < ref_act.len()
                    && ref_act[i - 1] <= 0.002
                    && j - 1 < cand_act.len()
                    && cand_act[j - 1] <= 0.002)
        })
        .map(|(k, _)| k)
        .collect();
    let rest_jitter = round4(
        (0..ref_act.len())
            .filter(|&i| ref_act[i] <= 0.002)
            .filter_map(|i| {
                let j = i as isize + shift;
                if j >= 0 && (j as usize) < cand_act.len() {
                    Some(cand_act[j as usize])
                } else {
                    None
                }
            })
            .fold(0.0f64, f64::max),
    );
    let rest_pixel_mismatch = round4(if rest_indices.is_empty() {
        0.0
    } else {
        rest_indices.iter().map(|&k| per_frame_mismatch[k]).sum::<f64>()
            / rest_indices.len() as f64
    });
    let mean_mismatch = round4(
        per_frame_mismatch.iter().sum::<f64>() / per_frame_mismatch.len() as f64,
    );
    let max_mismatch = round4(per_frame_mismatch.iter().copied().fold(0.0f64, f64::max));

    let mut failures = Vec::new();
    if start_err_s > timing_tol_s {
        failures.push(format!(
            "start timing offset {offset_s:+.3}s exceeds ±{timing_tol_s:.2}s"
        ));
    }
    if dur_err_s > timing_tol_s {
        failures.push(format!(
            "duration error {dur_err_s:.3}s exceeds {timing_tol_s:.2}s"
        ));
    }
    if ref_win.easing_family != cand_win.easing_family {
        failures.push(format!(
            "easing family mismatch: ref={} vs cand={}",
            ref_win.easing_family, cand_win.easing_family
        ));
    }
    if curve_rmse > curve_rmse_tol {
        failures.push(format!(
            "activity curve RMSE {curve_rmse:.4} exceeds {curve_rmse_tol:.4}"
        ));
    }
    if rest_jitter > rest_tol {
        failures.push(format!(
            "candidate moves while reference is at rest (jitter={rest_jitter:.4} > {rest_tol:.4})"
        ));
    }
    if mode == "pixel" {
        if rest_pixel_mismatch > rest_tol {
            failures.push(format!(
                "at-rest pixel mismatch {rest_pixel_mismatch:.4} exceeds {rest_tol:.4}"
            ));
        }
        if mean_mismatch > mean_pixel_tol {
            failures.push(format!(
                "mean pixel mismatch {mean_mismatch:.4} exceeds {mean_pixel_tol:.4}"
            ));
        }
        if max_mismatch > max_pixel_tol {
            failures.push(format!(
                "worst-frame pixel mismatch {max_mismatch:.4} exceeds {max_pixel_tol:.4}"
            ));
        }
    }

    let mut timing_errors_s = BTreeMap::new();
    timing_errors_s.insert("start".to_string(), round4(start_err_s));
    timing_errors_s.insert("end".to_string(), end_err_s);
    timing_errors_s.insert("duration".to_string(), dur_err_s);
    timing_errors_s.insert("peak".to_string(), peak_err_s);

    let mut pixel_mismatch = BTreeMap::new();
    pixel_mismatch.insert("rest".to_string(), rest_pixel_mismatch);
    pixel_mismatch.insert("mean".to_string(), mean_mismatch);
    pixel_mismatch.insert("max".to_string(), max_mismatch);

    Ok(MotionDiffReport {
        ok: failures.is_empty(),
        mode: mode.to_string(),
        fps,
        offset_s,
        timing_errors_s,
        reference: ref_win,
        candidate: cand_win,
        activity_curve_rmse: curve_rmse,
        rest_jitter,
        pixel_mismatch,
        failures,
    })
}

fn decode_video_gray(path: &Path, fps: f64, width: usize, height: usize) -> Result<Vec<Vec<u8>>, String> {
    let ffmpeg = which("ffmpeg")
        .ok_or_else(|| "ffmpeg is required on PATH to decode video files".to_string())?;
    let vf = format!("fps={fps},scale={width}:{height}:flags=bilinear,format=gray");
    let mut cmd = new_command(&ffmpeg.to_string_lossy());
    cmd.args([
        "-v",
        "error",
        "-i",
        &path.to_string_lossy(),
        "-vf",
        &vf,
        "-f",
        "rawvideo",
        "-pix_fmt",
        "gray",
        "pipe:1",
    ]);
    let out = cmd.output().map_err(|e| format!("failed to run ffmpeg: {e}"))?;
    if !out.status.success() {
        return Err(format!(
            "ffmpeg failed on {}: {}",
            path.display(),
            String::from_utf8_lossy(&out.stderr).trim()
        ));
    }
    let frame_bytes = width * height;
    let count = out.stdout.len() / frame_bytes;
    Ok((0..count)
        .map(|i| out.stdout[i * frame_bytes..(i + 1) * frame_bytes].to_vec())
        .collect())
}

pub fn run_motion_diff(args: &[String]) -> ExitCode {
    if let Some(code) = dmb_gate_base::util::gate_args("motion-diff", args, "dmb gate motion-diff <REF> <CAND> [--fps FPS] [--mode motion|pixel] [--json]", &["--json"], &["--fps", "--mode"], 2, false, false) { return code; }
    let mut positional: Vec<PathBuf> = Vec::new();
    let mut fps: f64 = 25.0;
    let mut mode = "motion".to_string();
    let mut as_json = false;

    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "--fps" => {
                let Some(raw) = args.get(i + 1) else {
                    eprintln!("motion-diff error: --fps requires a finite number > 0");
                    return ExitCode::from(2);
                };
                match raw.parse::<f64>() {
                    Ok(v) if v.is_finite() && v > 0.0 => fps = v,
                    _ => {
                        eprintln!("motion-diff error: --fps must be finite and > 0 (got {raw:?})");
                        return ExitCode::from(2);
                    }
                }
                i += 2;
            }
            "--mode" => {
                let Some(raw) = args.get(i + 1) else {
                    eprintln!("motion-diff error: --mode requires \"motion\" or \"pixel\"");
                    return ExitCode::from(2);
                };
                mode = raw.clone();
                i += 2;
            }
            "--json" => {
                as_json = true;
                i += 1;
            }
            other if !other.starts_with('-') => {
                positional.push(PathBuf::from(other));
                i += 1;
            }
            _ => i += 1,
        }
    }
    if !fps.is_finite() || fps <= 0.0 {
        eprintln!("motion-diff error: --fps must be finite and > 0 (got {fps})");
        return ExitCode::from(2);
    }
    if !matches!(mode.as_str(), "motion" | "pixel") {
        eprintln!("motion-diff error: invalid --mode {mode:?} (expected \"motion\" or \"pixel\")");
        return ExitCode::from(2);
    }
    if positional.len() < 2 {
        eprintln!("motion-diff error: requires <reference> <candidate> video paths");
        return ExitCode::from(2);
    }
    let ref_frames = match decode_video_gray(&positional[0], fps, 320, 180) {
        Ok(f) => f,
        Err(e) => {
            eprintln!("motion-diff error: {e}");
            return ExitCode::from(2);
        }
    };
    let cand_frames = match decode_video_gray(&positional[1], fps, 320, 180) {
        Ok(f) => f,
        Err(e) => {
            eprintln!("motion-diff error: {e}");
            return ExitCode::from(2);
        }
    };
    let rep = match analyze_frames(&ref_frames, &cand_frames, fps, &mode) {
        Ok(r) => r,
        Err(e) => {
            eprintln!("motion-diff error: {e}");
            return ExitCode::from(2);
        }
    };
    if as_json {
        println!("{}", serde_json::to_string_pretty(&rep).expect("valid json"));
    } else {
        let verdict = if rep.ok { "PASS" } else { "FAIL" };
        println!(
            "motion_diff [{}]: ref={} ({}s) vs cand={} ({}s) · offset={:+.3}s · curve_rmse={:.4}",
            verdict,
            rep.reference.easing_family,
            rep.reference.duration_s,
            rep.candidate.easing_family,
            rep.candidate.duration_s,
            rep.offset_s,
            rep.activity_curve_rmse
        );
        for f in &rep.failures {
            println!("  - {f}");
        }
    }
    if rep.ok {
        ExitCode::SUCCESS
    } else {
        ExitCode::from(1)
    }
}

// Keep TcpStream/Read/Instant imports cleanly used only when needed:
#[allow(dead_code)]
fn _tcp_smoke_guard(_: Option<TcpStream>, _: Option<Instant>) {}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn taste_init_writes_and_validates_taste_and_ux_rules() {
        let repo = dmb_gate_base::testing::TestRepo::new("taste");
        let code = run_taste_init(&[
            "--root".into(),
            repo.0.to_string_lossy().into_owned(),
            "--project".into(),
            "Helios".into(),
            "--web-preset".into(),
            "topo".into(),
            "--mobile-pattern".into(),
            "sheet-drawer".into(),
            "--pov".into(),
            "Precision alpine telemetry workbench.".into(),
        ]);
        assert_eq!(code, ExitCode::SUCCESS);
        assert!(repo.0.join("TASTE.md").is_file());
        assert!(repo.0.join("UX_RULES.md").is_file());
        assert!(check_taste(&repo.0).is_empty());
        // Second call without --force must fail
        let dup = run_taste_init(&["--root".into(), repo.0.to_string_lossy().into_owned()]);
        assert_eq!(dup, ExitCode::from(1));
    }

    #[test]
    fn visual_gate_evaluates_p0_p1_p2_metrics_and_hashes_sources() {
        let desktop = json!({
            "viewport": "1440x900",
            "overflowX": 14,
            "h1SizePx": 20.0,
            "bodySizePx": 16.0,
            "h1ToBodyRatio": 1.25,
            "fonts": ["Inter"],
            "loadedWebfonts": [],
            "transitionAllCount": 2,
            "maxNestedBorderDepth": 3,
            "cls": 0.15,
            "loafMaxBlockingMs": 220,
        });
        let mobile = json!({
            "viewport": "390x844",
            "overflowX": 0,
            "tinyMobileTargets": [{"tag": "button", "w": 18, "h": 18}],
        });
        let reduced = json!({"hiddenTextCount": 1, "hiddenText": [{"tag": "h1", "text": "Hi"}]});
        let (ok, counts, findings) = evaluate_visual_metrics(
            &desktop,
            &mobile,
            &reduced,
            "persuade",
            &["err".into()],
            &[],
            1,
            Some(&json!({"probed": 3, "responsive": 0})),
        );
        assert!(!ok);
        assert!(counts["P0"] >= 1);
        assert!(counts["P1"] >= 6);
        let rules: Vec<&str> = findings.iter().map(|f| f.rule.as_str()).collect();
        assert!(rules.contains(&"desktop-horizontal-overflow"));
        assert!(rules.contains(&"timid-type-hierarchy"));
        assert!(rules.contains(&"generic-unloaded-typography"));
        assert!(rules.contains(&"reduced-motion-hidden-text"));
        assert!(rules.contains(&"desktop-dead-hover-targets"));
    }

    #[test]
    fn motion_diff_classifies_easing_and_catches_timing_mismatch() {
        let mut ref_frames = Vec::new();
        let mut cand_good = Vec::new();
        let mut cand_slow = Vec::new();
        // Ease-out: big jump early, tapering off
        let mut cur = vec![0u8; 100];
        ref_frames.push(cur.clone());
        for step in [50usize, 30, 15, 5, 0, 0] {
            for px in cur.iter_mut().take(step) {
                *px = px.wrapping_add(30);
            }
            ref_frames.push(cur.clone());
        }
        cand_good.extend(ref_frames.iter().cloned());
        // Delayed & linear candidate
        let mut cur2 = vec![0u8; 100];
        for _ in 0..5 {
            cand_slow.push(cur2.clone());
        }
        for _ in 0..8 {
            for px in cur2.iter_mut().take(20) {
                *px = px.wrapping_add(30);
            }
            cand_slow.push(cur2.clone());
        }

        let pass = analyze_frames(&ref_frames, &cand_good, 25.0, "pixel").unwrap();
        assert!(pass.ok, "identical clips should pass: {:?}", pass.failures);
        assert_eq!(pass.reference.easing_family, "ease-out");

        let fail = analyze_frames(&ref_frames, &cand_slow, 25.0, "motion").unwrap();
        assert!(!fail.ok);
        assert!(fail.failures.iter().any(|s| s.contains("easing family mismatch")));
    }

    #[test]
    fn visual_gate_fails_closed_without_metrics_json_and_verifies_real_metrics_json() {
        let repo = dmb_gate_base::testing::TestRepo::new("visual-gate-fail-closed");
        let html = repo.0.join("index.html");
        fs::write(&html, "<!doctype html><html><body><h1>Hello</h1></body></html>\n").unwrap();
        let out_dir = repo.0.join("out");

        // Without --metrics-json, visual-gate MUST fail closed (exit 1) and write ok: false
        let no_metrics = run_visual_gate(&[
            html.to_string_lossy().into_owned(),
            "--out-dir".into(),
            out_dir.to_string_lossy().into_owned(),
        ]);
        assert_eq!(no_metrics, ExitCode::from(1));
        let receipt_path = out_dir.join("ui-gate-receipt.json");
        let r_txt = fs::read_to_string(&receipt_path).unwrap();
        let r_val: Value = serde_json::from_str(&r_txt).unwrap();
        assert_eq!(r_val["ok"], false);
        assert_eq!(r_val["probe_source"], "none");
        assert!(
            r_val["findings"]
                .as_array()
                .unwrap()
                .iter()
                .any(|f| f["rule"] == "visual-gate-no-live-metrics")
        );
        // --verify-receipt must reject the failing / unmeasured receipt
        assert_eq!(
            run_visual_gate(&[
                html.to_string_lossy().into_owned(),
                "--verify-receipt".into(),
                receipt_path.to_string_lossy().into_owned(),
            ]),
            ExitCode::from(1)
        );

        // With valid measured --metrics-json, visual-gate passes and --verify-receipt passes
        let metrics_path = repo.0.join("probe.json");
        let clean_probe = json!({
            "desktop": {
                "viewport": "1440x900",
                "overflowX": 0,
                "bodySizePx": 16.0,
                "h1SizePx": 52.0,
                "h1ToBodyRatio": 3.25,
                "fonts": ["Instrument Serif"],
                "loadedWebfonts": ["Instrument Serif"],
                "maxNestedBorderDepth": 1,
                "transitionAllCount": 0,
                "cls": 0.01,
                "loafMaxBlockingMs": 12
            },
            "mobile": {
                "viewport": "390x844",
                "overflowX": 0,
                "tinyMobileTargets": []
            },
            "reduced_motion": {
                "hiddenTextCount": 0,
                "hiddenText": []
            },
            "console_errors": [],
            "page_errors": [],
            "invisible_focus_stops": 0
        });
        fs::write(&metrics_path, serde_json::to_string_pretty(&clean_probe).unwrap()).unwrap();

        // Receipt with empty screenshots fails --verify-receipt
        let pass_no_shots = run_visual_gate(&[
            html.to_string_lossy().into_owned(),
            "--metrics-json".into(),
            metrics_path.to_string_lossy().into_owned(),
            "--no-screenshots".into(),
            "--out-dir".into(),
            out_dir.to_string_lossy().into_owned(),
        ]);
        assert_eq!(pass_no_shots, ExitCode::SUCCESS);
        assert_eq!(
            run_visual_gate(&[
                html.to_string_lossy().into_owned(),
                "--verify-receipt".into(),
                receipt_path.to_string_lossy().into_owned(),
            ]),
            ExitCode::from(1)
        );

        // With desktop_top and mobile_top screenshots present, --verify-receipt passes
        // both with explicit positional target and falling back to receipt "target"
        let desktop_png = out_dir.join("desktop-top.png");
        let mobile_png = out_dir.join("mobile-top.png");
        fs::write(&desktop_png, b"\x89PNG\r\n\x1a\n").unwrap();
        fs::write(&mobile_png, b"\x89PNG\r\n\x1a\n").unwrap();
        let mut probe_with_shots = clean_probe;
        probe_with_shots["screenshots"] = json!({
            "desktop_top": desktop_png.to_string_lossy(),
            "mobile_top": mobile_png.to_string_lossy(),
        });
        fs::write(&metrics_path, serde_json::to_string_pretty(&probe_with_shots).unwrap()).unwrap();
        let pass = run_visual_gate(&[
            html.to_string_lossy().into_owned(),
            "--metrics-json".into(),
            metrics_path.to_string_lossy().into_owned(),
            "--no-screenshots".into(),
            "--out-dir".into(),
            out_dir.to_string_lossy().into_owned(),
        ]);
        assert_eq!(pass, ExitCode::SUCCESS);
        assert_eq!(
            run_visual_gate(&[
                html.to_string_lossy().into_owned(),
                "--verify-receipt".into(),
                receipt_path.to_string_lossy().into_owned(),
            ]),
            ExitCode::SUCCESS
        );
        assert_eq!(
            run_visual_gate(&[
                "--verify-receipt".into(),
                receipt_path.to_string_lossy().into_owned(),
            ]),
            ExitCode::SUCCESS
        );

        // Editing HTML invalidates receipt freshness even when positional target is omitted
        fs::write(&html, "<!doctype html><html><body><h1>Changed</h1></body></html>\n").unwrap();
        assert_eq!(
            run_visual_gate(&[
                "--verify-receipt".into(),
                receipt_path.to_string_lossy().into_owned(),
            ]),
            ExitCode::from(1)
        );
    }

    #[test]
    fn motion_diff_rejects_invalid_fps_and_mode() {
        let frames = vec![vec![0u8; 16], vec![255u8; 16]];
        assert!(analyze_frames(&frames, &frames, 0.0, "motion").is_err());
        assert!(analyze_frames(&frames, &frames, -25.0, "motion").is_err());
        assert!(analyze_frames(&frames, &frames, f64::NAN, "motion").is_err());
        assert!(analyze_frames(&frames, &frames, f64::INFINITY, "motion").is_err());
        assert!(analyze_frames(&frames, &frames, 25.0, "bogus").is_err());

        for bad_fps in ["0", "-1", "NaN", "inf", "abc"] {
            assert_eq!(
                run_motion_diff(&["a.mp4".into(), "b.mp4".into(), "--fps".into(), bad_fps.into()]),
                ExitCode::from(2),
                "expected exit 2 for --fps {bad_fps}"
            );
        }
        assert_eq!(
            run_motion_diff(&["a.mp4".into(), "b.mp4".into(), "--mode".into(), "invalid".into()]),
            ExitCode::from(2)
        );
    }
}
