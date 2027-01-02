package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type TasteWeb struct {
	Key           string
	Title         string
	Canon         string
	DefaultMode   string
	Vibe          string
	Fonts         string
	DefaultAccent string
	CSS           string
}

type TasteMobile struct {
	Key      string
	Title    string
	Nav      string
	Cta      string
	Collapse string
	Motion   string
}

func tasteWeb() []TasteWeb {
	return []TasteWeb{TasteWeb{
		Key:           "hardware",
		Title:         "OPAL HARDWARE (Opal Tadpole x Dieter Rams)",
		Canon:         "Opal Tadpole (2024 Awwwards SOTY, Claudio Guglieri)",
		DefaultMode:   "operate",
		Vibe:          "Anodized machined instrument: matte carbon surfaces, stark white numerals, one surgical Safety Gold or Signal Orange accent, flat hairline tables.",
		Fonts:         "UI: `Geist` or `IBM Plex Sans` | Telemetry/Mono: `IBM Plex Mono` / `JetBrains Mono` (`tabular-nums`)",
		DefaultAccent: "#ffdb01",
		CSS: `:root {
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
}`,
	}, TasteWeb{
		Key:           "topo",
		Title:         "LANDO TOPO (Alabaster Paper x Deep Olive x Acid Lime)",
		Canon:         "Lando Norris (2025 Awwwards SOTY, OFF+BRAND.)",
		DefaultMode:   "persuade",
		Vibe:          "Warm alabaster paper canvas alternating with deep olive-moss contrast bands, heavy tight-tracked industrial grotesk, one surgical Acid Lime accent.",
		Fonts:         "Display: `Schibsted Grotesk` (700-800, -0.045em) + `Source Serif 4` italic accents | Mono: `JetBrains Mono` (`tabular-nums`)",
		DefaultAccent: "#d2ff00",
		CSS: `:root {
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
}`,
	}, TasteWeb{
		Key:           "swiss",
		Title:         "SWISS DOSSIER (Pangram Pangram x Lusion Light)",
		Canon:         "Pangram Pangram (2021 SOTY, Locomotive) & Lusion v3 (2023 SOTY)",
		DefaultMode:   "operate",
		Vibe:          "Museum-grade editorial print on screen: warm archival bone paper, carbon ink, one Electric Cobalt accent, zero decorative cards—pure typography and 1px rules.",
		Fonts:         "Display/UI: `Plus Jakarta Sans` or `IBM Plex Sans` | Mono: `IBM Plex Mono` (`tabular-nums`)",
		DefaultAccent: "#1a2ffb",
		CSS: `:root {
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
}`,
	}, TasteWeb{
		Key:           "monograph",
		Title:         "EDITORIAL MONOGRAPH (High-Contrast Paper & Ink Bands)",
		Canon:         "Pangram Pangram & Awwwards Flagship Monograph Canon",
		DefaultMode:   "persuade",
		Vibe:          "Alternating archival bone and deep ink editorial bands, poster-scale display typography (4.5x-8x), hairline index lists with hover previews, monumental finale footer.",
		Fonts:         "Display: `Syne` or `Cormorant Garamond` | Body: `Plus Jakarta Sans` | Mono: `JetBrains Mono` (`tabular-nums`)",
		DefaultAccent: "#c84b28",
		CSS: `:root {
  --bg-ground:   oklch(0.962 0.008 85);
  --bg-surface:  oklch(0.985 0.005 85);
  --bg-invert:   oklch(0.145 0.008 75);
  --hairline:    oklch(0.18 0.01 75 / 0.14);
  --ink-1:       oklch(0.15 0.01 75);
  --ink-2:       oklch(0.42 0.012 75);
  --accent:      __ACCENT__;
  --accent-ink:  #faf8f4;
  --radius:      2px;
}`,
	}, TasteWeb{
		Key:           "brutalist",
		Title:         "KINETIC CAD BRUTALIST (Igloo Inc. x KPR)",
		Canon:         "Igloo Inc. (2024 SOTY, abeto) & KPR (2022 SOTY, Resn)",
		DefaultMode:   "persuade",
		Vibe:          "Exposed 12-column architectural CAD grid, cold industrial monochrome, sharp 0-2px corners, bracketed index metadata (01 / 06), one Signal Vermilion accent.",
		Fonts:         "Display: `Space Grotesk` or `Archivo Black` (-0.04em) | Mono: `IBM Plex Mono` (`tabular-nums`)",
		DefaultAccent: "#ff3b1d",
		CSS: `:root {
  --bg-ground:   #0d0f13;
  --bg-surface:  #14171e;
  --bg-paper:    #b6bac5;
  --hairline:    rgba(255, 255, 255, 0.14);
  --ink-1:       #f5f6f8;
  --ink-2:       #9aa1b0;
  --accent:      __ACCENT__;
  --accent-ink:  #ffffff;
  --radius:      0px;
}`,
	}, TasteWeb{
		Key:           "atmospheric",
		Title:         "ATMOSPHERIC SHOWCASE (Lusion v3 x Prometheus Fuels)",
		Canon:         "Lusion v3 (2023 SOTY) & Prometheus Fuels (2021 SOTY, Active Theory)",
		DefaultMode:   "persuade",
		Vibe:          "Deep tinted obsidian (never raw #000), sculptural single-source lighting, hardware-gated interactive centerpiece, quiet 2-4 item floating navigation.",
		Fonts:         "Display: `Clash Display` or `Cabinet Grotesk` | Body: `DM Sans` | Mono: `DM Mono` (`tabular-nums`)",
		DefaultAccent: "#1a2ffb",
		CSS: `:root {
  --bg-ground:   oklch(0.125 0.008 265);
  --bg-surface:  oklch(0.165 0.010 265);
  --hairline:    oklch(1 0 0 / 0.09);
  --rim-top:     inset 0 1px 0 oklch(1 0 0 / 0.08);
  --ink-1:       oklch(0.97 0.004 265);
  --ink-2:       oklch(0.70 0.012 265);
  --accent:      __ACCENT__;
  --accent-ink:  #ffffff;
  --radius:      6px;
}`,
	}}
}

