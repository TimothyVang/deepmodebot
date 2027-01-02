# Motion vocabulary from reference talks & films

Distilled visual vocabulary from 57 reference talks/clips for prompts and motion reviews. Raw clips: `TimothyVang/frontend:reference/youtube/<id>/clips/`.

## Springs, layout & fluid gestures

- **Framer Motion layout (`5-JIu0u42Jc`):** App-Store card → full-screen shared box; shuffled layout list + gliding accordion siblings; scale-distortion fix for fixed-size child inside resizing box; app icon → full app cross-fade.
- **WWDC18 Fluid Interfaces (`gttSJA-kDmQ`):** elastic overscroll rubber-banding vs hard wall; strobing from large frame jumps fixed with subtle motion blur/stretch; 2-slider spring model (`damping` + `response`); FaceTime PiP snapping to projected momentum corner rather than nearest static corner.
- **WWDC23 Springs (`HaZ2jw9rx9M`):** thrown knob carrying finger velocity via spring vs ease-in-out jerking to a halt; slowed app launch using multiple unsynchronized springs; bounce spectrum (`0` smooth, `0.15` brisk, `0.3` playful, `0.6` excessive).
- **Emil's motion & skills (`ofoVCws7gFs`, `vjP8bNs8aok`, `z3Lo5QT7nME`, `huWl2J4A6FE`):** Dynamic Island pill morph (`Ring → Timer → Silent`) with rolling digits; photo cards stacking into trash; Feedback button morphing into textarea → spinner → confirmation; ease-out vs ease-in exit frozen at 40 ms (80% vs 11% gone); 180 ms vs 400 ms menus; `scale(0.95)` vs `scale(0)` entry; `scale(0.97)` press; instant right-click menus and zero-delay subsequent tooltips; Escape-to-close must stay un-animated (agents fail this unless checked).

## View Transitions, React & scrolling

- **View Transitions & React `<Activity>` (`G9xD6lHgrMM`, `GDkFiog1D1c`, `QA5f2loqtM4`, `UuUAeWpz2NA`):** `<Activity>` keeps hidden sidebar scroll/state and preloads media; `startTransition` + `<ViewTransition>` for theater mode and directional route slides (`nav-forward`/`nav-back`, `3 px` blur, named chrome stays put); fix mid-transition text distortion via `width: fit-content` (or `object-fit: none; object-position: top left`); live video keeps playing by hiding stale old snapshot; grid filter with `linear()` wobble; rapid re-trigger skips on View Transitions → use additive/spring motion when interruptible.
- **Google I/O Web Animations (`UcXWY057YuQ`):** tuned dialog entry/exit + backdrop (`@starting-style` + `allow-discrete`); icon buttons widening to `max-content`; horizontal `<details>` accordion (`interpolate-size`); `view-transition-name: match-element` card reflow; scroll-driven reveals and shrinking header.
- **Scroll UX (`vPb7d28RFNE`):** horizontal card scroller with end-aware buttons, focus-tinted scrollbar, edge fades; `overscroll-behavior-x: contain` blocking back-nav/chaining; Switch-style snap row with pulsing outline and elastic overscroll; staggered load-in via `@starting-style`.

## Motion graphics & beat-synced film grammar

- **Studio reels & director's-brief films (`747ZnEtsRbg`):** hard cuts on 2-/4-beat blocks (120–128 BPM); serif morph + 4-easing dot strip (`snappy`, `default`, `heavy`, `playful`) + radial dot-grid wave; directional whip-pans with heavy motion blur; single-cursor-threaded chapter cards (`1.5–2 s` holds); word-by-word voiceover rise with subtle blur; style-transfer grammar (diagonal pill chips, tilted 3D bar, rolling counters); seamless 120 BPM "one container never cuts" loop (pill → canvas → 5 screens → terminal pill → code → restart); beat-synced title cold opens; continuous-camera no-cut product canvas; measured SFX (click on press, whoosh on morph, thump on logo).
- **10 Motion-Graphics Repos (`aD9X6Lc3dVk`):** Lemo Opuscar isometric explainers + 66 medium styles (paper-cut parallax, ink wash, CRT terminal); Three.js 3D revenue stacks / rotating smartwatch / particle galaxy → text; Blender MCP exploded hardware + misty dolly towers; WebGL2 glass-mosaic tile flip + seamless `#15 UI morph loop`; mascot + animated donut explainer; React Three Rapier rigid-body physics (Jenga, dominoes, Galton board); React Postprocessing (`Bloom`, `DoF`, `Noise`, `ChromaticAberration`); librosa beat-grid HUD (`beat_track` + `onset_detect`); Video ShotCraft 3D coverflow + filmstrip recipes.

## Layout, color, type & UI craft

