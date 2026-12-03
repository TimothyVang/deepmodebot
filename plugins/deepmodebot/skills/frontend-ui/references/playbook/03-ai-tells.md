## 3. AI tells & mechanically blocked slop -> concrete replacements

Bans without positive targets yield sterile grey wireframes. Pair every blocked AI-slop fingerprint with its positive craft replacement from `00-art-direction.md` and `05b-awwwards-choreography.md`. Items marked **[GATE]** are mechanically blocked by `ui_audit.py`, `dmb-gate ui`, and `visual_gate.py`.

| AI-slop tell (avoid / blocked) | Replace with |
| --- | --- |
| **[GATE]** Buzzword filler copy (`"Elevate your"`, `"Revolutionize"`, `"Seamless experience"`, `"Unlock the power"`, `"Supercharge"`, `"Crafting digital experiences"`, `"Acme"`, dummy Latin text) | Specific domain truth, concrete user outcomes, realistic records, and honest empty/placeholder copy |
| **[GATE]** `bg-clip-text text-transparent` purple/indigo/pink hero gradient text | Crisp high-contrast solid ink (`--fg-primary`) with dramatic display scale (`3×–9×`) and tight tracking (`-0.03em` to `-0.05em`) |
| **[GATE]** Purple/indigo/violet `blur-3xl` radial glow blobs & neon dark voids (`#000000` / `bg-black`) | Tinted OKLCH surfaces (`L 0.12–0.16` dark or `L 0.96–0.985` light) with subtle top-rim light (`inset 0 1px 0 oklch(1 0 0 / 0.07)`) or art-directed photography |
| **[GATE]** Hiding native cursor (`cursor: none` / `cursor-none`) | Preserve the native cursor (19/19 live Awwwards SOTDs keep it); add an optional non-blocking contextual follower only when earned |
| **[GATE]** Clickable `<div onClick>` / `<span onClick>` without keyboard semantics | Native `<button type="button">` or `<a href>` with `:focus-visible` ring and accessible label |
| **[GATE]** Heavy animated element blur (`filter: blur(>=12px)`), `@keyframes` mutating `--custom-prop`, `> 5` static `will-change`, `transition: all`, or layout transitions (`width`/`height`/`top`/`left`) | Compositor-only `transform`, `opacity`, and `clip-path`; promote `will-change` only during active scrub (`data-scrubbing`) |
| **[GATE]** Non-passive `scroll`/`wheel`/`touchmove` listeners or `ScrollTrigger.killAll()` global nuke | `{ passive: true }` listeners, single-RAF `Lenis` + `gsap.ticker`, and component-scoped `gsap.context()` + `ctx.revert()` |
| **[GATE]** Lone `Inter` / `Roboto` / system-font fallback with timid `h1/body` ratio (`< 2.5×` on landings) | Loaded `.woff2` variable display + body + mono pairing verified in `document.fonts` (`h1/body >= 3.0×` Persuade) |
| Default shadcn grays (`bg-zinc-*`, `text-slate-*`), centered hero pill + 3 symmetrical bordered icon-in-circle feature cards | Named OKLCH semantic role tokens (`--bg-surface`, `--fg-muted`) and distinct section families (poster, asymmetric split, editorial index, sticky narrative) |
| Nested bordered cards inside bordered sections (border soup) | Spacing (`24–64 px`), 12-col grid alignment, ground contrast shifts (`2–4%` L), or `1 px` hairlines (`<= 1` bordered depth) |
| Template micro-chrome (`ALL-CAPS` tracked eyebrow above every heading, `A · B · C` meta dots, `→` on every CTA, `01/02/03` fake sequences, em-dash spam) | Sentence-case editorial hierarchy, weight/tone contrast, result-naming CTAs, and deliberate punctuation |
| Bolt-on `opacity: 0; translateY(20px)` fade-up on every section; SSR hero hidden before hydration | Single concept-derived motion verb, LCP-safe `HYDRATED_LATE` reveal guard, and continuous state transitions (`05b-awwwards-choreography.md`) |
| Fake proof (`"Trusted by 10,000+"`, `"99.99% uptime"`, `"Sarah Chan"`, unwired `animate-pulse LIVE` dots) | Real metrics, honest scope, and live-wired `role="status"` indicators |
| Rainbow button clusters or multiple solid primaries per view | One solid primary CTA per view; outline/soft secondary; text-link tertiary; red primary only in destructive confirm |
| Desktop layout squished onto mobile (`390px`) with broken sticky/horizontal overflow | Purpose-built `390px` 4-col mobile composition, `100dvh`, `overflow-x: clip`, inline thumbnails replacing hover previews, `>= 44px` tap targets |

### Removal test (run on every suspect element)

1. Name the element and the exact user job it performs.
2. Mentally delete it from the screenshot. If meaning, state, action, and hierarchy survive (and clarity improves), delete it for real.
3. Never compensate for a deleted gimmick by adding another decoration.