func tasteMobile() []TasteMobile {
	return []TasteMobile{TasteMobile{
		Key:      "bottom-tabs",
		Title:    "Bottom Tab Bar + Thumb-Zone Sheets (Daily Apps / Operate)",
		Nav:      "Fixed bottom tab bar (`3-5` primary destinations, `>= 44x44px` tap targets, `padding-bottom: env(safe-area-inset-bottom)`) + compact `<= 52px` top context bar.",
		Cta:      "Primary CTA anchored in lower thumb zone or bottom sheet footer (`Cancel` left, `Verb + Noun` confirm right).",
		Collapse: "Master-detail collapses into crisp list -> pushed detail view with persistent back button; wide tables pin primary identifier column or stack into key-value rows.",
		Motion:   "Native-feel bottom sheets (`Vaul` / critically damped `bounce: 0`), zero hover-only controls, `100dvh` viewport framing.",
	}, TasteMobile{
		Key:      "sheet-drawer",
		Title:    "Compact Header + Full-Height Nav Sheet (Editorial / Persuade)",
		Nav:      "Single compact `<= 54px` top header (wordmark + 1 primary CTA or menu trigger) opening a full-height accessible focus-trapped nav sheet.",
		Cta:      "Hero primary CTA sits comfortably above the fold on `390x844` (`100svh`); secondary sticky CTA bar appears only where it adds clarity without obscuring content.",
		Collapse: "Multi-column editorial splits and horizontal filmstrips collapse to vertical rhythm or native `scroll-snap`; heavy WebGL downgrades to static/2D art with DPR capped at `1`.",
		Motion:   "Scroll-triggered masked reveals with full `prefers-reduced-motion` fallback (`0` hidden text) and touch-friendly tap targets (`>= 44x44px`).",
	}, TasteMobile{
		Key:      "thumb-rail",
		Title:    "Compact Header + Scrollable View Pills + Sticky Bottom Action Bar (Dense Consoles)",
		Nav:      "Compact `<= 52px` top bar with `⌘K`/Search button + horizontally scrollable view switcher pills (`overflow-x: auto`, snap-aligned) + slide-over filter sheet.",
		Cta:      "Single contextual primary CTA pinned in a clean bottom thumb bar (`env(safe-area-inset-bottom)`) whenever an object or unsaved edit is active.",
		Collapse: "Dense telemetry tables keep the identifier column sticky on horizontal scroll with inline Tufte sparkbars; charts collapse into scrollable containers or stacked KPI readouts.",
		Motion:   "Fast `120-220ms` `transform`/`opacity` drawer transitions, zero animation on repeated toggles, `44x44px` minimum tap zones.",
	}}
}

type TasteChoices struct {
	Project      string
	Mode         string
	Pov          string
	ChosenAccent string
	DateStr      string
}