- **Smart Layouts (`_njUxg5UfR0`):** `:has()` reflowing news grids; `cqw` scaling card thumbnails/titles; container-query collapsing app headers; anchor-reflowing hero from `1500 px` to `400 px`.
- **Refactoring UI (`7Z9rrryIOC4`, `EjEYTRD-W-M`):** brand-tinted greys, removing borders in favor of spacing + small uppercase sidebar labels, overlapping search panel, shadow scales, darker links + lighter icons, merged post actions.
- **OKLCH & Design Tokens (`kfVUlR9BnYQ`, `pQ0asU6mB1I`, `vGfTyHPWZLE`, `u5okJ0VvQwk`):** hue-only rotation keeping equal contrast in OKLCH where HSL fails; `oklch(from …)` deriving card/alert/toast surfaces + borders + text from one seed in light/dark; token remap turning entire multi-platform theme from one variable.
- **Typography (`n0iAYEpU0Fk`):** variable `GRAD` axis compensating light-on-dark ink spread; optical-size (`opsz`) display vs text letterforms; half-leading inflating card gaps.

## Agent UI, libraries & design critique

- **Agent UI patterns (`fmZWvE7yDZo`, `maTp79FD9gI`, `WkBPX-oDMnA`):** Execution Plan card (time/tokens/status chips) + streamed step events + Stop beside composer; reservation booking card vs wall of text; streaming flight cards (skeleton → partial → complete); interactive explain-diff docs + micro-world port cockpit + multiplayer Plan A/B thread.
- **Libraries & anti-slop (`zsCGS-Yzjnw`, `r2P1v64pM28`, `xOO8Wt_i72s`):** restyled shadcn dialog variants (radius/color/serif); Sonner stacking, Vaul drag, cmdk filter, NumberFlow roll vs broken hand-rolls; single standout orb vs glowing grid; Impeccable slop detector + 3-world visual picker; Playwright design-review subagent resizing to `375 px` and grading live UI.
- **Linear, Figma, Notion & systems micro-physics (`icRjQePEa_A`, `5t8dh3DSdBk`, `b00sgRR_Vc0`, `6DSW1rN-ZV4`, `7DN3Ectm6UY`, `XqhduyTnEM8`, `qSQZ8B-2nU0`):**
  - *Linear (`icRjQePEa_A`, menus & controls):* nested `Create related` submenu held open by a diagonal pointer-to-submenu safe triangle; menus scaling down-right vs down-left from trigger origin; sidebar toggle icon morphing open/closed with `Drag to resize / Click to collapse` edge hint; label combobox keeping toggled items stationary until reopen; roving zero-delay tooltips with shorter initial delay on ambiguous icons; hold-`R` push-to-talk restoring video playback vs tap-`R` keeping pause.
  - *Linear (`icRjQePEa_A`, sync & agent diffs):* meeting bullets morphing in place into issues + agent assignment; local-first sync replica vs server-wait diagram; Kanban drop animating only the receiving hidden-column bucket + 3-seed (`Accent`, `Background`, `Contrast`) live theme derivation; sidebar `Agents` status list + inline document diff card + **Guides** thematic diff chapters (`1 of 6`) + `≈ +232 -17` (`Meaningful code` vs `Total`) PR badge.
  - *Figma & Notion (`5t8dh3DSdBk`, `b00sgRR_Vc0`):* selection-over-hover z-order drag + hiding selection bounds during arrow-key nudge; viewport-clamped smart paste; multi-select sub-group alignment; on-canvas AI trigger safe-polygon + overshoot delay; menu arrow autoscroll with bottom padding; `tabular-nums` keeping `9. → 10.` list text and live timers (`7DN3Ectm6UY`) rock-steady; `@`-mention popover staying open across intra-token arrowing; `Enter` flipping to newline inside chat code blocks (`6DSW1rN-ZV4`).
  - *Perceived speed & physicality (`XqhduyTnEM8`, `qSQZ8B-2nU0`):* `400–1000 ms` high-stakes submit spinner floor vs broken 1-frame flash; retrograde-ribbed and goal-gradient progress bars; container-only styling turning 3 words into tabs, segmented controls, tags, or switches in `<100 ms`; OLED `#000000` scroll-smear wiggle test.

## Additional reference clips (motion, AI & UI craft)

- **Motion systems & interactive choreography (`zQPZ2982i78`, `ubK6Q53jKg8`, `v9sUj8rFf7I`, `hCMrEfPG2Yg`, `lbaXnx0KLA8`, `o-zkvb0iFDQ`, `UsMDkEsR-ok`):** physics-based layout transitions, staggered reveal timing, gesture-driven drawers/sheets, and tactile button press curves.
- **Shaders, 3D & spatial UI craft (`mGyyTVk8Ggw`, `Z4aSGCs_O5A`, `qIvsFGvlHdo`, `hRzOnEe65u0`, `MD8VQzvMVek`, `DBhSfROq3wU`, `EDSh-qFHUQA`):** WebGL shader transitions, depth-layered cards, spatial camera easing, and audio-reactive visualizers.
- **Agent surfaces, tool UI & design systems (`K8Fwli2qd9A`, `MZjV27K2KR4`, `loKm4JcT4U4`, `VTfpIT6AKc8`, `qu1jE41O_8o`, `9iJK-Vl6PhE`, `z0TxGngTyU4`):** streaming agent card morphs, approval/diff review states, generative UI containers, and token-driven theming.
