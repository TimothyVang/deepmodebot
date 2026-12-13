---
name: frontend-ui
description: "UI/UX and Awwwards-caliber frontend rules and gates: per-project Web+Mobile TASTE.md constitution, 150 binary UX_RULES.md laws, Operate vs Persuade/Flagship craft, OKLCH color, kinetic typography, single-RAF scroll choreography, hardware-gated WebGL, a11y, agent/chat UI, and fail-closed static + Playwright visual/runtime audits."
metadata:
  as-of: "2026-12-02"
---

# Frontend UI/UX & Awwwards Flagship Rules

Explore the project first (`package.json`, existing components, tokens), then load the routed `references/` file below. Everything in this skill is self-contained inside deepmodebot.

## Core principles

- **Choose Surface Mode & Bar first:**
  - **Operate** (apps, dashboards, settings, agent consoles): precision, speed, hierarchy, and restraint (`05-motion.md`, starter kits in `assets/themes/`).
  - **Persuade / Flagship** (portfolios, landings, brand/product launches, scrollytelling): **Awwwards 8.0+ bar** (Design 40%, Usability 30%, Creativity 20%, Content 10% + 6 Developer areas) using `05b-awwwards-choreography.md` and `awwwards-teardowns.md`.
- **Finalize Web (`1440×900`) + Mobile (`390×844`) preferences & lock `TASTE.md` + `UX_RULES.md` before coding UI:** Present 2–3 Web presets and Mobile nav patterns (`dmb gate taste-init --list-presets`). Once the user picks their preferred Web + Mobile UI/UX design, run `dmb gate taste-init` to generate project-specific `TASTE.md` + `UX_RULES.md` (or write `DESIGN.md`), then run `dmb gate agents build .` so `AGENTS.md` enforces them. Active guards block new/rewritten entry pages until `TASTE.md` or `DESIGN.md` exists.
- **Defaults are tells; bans are enforced defaults:** Explicit brief words documented in `TASTE.md` / `DESIGN.md` override stylistic tells, never `UX_RULES.md` ergonomics, accessibility, or runtime perf floors.

## Always apply

- **Art direction & typography:** Pick one archetype from `00-art-direction.md`. Pair an expressive loaded `.woff2`/variable display font with a disciplined body/mono font (never lone `Inter`/system fallback). Target `h1/body >= 1.5×` (Operate) or `>= 3.0×` (Persuade, tight `0.85–0.98` display leading, `-0.03em` to `-0.05em` tracking). Defer `SplitText` until `document.fonts.ready`.
- **Layout & border budget:** Use 12-col desktop (`1440px`) / 4-col mobile (`390px`) alignment and `100svh`/`100dvh` (`overflow-x: clip`, never `width: 100vw`). Never repeat a section layout family twice on a page. Keep `<= 1` bordered container depth per region; separate groups with `24–64 px` spacing, ground shifts, or `1 px` hairlines.
- **Lighting & optical craft:** Dark surfaces get top-edge light (`inset 0 1px 0 oklch(1 0 0 / 0.07)`); light surfaces get soft OKLCH ambient shadows; never `#000000`/`bg-black`. Enforce optical craft (`text-box: trim-both cap alphabetic`, exact concentric radii, no near-tangents) per `06b-media-icons-charts.md` and `06c-product-shots-craft.md`.
- **OKLCH color & hierarchy:** Brand-tinted OKLCH neutrals, semantic role tokens only (no raw `bg-zinc-*` or raw hex), equal-L/C status colors, `color-mix(in oklab, ...)` derivations, one solid primary CTA per view, `@container` over viewport breakpoints.
- **Motion & WebGL craft:**
  - **Operate UI (`05-motion.md`):** `ease-out` enter/exit, `ease-in-out` moves, never `ease-in`; springs (`visualDuration` + `bounce <= 0.4`); `100–300 ms`; `scale(0.95)` enter (never `scale(0)`); trigger-directional `transform-origin`; zero animation on `⌘K`/Escape/100+/day actions.
  - **Persuade / Flagship (`05b-awwwards-choreography.md`):** single ordered RAF clock (`Lenis autoRaf: false` + `Tempus` / `gsap.ticker` with `lagSmoothing(0)`); one concept-derived motion verb; LCP-safe `HYDRATED_LATE` reveals; `gsap.quickTo` pointer micro-verbs (never `setState` on `mousemove`, never `cursor: none`); `gsap.context()` cleanup (never `ScrollTrigger.killAll()`); hardware-gated render-on-demand WebGL (persistent root canvas, SwiftShader/touch/reduced-motion rejection, mobile DPR=1 cap, `webglcontextlost` recovery).
  - **Motion graphics video (`skill://motion-graphics`, `05a-motion-graphics.md`):** lock `STORYBOARD.md`, pure `f(t)` (`dmb gate motion`), holds `0.3s/word + 0.5s`, beat cuts, `-14 LUFS`, real UI only.