func tasteRender(web TasteWeb, mob TasteMobile, choices TasteChoices) string {
	var modeLabel string
	if choices.Mode == "persuade" {
		modeLabel = "Persuade / Flagship (Awwwards 8.0+ bar)"
	} else {
		modeLabel = "Operate (Daily App / Console)"
	}
	var scaleRule string
	if choices.Mode == "persuade" {
		scaleRule = "`>= 3.5x` hero-to-body ratio"
	} else {
		scaleRule = "`>= 1.5x` heading-to-body hierarchy"
	}
	cssBlock := rt.Replace(web.CSS, "__ACCENT__", choices.ChosenAccent)
	out := ""
	out += ("# TASTE.md — " + choices.Project + " Frontend Design, Motion & Mobile/Web Constitution\n\n")
	out += ("> **Purpose:** Locked visual, motion, and UX constitution for **" + choices.Project + "**, generated after finalizing the user's preferred **Web (`1440×900`)** and **Mobile (`390×844`)** UI/UX direction. Every page, component, and PR must obey this file alongside [UX_RULES.md](UX_RULES.md) (150 binary pass/fail UX rules) before shipping.\n\n")
	out += "---\n\n"
	out += "## 0. Locked Project Preferences (User-Approved)\n\n"
	out += ("- **Project:** `" + choices.Project + "`\n- **Surface Mode:** `" + modeLabel + "`\n- **Point of View (1 sentence):** " + choices.Pov + "\n- **Locked Web Direction (`1440×900`):** `" + web.Key + "` — **" + web.Title + "**\n- **Locked Mobile Direction (`390×844`):** `" + mob.Key + "` — **" + mob.Title + "**\n- **Signature Accent:** `" + choices.ChosenAccent + "` (95% monochrome neutral ground/ink + 1 surgical accent)\n- **Approved On:** `" + choices.DateStr + "`\n\n")
	out += "---\n\n"
	out += "## 1. Vibe-Code Autopsy — Banned Immediately\n\n"
	out += ("| Vibe-Code Tell (BANNED) | Replace With (REQUIRED) |\n| --- | --- |\n| Indigo-slate dark mode (`#131520` / `hue 258`) | Locked neutral surfaces from Section 2 |\n| Rainbow badge soup (5 competing colors) | **95% monochrome + 1 surgical accent (`" + choices.ChosenAccent + "`)** + quiet `6px` status dots |\n| Card-inside-a-card (`border-radius: 12px` everywhere) | Exposed `1px` hairlines, flat ruled rows, whitespace, border depth `<= 1` |\n| Timid type scale (`22px` H1 over `15px` body) | " + scaleRule + " + `11px` uppercase mono specs (`tabular-nums`) |\n| Dead static pages / uniform fade-up spam | Single master clock (`Lenis + GSAP` or `Motion`), masked reveals, `expo.out` settle curves |\n| Fake glow washes & neon gradients | Matte architectural grounds, optical `1px` top-edge rims, real high-DPI captures |\n\n")
	out += "---\n\n"
	out += "## 2. Locked Web Design System (`1440×900`)\n\n"
	out += ("- **Awwwards Reference Canon:** " + web.Canon + " (steal structural grammar, contrast ratio, and motion physics—never copy content).\n- **Visual Character:** " + web.Vibe + "\n- **Typography:** " + web.Fonts + "\n- **Grid & Border Discipline:** 12-column desktop alignment, max `1` border depth per region, zero repeated section layout families on a page.\n\n")
	out += ("```css\n" + cssBlock + "\n```\n\n")
	out += "---\n\n"
	out += "## 3. Locked Mobile Design System (`390×844`)\n\n"
	out += ("- **Pattern:** **" + mob.Title + "**\n- **Navigation:** " + mob.Nav + "\n- **Thumb-Zone Primary CTA:** " + mob.Cta + "\n- **Responsive Collapse:** " + mob.Collapse + "\n- **Mobile Motion & Viewport:** " + mob.Motion + " Always use `100dvh`/`100svh`, `overflow-x: clip`, and `env(safe-area-inset-*)`; zero horizontal overflow and zero hover-only critical state.\n\n")
	out += "---\n\n"
	out += "## 4. Motion Choreography & Single-Clock Physics\n\n"
	out += "- **Operate UI:** `120-240ms`, `cubic-bezier(0.16, 1, 0.3, 1)`, exits ~20% faster than enters, `bounce: 0`, zero animation on `⌘K`/`Esc`/100+/day actions.\n- **Persuade / Flagship:** Single master RAF ticker (`Lenis autoRaf: false` synced inside `gsap.ticker` with `lagSmoothing(0)`), masked line-by-line headline reveals, scroll-scrubbed SVG blueprint draws, exposed index bars with `1px` hairline wipes.\n- **Safety:** Animate `transform` and `opacity` only (never `transition: all`); full `@media (prefers-reduced-motion: reduce)` support leaving `0` hidden text.\n\n"
	out += "---\n\n"
	out += "## 5. Non-Vibe-Coded Data Visualization Constitution\n\n"
	out += ("1. **Orthogonal Schematics & Matrices (FT Visual Vocabulary):** Use Manhattan-routed orthogonal SVG swimlanes for `<= 25` entities and Coverage/Adjacency Matrices for many × many comparisons—never spider-web hairballs.\n2. **Dim Healthy, Spotlight Signal (NYT Graphics):** Default non-selected marks to quiet monochrome (`opacity: 0.22-0.35`); illuminate only the focal node and its active path in `" + choices.ChosenAccent + "`.\n3. **Maximize Data-Ink & Direct Labeling (Edward Tufte):** Kill legends, vertical gridlines, drop shadows, 3D tilts, and neon gradients; print direct `tabular-nums` values beside marks; use log-scale Cleveland dot plots for skewed distributions and inline micro-bars in tables.\n4. **Temporal Scrubbing (The Pudding):** Provide clickable step rails or time scrubbers for chronological flows.\n5. **Preferred Open-Source Stack:** `d3/d3` or `airbnb/visx`, `observablehq/plot`, `jacomyal/sigma.js` (10k+ WebGL), `apache/echarts` (monochrome canvas).\n\n")
	out += "---\n\n"
	out += `## 6. Hard Pre-Ship Taste Gate (Mandatory Before Saying "Done")

`
	out += ("1. **Color Discipline:** `<= 1` brand accent (`" + choices.ChosenAccent + "`) + quiet semantic dots; 95% monochrome ground/ink.\n2. **Border Budget:** Zero nested bordered cards (`depth <= 1`).\n3. **Typography Contrast:** " + scaleRule + "; `font-variant-numeric: tabular-nums` on every metric and table column.\n4. **Zero AI Cliché Copy or Icons:** Specific domain nouns, `Verb + Noun` CTAs, zero hype adjectives or decorative Sparkle/Shield icons.\n5. **UX & Accessibility Floor:** All 150 rules in [UX_RULES.md](UX_RULES.md), WCAG AA contrast, `:focus-visible`, `>= 44x44px` mobile touch targets, `0` overflow at `1440×900` and `390×844`, `prefers-reduced-motion` safe.\n6. **Fail-Closed Verification:** Pass `dmb-gate ui --fail-on-p1` (`0 P0/P1`), run `dmb-gate visual-gate` (`contact-sheet.png` + fresh content-hashed `.scratch/ui-gate/ui-gate-receipt.json`), and complete a blind Round 2 critique before shipping.\n")
	return out
}

