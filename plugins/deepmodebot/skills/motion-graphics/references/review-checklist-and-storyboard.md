# Storyboarding, Viewer Reads, 3-Zoom Visual QA & Blind Review

Clean-room synthesis of viewer-read storyboarding (`JohnHeibel/ClaudeAnimationBase`, MIT), blind `P/F/V/S/B/D/A/Q` final review (`Vincentwei1021/video-shotcraft`, Apache-2.0), and prompt-pattern analysis (`yihui-dev/awesome-opus5-5-videos`, MIT).

## 1. Storyboard First: Model the Viewer's Eye

Code-generated videos fail most often on **timing**: because the author knows what happens, events pile up at uniform brisk speed and finish before a first-time viewer understands them.

1. **List every shot's *reads* in order:** every distinct thing the viewer must notice and comprehend (a headline, a cursor click, a character's reaction, a metric change) is one *read*.
2. **One critical read at a time:** never fire a new critical read while the eye is still decoding the previous one. Sequence cause -> reaction -> hold.
3. **Fast actions, slow meanings:** actions can move quickly (`0.3–0.6 s`) when anticipated, but *meaning* requires held stillness (`0.3 s/word + 0.5 s`; final headline `>= 2 s`; brand wordmark `>= 1 s`; pre-payoff beat `0.3–0.75 s`). Landed text stays **dead still**.
4. **Lead the eye:** direct gaze via motion, contrast, gaze direction, or camera framing *before* revealing the target read.
5. **Let reads determine shot length:** lengthen the shot or cut a read rather than cramming reads together.
6. **Every seam gets a motivated transition:** open and close deliberately; use object-carried transitions (zoom through button, morph, iris, brush wipe, whip pan, match cut, cut on action); keep hard cuts `<= 1/3` of seams and ONLY on beat, action, or layout-form shifts.
7. **Rhyme ending with opening:** echo the opening motif, framing, or setting in transformed form so the piece reads as one unified film.

Starter template: `assets/templates/STORYBOARD.md` (scaffold with `dmb gate motion init`).

## 2. Mandatory 3-Zoom Visual Review Loop

You cannot judge motion by reading source code. Render and visually inspect at **three zoom levels** across **at least 3 polish rounds**, fixing the worst 3 timestamped defects (`t · where · problem -> change · what stays`) each round:

1. **Zoom 1 — Contact Sheet (whole-film shape):** render start, middle, and end frames of every shot in a grid. Check silhouette clarity, palette consistency, color arc, framing hierarchy, and whether frame 0 works as a thumbnail (never a black frame or lone tiny logo).
2. **Zoom 2 — Consecutive-Frame Strips (motion & seams):** render every frame across a `0.1–0.5 s` window around every cut, transition, character turn, physics collision, and impact hit. Check anticipation, follow-through, pop/snap artifacts, boil isolation (`boilSeed`), and seam continuity.
3. **Zoom 3 — Full-Resolution Crops (details & mobile legibility):** crop typography, faces, hand/foot/ground contacts, 3D texture edges, and bloom borders at 1:1 pixels, AND check scaled down to `360–480 px` width for mobile feed legibility. Rewrite copy shorter rather than shrinking below type floors (`>= 84 px` headline, `>= 56 px` captions at 1080p).
4. **Full-Speed Playback with Audio:** watch end-to-end at target FPS with sound enabled; verify cut-to-beat error `<= 3 frames` and `-14 LUFS / <= -1 dBTP` loudness.

## 3. Clean-Context Blind Critic (`P/F/V/S/B/D/A/Q` Rubric)

Pass ONLY `STORYBOARD.md`, contact sheets, keyframe strips, rendered MP4, and `dmb gate motion` output to a fresh clean-context reviewer (never share authoring excuses or revision history). Require numbered pass/fail verdicts citing exact frame numbers:

- **P (Product / Story Goal):** Positioning/logline clear; priority features or story beats lead; zero fabricated claims.
- **F (Feature / Event Completeness):** Every required feature or story beat has a distinct shot; zero redundant filler shots; UI states explain function rather than decorative motion.
- **V (Visual Direction):** Typography, palette, lighting, motion personality (damping/overshoot), and Banned list respected without drifting into generic AI neon or mismatched templates.
- **S (Shot Grammar & Execution):** Chosen shot recipes/principles preserve timing, easing, masking, and pitfalls; product UI uses real 2x captures.
- **B (Storyboard Consistency):** Shot order, read holds, brand wordmark (`>= 1 s`), and batch-motion settle (`>= 0.5 s`) match `STORYBOARD.md`.
- **D (Data & Asset Hygiene):** Public/sanitized demo data only; zero leaked secrets, personal PII, broken fonts, or unloaded textures.
- **A (Audio & Rhythm):** BGM leaves headroom for SFX/VO; SFX anchored `+1 frame` after picture; long samples capped with `durationInFrames`; beat-cut error `<= 3 frames`; `-14 LUFS / <= -1 dBTP`; both with-BGM and SFX-only cuts delivered from one timeline; all SFX licenses documented.
- **Q (Technical & Render Quality):** `dmb gate motion --fail-on-p1` passes (`0` P0/P1 findings); sharp text and 3D textures; zero clipping, jitter, pop-in, or seam flicker.

## 4. Viral Code-Video Prompt Archetypes (Structure Only)

When brainstorming treatments (informed by `yihui-dev/awesome-opus5-5-videos` taxonomy), pick ONE primary narrative spine rather than mixing styles:
- **Product Launch Sprint (15–30 s):** Hook visual (`< 2 s`) -> 3 rapid beat-synced real-UI capability reveals -> climax impact -> dead-still wordmark/CTA hold.
- **Scale / Time-Slice Essay (30–60 s):** Single continuous zoom or time-unit framing ("everything in one second") where one persistent spatial motif transitions seamlessly across domains.
- **Physics / Data Sculpture (15–30 s):** One physical law (stack, domino cascade, orbital ring, fluid/particle transform) carrying the metaphor from disorder to clarity.
- **Character Micro-Story (15–45 s):** Setup (want) -> obstacle/attempt -> acted reaction -> visual payoff -> opening-motif rhyme, with zero text.
