# UX_RULES.md — 150 Enforceable UX Rules

> **How to use this file:** Review the 150 numbered design rules across web (`1440×900`) and mobile (`390×844`), recording each distinct rule once as pass, fail, or not applicable with evidence; overlapping observations do not earn duplicate scores. Pair with [TASTE.md](TASTE.md) for visual tokens, typography, and motion. These are human-review criteria, not 150 automated detectors.

> Run `dmb gate ui <target>` and, for video, `dmb gate motion`. Every finding in `skill://frontend-ui/references/playbook/ui-craft-gates.md` and `skill://motion-graphics/references/motion-craft-gates.md` blocks by default. Use `dmb gate visual-gate <url-or-dir> --mode <operate|persuade> --out-dir .scratch/ui-gate` for rendered evidence. Dependency markers do not prove tests or monitoring run; static checks do not establish WCAG conformance.

---

## 01 · Information Architecture & Mental Models (001–015)

1. **One primary job per screen:** Every view answers one question (*Triage*, *Create*, *Approve*, *Inspect*, or *Configure*). If a screen tries to serve 3 jobs at once, split it into tabs or dedicated routes.
2. **Pass the 3-second test:** A first-time user must be able to state *where they are*, *what is happening*, and *what to click next* within 3 seconds without scrolling.
3. **Cap top-level navigation at 4–6 items:** Group secondary admin/config pages under a single `Settings` or `More` menu instead of crowding the top bar with 12 tabs. On `390px` mobile, cap bottom tabs at `3–5` items.
4. **Organize by user nouns, not backend internals:** Name tabs after what users think about (`Orders`, `Incidents`, `Deployments`, `Approvals`), never internal engine acronyms or database table names.
5. **Maintain persistent spatial orientation:** Keep the primary nav rail/bar and top header anchored in the same coordinates across every view so users build instant muscle memory.
6. **Always show active location:** Highlight the current nav tab, active list row, and breadcrumb (`Workspace / Project / Item`) with clear contrast—never make users guess which item an inspector belongs to.
7. **Prefer Master-Detail over page-hopping (desktop):** Put the selectable list on the left and the live detail inspector on the right so users scan 20+ items without losing scroll position. Collapse cleanly to list -> detail view on `390px` mobile.
8. **Reserve full modals for blocking decisions only:** Never trap a read-only detail view or multi-step workflow inside a centered modal; use a slide-over drawer, bottom sheet (mobile), or split pane so context stays visible.
9. **Keep URL state shareable and back-button safe:** Active tab, selected item ID, and search filters belong in the URL (query/hash) so `Back`, `Refresh`, and link-sharing never drop the user back to square one.
10. **Place the highest-urgency item above the fold:** Items needing a human decision (`Pending approvals`, `Critical alerts`, `Failed jobs`) appear first—never buried below healthy vanity stats or promo banners.
11. **Eliminate duplicate entry points on one screen:** Never place 2–3 separate search bars or prompt inputs on the same view; unify into one obvious input scoped by a selector or `⌘K`.
12. **Group by workflow cadence:** Separate *every-minute operational actions* (Triage, Reply, Approve) from *once-a-month admin setup* (SSO, API keys, Billing, Certificates).
13. **Show object relationships inline:** If an event references `api-prod-01` and `Order #4821`, make both direct clickable links that jump straight to those records—never force copy-paste into another tab.
14. **Never hide critical state behind hover-only interactions:** Hover may reveal quick secondary actions on desktop, never essential status, timestamps, or required controls (and hover does not exist on touch devices).
15. **Match real-world sequence left-to-right / top-to-bottom:** Order multi-stage pipelines strictly chronologically (`Ingest → Verify → Review → Publish → Archive`) so eye flow mirrors causal flow.

---

## 02 · Button Placement, Hierarchy & Spatial Locality (016–030)

