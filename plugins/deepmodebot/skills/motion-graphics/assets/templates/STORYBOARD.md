# Motion Graphics Storyboard & Spec

## 1. Brief & Direction
- **Logline:** One sentence describing the subject, tension, and payoff.
- **Format & Clock:** `1920x1080` (or `1080x1920`) · `30 fps` (or `24 fps` for hand-painted) · target duration `15–60 s`.
- **Engine (one per composition):** `Remotion` | `HyperFrames` | `Three.js + R3F` | `p5.js + p5.brush` | `pixelfx` | `Blender MCP`.
- **Palette & Color Arc:** Base ground, ink/foreground, 1 accent, and how color/light evolves from opening to ending (no pure `#000000` / `#ffffff` unless explicitly styled).
- **Typography Floors (at 1080p):** Headline `>= 84 px`, captions `>= 56 px`, secondary `>= 28–32 px`, `<= 6` words/line (or **Zero text** for hand-painted character shorts).
- **Recurring Motif & Payoff:** What opens in Shot A and rhymes/resolves in the final shot.

## 2. Explicit Banned List
- Zero `Math.random()`, `Date.now()`, `performance.now()`, `setInterval`, `requestAnimationFrame` accumulation, or unbaked physics `delta`.
- Zero CSS `transition:` or `@keyframes` inside Remotion compositions.
- Zero hand-drawn fake product UI (capture real 2x UI states only).
- Add project-specific banned clichés/colors/styles here:
  - `...`

## 3. Audio & Beat Grid (Music First)
- **Track / License:** `<track name + license or user-supplied file>` (or `No BGM / SFX-only`).
- **Beat Grid Artifact:** `analysis/beat_data.json` + `analysis/grid_drift.json` (least-squares fit residual `<= +-15 ms`, 0.5x/1x/2x verified).
- **BPM / Phase:** `BPM = ___`, `t0 = ___ s`, `T = ___ s`.
- **Top 2–3 Hero Impact Beats:** `b__` (hook), `b__` (turn/climax), `b__` (payoff/CTA).
- **Audio Deliverables:** With-BGM master (`-14 LUFS`, `<= -1 dBTP`) AND identical-timeline SFX-only (no-BGM) cut; SFX peaks at `+1 frame` after picture.

## 4. Shot Table & Viewer Reads Sheet
Every shot needs an **event** (something changes from start to end), explicit sequential **reads** (never overlapping two critical reads), and a motivated **transition** (hard cuts `<= 1/3` of seams, only on action/beat/layout change).

| Shot | Beats / Time | Transition In | Visual & Camera | Event & Reaction | Viewer Reads (Start -> End, `0.3s/word + 0.5s`) | SFX / Impact |
| --- | --- | --- | --- | --- | --- | --- |
| A | `0.0–3.0 s` | Iris / match / push | Thumbnail-ready frame 0 | Hook event | `0.2–1.6 s` Read 1; `1.7–2.9 s` Read 2 | Hook hit `+1f` |
| B | `3.0–7.0 s` | Cut on action / whip | Real 2x UI / 3D hero | Core reveal | `3.2–5.0 s` Read 1; `5.1–6.8 s` Read 2 | Foley click |
| C | `7.0–12.0 s` | Object-carried morph | Climax / physics / light | Payoff | `7.2–9.5 s` Read 1; `9.6–11.8 s` Hold | Riser -> impact |
| D | `12.0–15.0 s` | Match to opening motif | End card + wordmark | CTA hold (`>= 1.5–3.0 s`) | `12.2–14.8 s` Brand & CTA (dead still) | Resolve tail |

## 5. 3-Zoom Visual QA & Gate Checklist
- [ ] `dmb gate motion --fail-on-p1` exits `0` (zero nondeterminism / CSS-transition / unbaked-delta findings).
- [ ] **Contact sheet** rendered (`start / mid / end` of every shot) and visually inspected.
- [ ] **Consecutive-frame strips** (`0.1–0.2 s` window) inspected at every transition, cut, turn, and impact.
- [ ] **Full-res crops** inspected for typography crispness, 360–480 px mobile legibility, faces, and contact points.
- [ ] **Beat-cut error** verified `<= 3 frames` across all music-synced cuts (if BGM enabled); `-14 LUFS / <= -1 dBTP` confirmed.
- [ ] **Blind clean-context critic** passed `P/F/V/S/B/D/A/Q` checklist across 3+ polish rounds.