func tasteFile(h *Host, root string, paths []string) *string {
	for _, rel := range paths {
		path := nativeJoin(root, rel)
		if f2pRegular(h, path) {
			return new(path)
		}
	}
	return nil
}

func checkTaste(h *Host, root string) []string {
	var errorsValue []string
	if found := tasteFile(h, root, []string{"TASTE.md", ".deepmodebot/taste.md", "docs/TASTE.md"}); found != nil {
		text, _ := h.Fs.ReadText(*found)
		name, err := rt.FileNameIn(rt.HostFlavor(), *found)
		if err != nil {
			name = "TASTE.md"
		}
		for _, mark := range []string{"<project-name>", "<one-sentence-pov>", "<web-preset>", "<mobile-pattern>", "<YYYY-MM-DD>"} {
			if strings.Contains(text, mark) {
				errorsValue = append(errorsValue, name+" still contains unfilled template placeholders.")
				break
			}
		}
		if !strings.Contains(text, "1440") || !strings.Contains(text, "Web") {
			errorsValue = append(errorsValue, name+" is missing a locked Web (1440x900) design section.")
		}
		if !strings.Contains(text, "390") || !strings.Contains(text, "Mobile") {
			errorsValue = append(errorsValue, name+" is missing a locked Mobile (390x844) design section.")
		}
	} else {
		errorsValue = append(errorsValue, "Missing TASTE.md (finalize Web + Mobile UI/UX preferences and run `dmb-gate taste-init`).")
	}
	if tasteFile(h, root, []string{"UX_RULES.md", "docs/UX_RULES.md"}) == nil {
		errorsValue = append(errorsValue, "Missing UX_RULES.md (install via `dmb-gate taste-init` so AGENTS.md enforces the 150 UX rules).")
	}
	return errorsValue
}