16. **Strictly one primary CTA per view:** Only **one** button on screen may wear the solid brand accent. Every competing action steps down to outline, tonal, or ghost styling.
17. **Put the primary object CTA top-right of the object header (desktop) and in the thumb zone (mobile):** Align the #1 action (`Approve`, `Deploy`, `Create`) across from the item title on desktop; pin it cleanly in the bottom thumb zone or sticky action bar on `390px` mobile.
18. **Keep global utilities top-right of the shell bar:** Place quiet utilities (Docs, Theme toggle, Notifications, Profile) in the far top-right corner of the global header; never put workflow submit buttons there.
19. **Put view switchers top-left or directly below the page title:** Primary navigation and sub-tabs anchor left beside the brand or title, matching natural F-pattern scanning.
20. **Place actions directly next to the data they affect (Fitts's Law):** An action that mutates a record lives *on* that record's header, row, or inspector, never 900px away in an unrelated sidebar footer.
21. **Order dialog/drawer footers consistently (`Cancel` left, `Confirm` right):** Always place the safe escape (`Cancel`) to the left as a ghost/outline button and the committing **`Verb + Noun`** CTA on the far right.
22. **Isolate destructive buttons spatially:** Separate `Delete`, `Stop`, `Revoke`, or `Terminate` from safe actions with whitespace, a hairline divider, or an overflow menu (`⋯`) so misclicks cannot cause damage.
23. **Never put `Reset` or `Clear all` beside `Submit`:** Destructive form resets belong far away from primary submit buttons (or omitted entirely when unnecessary).
24. **Keep button widths proportional to their label:** Avoid stretching single buttons across 100% of a wide desktop column; full-width buttons belong inside narrow sidebars (`<= 300px`) or mobile bottom sheets.
25. **Pair icon-only buttons with crisp tooltips and `aria-label`:** Never ship mystery-meat icons; if an icon is not universally understood (`×`, search, `⋯`), add a visible 1–2 word text label.
26. **Cap visible toolbar actions at 4–5 buttons:** Move infrequent 6th–12th actions into a clean `More ▾` dropdown rather than wrapping a toolbar into two messy rows.
27. **Anchor sticky action bars when editing long forms:** If a settings page scrolls past one viewport height, pin `Save changes` / `Discard` cleanly at the bottom only when unsaved edits exist.
28. **Use segmented controls for 2–4 mutually exclusive modes:** Use a crisp segmented switch (`Live | All`, `Preview | Code`) when options are few and always visible; switch to a `<select>` or combobox at `5+` options.
29. **Never disable a button without explaining why:** If an action is disabled (e.g., missing permission, unsaved prerequisite, protected resource), show a clear adjacent reason or tooltip explaining what unlocks it.
30. **Preserve button position during state transitions:** When `Deploy` changes to `Deploying…` or `Cancel`, keep the button at the exact same width/coordinates so the layout never jumps under the user's cursor.

---

## 03 · Copy, Labeling & Anti-Jargon Clarity (031–045)

31. **Name the result on every CTA (`Verb + Noun`):** Write `Publish release`, `Export CSV`, `Isolate node`—never vague labels like `Submit`, `OK`, `Yes`, `Continue`, or `Execute`.
32. **Use sentence case everywhere:** Write `Active sessions` and `Review approvals`, not `Title Case On Every Single Word` (reserve uppercase strictly for `10–11px` monospace eyebrow metadata).
33. **Replace internal engineering jargon with user outcomes:** Say `Delivery path` instead of `DAG edge solver`, `Access check` instead of `RBAC policy eval`, and `AI review` instead of internal pipeline codenames.
34. **Write for scanning, not reading essays:** Keep UI descriptions to 1–2 crisp lines (`<= 68ch`). If a helper paragraph exceeds 2 sentences, trim it or move details to an expandable `Learn more`.
35. **Front-load the critical word in titles & notifications:** Write `api-prod-01: TLS certificate expires in 24h` instead of `An alert was triggered regarding a certificate expiration on api-prod-01`.
36. **Make error messages 3-part actionable:** Every error states **(1) what failed**, **(2) why**, and **(3) the exact next step** (e.g., *"Can't reach billing API on :8443 — check network or retry in 10s."*). Never show raw stack traces or bare `"Error 500"`.
37. **Turn empty states into guided starting points:** Never show a blank box or `"No data"`. Explain *why* it is empty and offer **one** clear button to act (`No webhooks yet · Add endpoint`).
38. **Use consistent vocabulary across every screen (Glossary lock):** Never call the same entity `Project` on one tab, `Workspace` on another, and `Space` on a third. Pick one noun per concept and enforce it.
39. **Format numbers and units for humans:** Display `282 / 517 GiB`, `0.424 s`, and `280,246 events` with `Intl.NumberFormat` and `tabular-nums`—never raw `286574 MB` or `0.4241938472s`.
40. **Show relative time with exact UTC on hover:** Display `4m ago` for fast scanning, with exact ISO/local timestamp (`2026-12-02 19:14:02 UTC`) available in the title tooltip or detail view.
41. **State counts explicitly on queues and filters:** Show `Pending approvals (3)` and `Active (38)` so users know workload magnitude before clicking.
42. **Avoid double-negative toggles:** Write `Require approval before production deploys` (ON = protected), never `Disable non-approved production bypass`.
43. **Label every badge with meaning, not just color:** Never rely on a red or green dot alone; pair status color with a crisp 1-word state (`ACTIVE`, `PAUSED`, `FAILED`, `NEEDS REVIEW`).
44. **Use honest present-participle verbs during work:** Match verb tense to reality: `Publish release` → `Publishing release…` → `Published release` (or `Failed to publish release`).
45. **Kill filler microcopy and hype adjectives:** Delete `"Supercharged"`, `"Next-gen"`, `"Seamless"`, `"Elevate"`, `"Welcome back!"`, and decorative exclamation marks from product interfaces.

---

## 04 · Progressive Disclosure, Density & Layout Craft (046–060)

46. **Apply the 20/80 disclosure rule:** Show the 20% of fields needed to decide upfront (Subject, Status, Impact, Next Step); tuck raw JSON, stack traces, and full payloads into expandable `<details>` or a side inspector.
47. **Enforce a strict border budget (`depth <= 1`):** Never nest a bordered card inside a bordered panel inside a bordered section. Separate groups with whitespace (`24–40px`), hairline dividers, or subtle ground shifts.
48. **Limit visual accents to 1 brand color + quiet semantic signals:** If 5 saturated colors compete on one screen, nothing has hierarchy. Keep 90–95% of pixels neutral ground and ink.
49. **Use horizontal hairline rows instead of card grids for queues:** Lists of alerts, tasks, items, or rules scan 2× faster as crisp ruled rows than as multi-column boxed cards.
50. **Lock a clear typographic hierarchy (3 tones, 3 sizes):** Differentiate Primary ink (`100%`), Secondary (`~70%`), and Muted metadata (`~50%`). Never use 7 random gray shades or 6 slightly different font sizes.
51. **Never cram more than 4–5 KPIs into one summary strip:** Place KPIs in a single unified hairline bar with big numerals and tiny uppercase labels—never 10 boxed stat cards pushing real work below the fold.
52. **Constrain reading measure (`55–72ch`):** Long prose, summaries, and docs must cap line length so eyes don't lose their place scanning across wide monitors.
53. **Keep related controls visually tighter than unrelated groups (Law of Proximity):** Space tightly coupled items `6–8px` apart, sibling controls `12–16px`, and distinct sections `28–48px`.
54. **Align elements to a real structural grid:** Left edges of headings, labels, tables, and form inputs must snap cleanly to vertical 12-col desktop / 4-col mobile grid rails—misaligned `2–4px` offsets look amateur.
55. **Eliminate redundant chrome and nested scrollbars:** Avoid scrolling panes trapped inside scrolling cards inside a scrolling page; give the workspace one clear primary scroll axis (or intentional full-height split panes).
56. **Keep sticky headers compact (`<= 58px`):** Oversized multi-row sticky headers steal vertical workspace on 13-inch laptops and `390×844` mobile viewports.
57. **Reserve full-bleed contrast bands for deliberate separation:** Use alternating surface bands (e.g., Paper hero → Deep carbon band) to mark major context shifts cleanly without boxed borders.
58. **Maintain concentric corner radii:** Whenever one rounded container sits inside another, set `innerRadius = max(2px, outerRadius - padding)`.
59. **Prevent layout shift (`CLS = 0`) while data loads:** Render exact-height skeleton rows or reserve `aspect-ratio` containers so buttons never jump away just as the user clicks or taps.
60. **Leave deliberate breathing room around focal decisions:** Empty space is not wasted space—whitespace around the single primary CTA increases comprehension and click accuracy dramatically.

---

## 05 · Forms, Inputs, Search & Filtering (061–075)

61. **Never use placeholders as the only label:** Placeholders vanish the moment a user types; always render a visible `<label>` above every input (or explicit icon + accessible label for single search bars).
62. **Size inputs to match expected content:** A port or ZIP input should be ~90px wide, a date or IP ~160px, and a search bar flexible—never stretch every field to identical full width.
63. **Validate on blur or submit, clear errors immediately on valid input:** Never yell `"Invalid email"` on the first keystroke while the user is still typing; once an error shows, clear it immediately as they fix it.
64. **Accept forgiving human input formats:** Strip accidental leading/trailing spaces, accept phone/card/ID punctuation gracefully, and match case-insensitively on identifiers and search queries.
65. **Auto-focus the primary input in modals, drawers, and `⌘K` palettes:** When a user opens search or a quick dialog on desktop, place the cursor inside the field ready to type (avoid jarring virtual-keyboard jumps on mobile page load).
66. **Provide instant live filtering for client-side lists (`< 500` items):** Filtering small tables updates on every keystroke with zero `Apply` button; debounce remote server queries by `200–300ms`.
67. **Show active filters clearly with 1-click `Clear all`:** Never leave users wondering why a table shows only 3 of 73 rows—display active filter chips (`Active only ×`, `Region: US ×`) with an instant reset.
68. **Support instant starter presets on complex query inputs:** Above a search or query bar, offer 2–3 clickable real examples so new users learn syntax by clicking instead of guessing.
69. **Never wipe a user's form input on a server error:** If a submission fails due to timeout or validation, preserve every typed field and focus the first offending control.
70. **Defer combobox/filter re-sorting until after closing:** Never jump a checked item to the top of a dropdown while the user is still clicking multiple checkboxes in that list.
71. **Use real native controls or fully accessible ARIA equivalents:** Checkboxes must be square (never circles—circles mean radio buttons), radio buttons mutually exclusive, and comboboxes support arrow keys + `Enter` + `Esc`.
72. **Provide `Esc` to clear or close, `Enter` to submit, `⌘/Ctrl+Enter` for multiline:** Make keyboard submission rules 100% consistent across every form in the app.
73. **Indicate optional fields instead of spamming red asterisks:** If 5 of 6 fields are required, mark the 1 optional field `(optional)` rather than cluttering every label with `*`.
74. **Pre-fill smart defaults from live context:** When launching a task from a selected record, pre-populate its identifier and scope instead of forcing the user to re-type it.
75. **Never expose secrets in URLs or visible plain text:** Mask tokens/passwords by default with an explicit `Show/Hide` toggle and 1-click copy with `"Copied"` feedback.

---

## 06 · Tables, Lists & Data Density (076–090)

76. **Align text left, numbers right (`tabular-nums`):** Every count, currency, latency (`0.424 s`), and percentage column uses `font-variant-numeric: tabular-nums` with numeric columns right-aligned for vertical comparison.
77. **Keep table headers sticky on scroll:** When scrolling long tables, freeze the `<thead>` row so column meanings never disappear off the top edge.
78. **Make the entire row clickable (or provide an obvious primary click target):** Don't force users to snipe a tiny `12px` icon at the far right of a 1,200px row to open details.
79. **Use middle-truncation on long IDs and slugs:** Truncate `prod-us-east-fc295ef6-worker-2151` as `prod-us-east…2151` so unique suffixes stay readable instead of turning 10 rows into identical prefixes.
80. **Embed inline Tufte micro-bars/sparklines for live metrics:** Replace bare numbers like `83%` with a subtle `64×5px` inline bar beside `83%` so outliers pop visually without opening a separate chart.
81. **Show explicit row counts (`Showing 12 of 73 items`):** Always tell users whether they are viewing the full dataset or a filtered slice.
82. **Support multi-column sort with clear direction arrows:** Clicking a column header toggles `▲ / ▼` cleanly, keeping one clearly highlighted active sort column.
83. **Surface bulk actions dynamically on selection:** Only reveal the floating bulk action bar (`3 selected · Export · Archive`) once at least 1 row checkbox is ticked.
84. **Keep row height comfortable (`40–48px` desktop, `>= 52px` mobile):** Tight enough to scan 15+ rows on desktop, tall enough to tap cleanly without mis-taps on touch screens.
85. **Highlight selected and hovered rows cleanly:** Use a subtle ground tint + `2–3px` left accent indicator on the selected row so the link to the active inspector is unmistakable.
86. **Separate primary identifiers from secondary metadata:** Bold the primary name in primary ink; render IDs/tags/timestamps below or beside in muted ink—never give all 8 columns equal visual weight.
87. **Pin critical identifier columns on horizontal scroll (or stack cards on mobile):** If a wide table scrolls horizontally on narrow screens, keep the first identifier column sticky on the left (or transform to stacked key-value rows on `390px` mobile).
88. **Provide 1-click copy on IDs, hashes, IPs, and receipt keys:** Technical strings copy cleanly on click with a tiny `Copied` checkmark—never require careful mouse dragging.
89. **Avoid pagination for `< 100` items; virtualize at `> 500` items:** Seamless scroll + instant filter beats clicking `Page 1 · 2 · 3 · 4`; above 500 rows, use virtualized scrolling (`Virtuoso` or TanStack Virtual).
90. **Show live staleness on real-time lists:** Display `Synced 4s ago` (or `Paused · Reconnecting…`) so users never mistake stale cached data for live state.

---

## 07 · Data Visualization & Interactive Schematics (091–105)

91. **Ban force-directed spider-web hairballs for `<= 25` entities:** Use an **orthogonal Manhattan-routed swimlane schematic** aligned by zone/tier columns so labels never overlap and paths read left-to-right.
92. **Switch to a Matrix when comparing many entities × many events:** For multi-entity coverage or comparisons, render a crisp Coverage/Adjacency Matrix rather than tangled lines or stacked bar charts.
93. **Dim healthy context, spotlight the active signal (NYT Graphics rule):** On click or focus, fade unrelated nodes/series to `20–30%` opacity and illuminate only the focal node and its exact upstream/downstream path.
94. **Label data points directly instead of forcing legend eye-tennis:** Print values and series names directly beside the dot/line so viewers never bounce back and forth between colored squares and chart marks.
95. **Strip all chartjunk (Edward Tufte rule):** Remove 3D effects, drop shadows, heavy vertical gridlines, glowing neon area gradients, and decorative gauge needles.
96. **Use log scales honestly for skewed distributions (`0.4s` vs `72s`):** When values span 2+ orders of magnitude, use a clearly labeled logarithmic Cleveland dot plot so fast and slow values both remain legible.
97. **Never truncate a bar chart axis away from zero:** Bars encode length; starting a bar chart at `50%` lies visually. Use dot plots or line charts when zooming into narrow numeric ranges.
98. **Provide temporal scrubbing for chronological flows (The Pudding rule):** Pipelines, rollouts, and incident timelines need a clickable step rail or time scrubber so users can step forward and back.
99. **Keep tooltips anchored, crisp, and non-blocking:** Hovering or tapping a chart point updates a clean readout without covering adjacent marks or flickering under the pointer.
100. **Encode at most 2 visual variables per mark:** Position + single highlight color beats juggling size + shape + hue + dashed texture + opacity at once.
101. **Make every visualization clickable into action:** Clicking a node, bar, or matrix cell drills into the exact underlying record, log, or query—never dead decorative art.
102. **Use colorblind-safe contrast and redundant encoding:** Never differentiate Pass vs. Fail by red/green hue alone; combine shape/fill (solid filled vs. hollow outlined mark) and high luminance contrast.
103. **Keep chart typography identical to the UI font stack:** Axis ticks and data values use the product's `tabular-nums` monospace/sans font—never default browser `Arial` inside `<svg>`.
104. **Degrade dense charts gracefully on `390px` mobile:** Collapse wide multi-column diagrams into horizontal scroll containers with a clear scroll cue or clean stacked summary readouts on phones.
105. **Annotate the takeaway directly on the chart:** Add a crisp 1-line callout (`3.2× faster median response`) so viewers grasp the insight immediately without decoding raw axes first.

---

## 08 · AI, Agent & Autonomous Ops UX (106–120)

106. **Keep human approval prompts outside chat/log streams:** Risky actions (`Delete data`, `Rotate keys`, `Deploy to prod`) render in a dedicated, high-contrast Approval Card—never scrolled away inside a chat bubble.
107. **Every AI proposal names Target, Exact Effect, and Reversibility:** Before clicking `Approve`, the user sees *Target*, *Exact action*, *Guardrail / untouched scope*, and *Undo path*—one decision per card.
108. **Show structured one-line Trace events instead of vague `"Thinking…"` spinners:** Render real tool steps (`Queried billing DB · 142ms · 4 rows`) with state-matched verbs (`Running` → `Ran` / `Failed`).
109. **Pair a persistent `Stop` button beside live steering input:** Users must be able to interrupt or redirect a running agent mid-flight without killing the session or losing gathered evidence.
110. **Never hijack scroll position while streaming (Yield on scroll-up):** Auto-scroll streaming output *only* while pinned to the bottom; the instant the user scrolls up to inspect a line, stop yanking them back down.
111. **Cite verifiable receipts on every AI claim:** Every finding or verdict links directly to the underlying source, log event, diff, or receipt ID so humans verify facts in 1 click instead of trusting blind prose.
112. **Surface model provenance and data locality explicitly:** Show which model/mode is running (local vs. cloud) and token/cost budget when relevant to user trust.
113. **Separate adversarial viewpoints visually:** When showing multi-agent or reviewer debate, place the final verdict and recommended action on top, with supporting arguments cleanly expandable below.
114. **Default autonomous systems to Safe / Dry-Run mode on first launch:** Let users preview a plan (`Dry-run` / `Ask first`) before opting into unattended execution.
115. **Quarantine untrusted input visibly:** If external content contains untrusted HTML/Markdown or suspected prompt injection, sanitize strictly and badge untrusted data visibly.
116. **Distinguish AI-inferred hypotheses from observed facts:** Label verified telemetry/data as `Observed` and LLM deductions as `Inferred` so users never confuse a guess with ground truth.
117. **Show exact cost/latency budgets before heavy jobs:** Before launching batch sweeps or training jobs, display scope and estimated runtime/cost upfront.
118. **Offer 1-click feedback on AI rulings (`Confirm` / `Flag wrong`):** Capture corrections right on the output card without forcing a multi-field survey.
119. **Gracefully handle SSE/WebSocket drops without wiping the screen:** Reconnect automatically with a quiet status pill (`Reconnecting…`), never crashing or clearing active work.
120. **Never impersonate a human or pad AI replies with chatty filler:** Agent UIs present structured findings, tables, and next-step buttons—not 4 paragraphs of conversational preamble.

---

## 09 · System Feedback, Latency, Errors & Safety/Undo (121–135)

121. **Respect the 100ms / 1s / 10s perception thresholds:** Under `100ms` feels instant (no spinner); `100ms–1s` uses a subtle button busy state; over `1s` requires real progress or streaming; over `10s` runs asynchronously with a cancel button.
122. **Prefer instant Undo over annoying `"Are you sure?"` popups for reversible actions:** Let users archive, dismiss, or filter immediately with a 6-second toast (`Archived item · Undo`). Reserve confirmation dialogs strictly for irreversible or high-blast-radius mutations.
123. **Require typed confirmation or re-auth only for irreversible destruction:** Deleting a production database or revoking organization access warrants a crisp blast-radius confirmation (`Type prod-db to confirm`).
124. **Run a visible dry-run diff before high-impact mutations:** Show the exact blast radius (`3 routes updated · 0 active sessions dropped`) before executing live changes.
125. **Acknowledge every click or tap immediately:** Every button gives immediate tactile/visual feedback (`scale(0.98)` / active state) and transitions cleanly into loading/done states so users never double-click in doubt.
126. **Use non-blocking toasts for confirmations, inline banners for blocking errors:** Success notices (`Saved`) auto-dismiss in `4–6s` without covering controls; blocking errors stay visible inline until resolved.
127. **Never auto-dismiss critical errors or approval requests:** Anything requiring human intervention remains pinned until explicitly resolved or dismissed.
128. **Be 100% honest about offline, standby, or demo data:** Clearly badge `Offline`, `Cached snapshot`, or `Demo data` whenever a live backend is unreachable—never fake green `"All Healthy"` lights.
129. **Warn before discarding unsaved edits:** If a user edits a config form and hits `Close`, offer `Keep editing` vs. `Discard changes`.
130. **Preserve work across accidental refreshes:** Persist draft queries, active tab, theme preference, and panel widths in URL or `localStorage` / `sessionStorage`.
131. **Prevent accidental double-submission:** Disable and mark a mutating button busy on the first click until the request settles (paired with an idempotency key on the server).
132. **Explain partial failures per item, not all-or-nothing:** In batch operations (`38 items`), show `35 succeeded · 3 failed` with a 1-click `Retry 3 failed` button instead of a generic `"Operation failed"`.
133. **Make recovery paths obvious after every error:** Every failed API call or dropped connection includes a direct `Retry` or `Reconnect` button right beside the message.
134. **Protect against accidental tab closure only during live unsaved mutations:** Warn on `beforeunload` strictly when unsaved work or an in-flight destructive action would be lost.
135. **Keep audit trails human-readable:** Record *who* did *what*, *on which target*, *when*, and *with what outcome* in plain language inside the activity feed.

---

## 10 · Motion Physics, Keyboard Ergonomics, Mobile & Accessibility (136–150)

136. **Use `ease-out` for enters/exits and `ease-in-out` for on-screen moves (never `ease-in`):** `cubic-bezier(0.16, 1, 0.3, 1)` feels snappy and physical; `ease-in` makes UIs feel sluggish and broken.
137. **Keep Operate UI transitions fast (`120–240ms`, exits ~20% faster than enters):** Slow `500ms+` fades feel laggy on daily-driver workbenches; zero animation on `100+/day` actions (`⌘K`, `Esc`, tab switching, checkbox toggles).
138. **Animate `transform` and `opacity` only (never `width`, `height`, `top`, `left`, `margin`, or `transition: all`):** Keeps frame rates locked at 60/120Hz with zero layout thrash.
139. **Honor `@media (prefers-reduced-motion: reduce)` globally:** Collapse movement into instant transitions or subtle opacity fades whenever the OS requests reduced motion, leaving `0` hidden text.
140. **Provide keyboard shortcuts for power workflows (`⌘K`, `1`–`5`, `←`/`→`, `Esc`, `/`):** Never hijack shortcuts while focus is inside `<input>`, `<textarea>`, or `<select>`; expose a subtle `?` shortcut cheat-sheet.
141. **Guarantee visible `:focus-visible` rings on every interactive element:** Never write `outline: none` without a high-contrast custom focus indicator (`>= 2px`, clear offset).
142. **Use semantic HTML first (`<button>`, `<a href>`, `<nav>`, `<main>`, `<table>`, `<dialog>`):** Never wire click handlers onto `<div>` or `<span>`; native elements give keyboard support, screen readers, and right-click behavior for free.
143. **Enforce WCAG AA contrast minimum (`>= 4.5:1` body text, `>= 3:1` large text & UI borders):** Verify contrast in *both* light and dark modes—especially ink-on-accent buttons.
144. **Match hit targets to pointer precision and thumb zones:** Use crisp `32–38px` controls on fine desktop pointers (`(pointer: fine)`) and expand to `>= 44×44px` touch targets on coarse mobile screens (`@media (pointer: coarse)`). Honor `env(safe-area-inset-*)` and `100dvh` on mobile.
145. **Zero horizontal overflow at `1440×900` and `390×844`:** Test both desktop and phone viewports; use `overflow-x: clip` on root and wrap wide tables in their own `overflow-x: auto` container.
146. **Include a keyboard `Skip to main content` link as the first focusable element:** Lets keyboard users jump past persistent headers and rails in one `Tab + Enter`.
147. **Trap focus inside open modals/drawers and return focus to the trigger on close:** Pressing `Esc` in a drawer or approval modal closes it cleanly and places focus back on the triggering button.
148. **Support instant dark/light parity without broken colors:** Never hardcode `#ffffff` or `#000000` inside component CSS; derive every surface, border, and ink from semantic CSS variables.
149. **Keep tooltips fast on subsequent hovers (roving warmup):** Delay the first tooltip by `300–400ms` so passing the mouse across a toolbar doesn't flash spam, then open sibling tooltips immediately (`0ms`) while scanning.
150. **Verify every UI change visually before calling it done:** Mechanical linters alone don't catch overlapping ticks, cramped mobile headers, or broken hierarchy—always inspect rendered `contact-sheet.png` at desktop (`1440×900`) and mobile (`390×844`) plus `prefers-reduced-motion` with fresh eyes.