- **Specialists & Agent UI:** `Sonner`, `Vaul`, `cmdk`, `NumberFlow`, `input-otp`, `Virtuoso`, `dnd kit`, `motion`, `recharts`, `zustand`, `cva + clsx`, `next-themes`. For agent chat: `MessageScroller`, `Message` + `Bubble`, one `TraceLine` per action inside `Trace`, state-matched verbs (`Running` -> `Ran` / `Failed to run`), risk-tiered approval prompts outside the trace, persistent `Stop` beside live steering `Send`, `Streamdown`.
- **Copy & quality floor:** Specific domain copy (zero AI buzzwords like `"elevate"`, `"revolutionize"`, `"seamless"`), sentence case, result-naming CTAs, actionable errors. Responsive `1440` & `390 px` (`0` overflow), `:focus-visible`, WCAG AA, non-circular checkboxes, labeled icon buttons (zero `<div onClick>` without role/tabIndex), `tabular-nums` on metrics, `44 px` touch targets, `prefers-reduced-motion` leaves `0` hidden text.
- **Fail-closed 2-round gate (never ship round 1):**
  1. Run `dmb gate ui <target> --fail-on-p1` -> must exit `0`.
  2. Run `dmb gate visual-gate <url-or-dir> --mode <operate|persuade> --out-dir .scratch/ui-gate` -> verifies `1440×900`, `390×844`, `prefers-reduced-motion`, loaded fonts, scale ratio, live hover probes, contrast, overflow, Tab focus, LoAF/CLS/non-passive listeners, and emits `contact-sheet.png` + content-hashed `ui-gate-receipt.json` (exit `0`).
  3. Pass *only* `TASTE.md` (or `DESIGN.md`), `contact-sheet.png`, and `ui-gate-receipt.json` to a blind clean-context critic scoring `02-review-rubric.md` (Awwwards 40/30/20/10 bar `>= 8.0/10` on Persuade). Fix all top findings and re-run `dmb gate visual-gate`.

## Route by task

| Task | Read |
| --- | --- |
| Per-project `TASTE.md` (Web + Mobile lock), Vibe-Code Autopsy, Tufte/FT data viz | `references/playbook/00a-taste-constitution.md`, `dmb gate taste-init`, `assets/templates/TASTE.md` |
| 150 binary pass/fail UX rules (IA, Fitts's Law, forms, tables, AI ops, mobile/a11y) | `references/playbook/10-ux-rules.md`, `assets/templates/UX_RULES.md` |
| Static UI craft findings, priorities, project markers and upstream sources | `references/playbook/ui-craft-gates.md`; for video findings see `skill://motion-graphics/references/motion-craft-gates.md` |
| Art direction, `DESIGN.md`, archetypes, starter CSS kits | `references/playbook/00-art-direction.md`, `assets/themes/awwwards-monograph.css`, `assets/themes/awwwards-brutalist.css`, `assets/themes/layouts.css`, `references/playbook/06-typography-layout.md`, `references/playbook/06a-color.md` |
| Awwwards choreography, Lenis/GSAP single-RAF, WebGL gating | `references/playbook/05b-awwwards-choreography.md`, `references/patterns/awwwards-teardowns.md` |
| Icons, imagery, SVG restraint & data visualization | `references/playbook/06b-media-icons-charts.md` |
| Product UI shots, hero framing, optical craft & fault fixes | `references/playbook/06c-product-shots-craft.md` |
| Full workflow, Awwwards Jury rubric, blocked AI-slop tells | `references/playbook/01-workflow.md`, `references/playbook/02-review-rubric.md`, `references/playbook/03-ai-tells.md` |
| Component picks, shadcn theming, specialist behavior | `references/playbook/04-components.md`, `references/patterns/live-demos.md` |
| Chat, agent activity, tool calls, A2UI v1.0, approvals | `references/playbook/04a-agent-ui.md`, `skill://deepmodebot/references/techniques/gen-ui.md` |
| Shipped app layouts & component selection matrix | `references/patterns/mobbin-shipped-apps.md`, `references/patterns/pinterest-patterns.md` |
| Operate UI motion, gestures, perf, motion vocabulary | `references/playbook/05-motion.md`, `references/patterns/mobbin-animations.md`, `references/patterns/pinterest-animations.md`, `references/patterns/motion-clips.md` |
| Motion graphics, launch/promo video, Remotion/HyperFrames, 3D/physics/beat-sync | `skill://motion-graphics`, `references/playbook/05a-motion-graphics.md`, `references/patterns/motion-graphics.md`, `skill://deepmodebot/references/techniques/video-forensics.md` |
| Copy, microcopy, CTAs, errors | `references/playbook/07-copy.md` |
| Accessibility, ARIA, forms, mobile baseline, edge cases | `references/playbook/08-quality-floor.md`, `references/playbook/02-review-rubric.md` |
| Steering UI agents and revision passes | `references/playbook/09-steering-agents.md`, `references/playbook/01-workflow.md` |