func tasteList(json bool) string {
	var web []string
	var mobile []string
	for _, w := range tasteWeb() {
		if json {
			web = append(web, "\""+w.Key+`":{"canon":`+jsonx.Encode(w.Canon)+`,"default_accent":"`+w.DefaultAccent+`","default_mode":"`+w.DefaultMode+`","title":`+jsonx.Encode(w.Title)+"}")
		} else {
			web = append(web, "  - "+padField(w.Key, 12)+" ["+w.DefaultMode+"] "+w.Title+" (accent "+w.DefaultAccent+")")
		}
	}
	for _, m := range tasteMobile() {
		if json {
			mobile = append(mobile, "\""+m.Key+`":{"nav":`+jsonx.Encode(m.Nav)+",\"title\":"+jsonx.Encode(m.Title)+"}")
		} else {
			mobile = append(mobile, "  - "+padField(m.Key, 12)+" "+m.Title)
		}
	}
	if json {
		rt.Sort(web)
		rt.Sort(mobile)
		return prettyJSON("{\"mobile_patterns\":{" + strings.Join(mobile, ",") + "},\"web_presets\":{" + strings.Join(web, ",") + "}}")
	}
	return "Web Presets (1440x900):\n" + strings.Join(web, "\n") + "\n\nMobile Patterns (390x844):\n" + strings.Join(mobile, "\n")
}

func tasteCheckCLI(h *Host, root string, json bool) (byte, error) {
	errorsValue := checkTaste(h, root)
	ok := len(errorsValue) == 0
	if json {
		report := prettyJSON("{\"errors\":" + jsonx.Encode(errorsValue) + ",\"ok\":" + strconv.FormatBool(ok) + "}")
		if err := h.Stdio.Write([]byte(report + "\n")); err != nil {
			return 0, err
		}
	} else if ok {
		if err := h.Stdio.Write([]byte("OK: TASTE.md and UX_RULES.md are locked and valid.\n")); err != nil {
			return 0, err
		}
	} else {
		for _, e := range errorsValue {
			h.Stdio.Eprintln("FAIL: " + e)
		}
	}
	if ok {
		return 0, nil
	}
	return 1, nil
}

func tasteWrite(h *Host, root string, file, text string) bool {
	if err := boardReplace(h, nativeJoin(root, file), text, 384); err != nil {
		failure := err.(sys.IoError)
		h.Stdio.Eprintln("ERROR: failed to write " + file + ": " + gateMapError(failure.Kind))
		return false
	}
	return true
}

func tastePresets(h *Host, webKey, mobKey string) *rt.Tuple2[TasteWeb, TasteMobile] {
	var chosenWeb *TasteWeb
	var chosenMob *TasteMobile
	for _, w := range tasteWeb() {
		if w.Key == webKey {
			chosenWeb = new(w)
			break
		}
	}
	for _, m := range tasteMobile() {
		if m.Key == mobKey {
			chosenMob = new(m)
			break
		}
	}
	if chosenWeb == nil {
		h.Stdio.Eprintln("ERROR: unknown --web-preset '" + webKey + "'")
		return nil
	}
	web := *chosenWeb
	if chosenMob == nil {
		h.Stdio.Eprintln("ERROR: unknown --mobile-pattern '" + mobKey + "'")
		return nil
	}
	mob := *chosenMob
	return new(rt.Tuple2[TasteWeb, TasteMobile]{A: web, B: mob})
}

func tasteCLI(h *Host, args []string) (byte, error) {
	action, _ := rt.At(args, 0)
	var opts []string
	if action == "init" || action == "check" {
		opts = slices.Clone(args[1:len(args)])
	} else {
		opts = slices.Clone(args)
	}
	usage := "[init|check] [--root DIR] [--project NAME] [--mode MODE] [--web-preset PRESET] [--mobile-pattern PATTERN] [--pov TEXT] [--accent COLOR] [--approved-on DATE] [--no-ux-rules] [--force] [--list-presets] [--json]"
	flags := []string{"--no-ux-rules", "--force", "--list-presets", "--json"}
	values := []string{"--root", "--project", "--mode", "--web-preset", "--mobile-pattern", "--pov", "--accent", "--approved-on"}
	v, err := gateUsage(h, "taste-init", opts, usage, flags, values)
	if err != nil {
		return 0, err
	}
	if v != nil {
		return *v, nil
	}
	json := slices.Contains(opts, "--json")
	if slices.Contains(opts, "--list-presets") {
		if err := h.Stdio.Write([]byte(tasteList(json) + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	var settings rt.Map[string, string]
	for i := range len(opts) {
		if slices.Contains(values, opts[i]) {
			settings.Insert(opts[i], opts[i+1])
		}
	}
	dir, ok2 := settings.Get("--root")
	if !ok2 {
		dir = "."
	}
	root, err := realPath(h, dir)
	if err != nil {
		root = dir
	}
	if action == "check" {
		v2, err := tasteCheckCLI(h, root, json)
		if err != nil {
			return 0, err
		}
		return v2, nil
	}
	if err := h.Fs.MakeDirAll(root); err != nil {
		failure := err.(sys.IoError)
		h.Stdio.Eprintln("ERROR: cannot create " + root + ": " + gateMapError(failure.Kind))
		return 1, nil
	}
	webKey, ok3 := settings.Get("--web-preset")
	if !ok3 {
		webKey = "hardware"
	}
	return tasteInit(h, opts, json, settings, root, webKey)
}

func tasteInit(h *Host, opts []string, json bool, settings rt.Map[string, string], root, webKey string) (byte, error) {
	mobKey, ok4 := settings.Get("--mobile-pattern")
	if !ok4 {
		mobKey = "bottom-tabs"
	}
	found := tastePresets(h, webKey, mobKey)
	if found == nil {
		return 2, nil
	}
	v3, _ := settings.Get("--project")
	project := rt.Trim(v3)
	if project == "" {
		v4, err := rt.FileNameIn(rt.HostFlavor(), root)
		if err != nil {
			v4 = "app"
		}
		project = v4
	}
	mode, ok6 := settings.Get("--mode")
	if !ok6 {
		mode = found.A.DefaultMode
	}
	v5, _ := settings.Get("--pov")
	pov := rt.Trim(v5)
	if pov == "" {
		pov = project + " pairs " + found.A.Title + " web craft with " + found.B.Title + " mobile ergonomics."
	}
	v6, _ := settings.Get("--accent")
	accent := rt.Trim(v6)
	if accent == "" {
		accent = found.A.DefaultAccent
	}
	v7, _ := settings.Get("--approved-on")
	date := rt.Trim(v7)
	if date == "" {
		date = cqIso(h)[:10]
	}
	force := slices.Contains(opts, "--force")
	path := nativeJoin(root, "TASTE.md")
	if !force {
		v8, _ := h.Fs.Exists(path)
		if v8 {
			h.Stdio.Eprintln("ERROR: " + path + " already exists (pass --force to overwrite).")
			return 1, nil
		}
	}
	if !tasteWrite(h, root, "TASTE.md", tasteRender(found.A, found.B, TasteChoices{Project: project, Mode: mode, Pov: pov, ChosenAccent: accent, DateStr: date})) {
		return 1, nil
	}
	written := []string{"TASTE.md"}
	if !slices.Contains(opts, "--no-ux-rules") {
		ok10 := force
		if !ok10 {
			v9, _ := h.Fs.Exists(nativeJoin(root, "UX_RULES.md"))
			ok10 = !v9
		}
		if ok10 {
			if !tasteWrite(h, root, "UX_RULES.md", tasteUx) {
				return 1, nil
			}
			written = append(written, "UX_RULES.md")
		}
	}
	if json {
		result := prettyJSON(`{"mobile_pattern":"` + mobKey + `","mode":` + jsonx.Encode(mode) + `,"ok":true,"root":` + jsonx.Encode(root) + `,"web_preset":"` + webKey + `","written":` + jsonx.Encode(written) + "}")
		if err := h.Stdio.Write([]byte(result + "\n")); err != nil {
			return 0, err
		}
	} else if err := h.Stdio.Write([]byte("Locked " + strings.Join(written, ", ") + " in " + root + " (web=" + webKey + ", mobile=" + mobKey + ", mode=" + mode + ").\nNext: run `dmb-gate agents build --root .` so AGENTS.md enforces TASTE.md and UX_RULES.md.\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
