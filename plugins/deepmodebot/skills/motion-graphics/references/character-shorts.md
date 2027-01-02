# Direct a short cartoon by frame

Use for a stick figure, a layered cutout, a prop gag or a character shot that feels weightless. For a local fix, jump to **Repair one interval**. For engine research, jump to **Choose one tool**.

## Pick the review points

The [Dec 19 staging guide](https://x.com/Nik7517/status/2134274899598299194), [Dec 23 production guide](https://x.com/Nik7517/status/2135849735151849529) and [Dec 30 one-brief example](https://x.com/Nik7517/status/2138248959055265950) describe different ways to direct the same work. Use the project's `STORYBOARD.md`, frame rate and delivery rules throughout. The numbers below are starting points for a new shot, not export defaults.

- **Guided:** when the user wants art direction, review three stills, then a silent timing pass, then the mix. Stop at requested approvals. Don't polish a rejected pose.
- **One brief:** preserve the supplied plot, ending, aspect, duration and constraints. If the premise is open, sketch three different outcomes and choose the clearest one that fits the running time. Run the same visual checks yourself between stages. Deliver the editable scene and versioned export when requested. A brief for concepts alone stops at concepts.
- **From a reference:** name one transferable decision, such as the delay between seeing a clue and learning its cause. Measure it in seconds and convert once at delivery fps. Use a new subject, staging and payoff. If the clip is unavailable, say what you couldn't measure.

## Block the action before adding depth

Write a visible goal, obstruction and consequence. Let a small action teach the viewer how a prop works before the payoff depends on it. Draw opening, decisive action and outcome side by side with the same lens, character proportions and prop scale. Hide dialogue, effects and camera movement. Can someone tell what the character tried and what changed? If not, revise the staging before interpolating.

**Original example: the night porter.** A tiny porter needs to wake a sleeping gatekeeper. The bell is out of reach. A light tug on a rope tips its hammer; a full pull rings the bell and lifts the porter off the floor. The gatekeeper sleeps on.

| Frames at 24 fps, inclusive | Visible action | Check |
|---|---|---|
| 0–23 | Porter looks from sleeper to bell. | Both faces and the gap under the bell read at phone size. |
| 24–47 | A test tug tips the hammer. | Follow the rope from hand to lever. No strike yet. |
| 48–70 | Porter crouches for the pull. | Heels stay planted. |
| 71 | Hammer approaches the bell. | A sliver of daylight remains. |
| 72–73 | Hammer meets the rim. | No gap or penetration on either frame. |
| 74–95 | The rope yanks the porter up. | Bell starts swinging; grip stays attached. |
| 96–119 | Porter settles into a dangling pose. | Coat hem settles after the torso. |
| 120–143 | Sleeper still asleep, porter suspended. | Hold the visual punchline for one second. No copy. |

Six seconds at 24 fps gives 144 frames; at 30 fps it gives 180. Convert **boundaries** with `round(seconds × fps)` and end each interval one frame before the next boundary. Map the contact at 3 s to 72 or 90 respectively. Never shorten a required text hold to fit this example.

## Make weight and contact inspectable

1. **Contact:** save the frames `C−1, C, C+1, C+2` together. Try approach, touch, held touch, response. Move into contact over one frame. The struck object cannot recoil early. Check contact between the actual drawn surfaces, not their bounding boxes.
2. **Weight:** tighten vertical spacing at the apex and widen it near the ground. Stop the torso first; try settling cloth or a loose strap 2–4 frames later at 24 fps. Don't delay the hand holding a rigid prop. Derive both hand and handle from one anchor.
3. **Measure:** track the solved foot relative to its support, before the camera transform. A stationary foot on a moving platform has constant platform-local coordinates, not constant screen coordinates. Mark only planted intervals. Inspect the first and last planted frames and the first airborne one.
4. **Effect:** compare the same frame with one effect off and on. Emit from the moving tip or contact point. For a short hit, try a peak at `C` and clear by `C+8`. Reject a burst that hides the contact, eyes or hand.

## Decide what actually needs to move

| Shot | Construction | Proof |
|---|---|---|
| Layered lateral move | Start from the approved flat cut. Use `screenX = worldX − pan × depth`. For a 100 px right pan, sky, distant town, actor plane and foreground at `0, 0.2, 1, 1.4` shift left by `0, 20, 100, 140` px. Put feet, floor, shadows and handled props on the same plane. | Track a fixed point per plane. Allow 140 px of extra foreground on the entering side. Inspect the worst overlap, not just endpoints. A shoe may disappear briefly; the grip must read. |
| [Character turns](https://x.com/Nik7517/status/2138269761548988489) | Draw a few keyed views for a single simple turn. For repeated turns or changing angles that expose new surfaces, test a real 3D rig before drawing more cutouts. | Check the edge-on pose, far arm occlusion and grip through the turn. |
| [Camera-only reveal](https://x.com/Nik7517/status/2135464891796336736) | Arrange fixed shapes at different depths so two viewpoints resolve different silhouettes. Animate only the lens position and aim. | Compare both silhouettes. With the camera locked, there should be no transformation. |
| [Water reflection](https://x.com/Nik7517/status/2134669760323600589) | Keep the surface fixed. Mask a small ripple into the reflected texture lookup only. For pixel offsets divide X and Y by their respective texture dimensions. | Toggle distortion at the same frame. The shore, direct view and mesh outline must stay still. |
| [Apparent motion from color](https://x.com/Nik7517/status/2136524889469202596) | Shift contrast across adjacent stationary bands. Keep shape masks and camera identical. | Freeze the palette. The apparent motion should stop; silhouettes should match throughout. |
| [Continuous assembly](https://x.com/Nik7517/status/2131531056734216442) | Seat the base before attaching moving parts. Give each part a final socket and a frame when it locks. Add a continuous camera move after checking the assembly from a fixed view. | Step across each lock. No jump on attachment, detached wheel or camera hiding the next joint. |

## Repair one interval

Watch the silent cut at speed, then show a viewer the frames without the brief. At 24 fps, sample every 12 frames for a six-second, 12-image story sheet. Ask what happened and which panel first confused them. If the story is wrong, change the beat order first. A half-second grid can miss an entire hit: also inspect the contact strip and the ending.

For a local miss, save the approved cut and record **first wrong frame → allowed interval → one change → invariants**. Example: `f78: hand slips. f74–88: solve wrist against rope. Lock bell, camera, palette, f72 contact and total length.` Compare equal-size crops before and after at 78. Compare unchanged source frames at 73 and 89, then play through both joins. If anything outside the interval must change, explain why before widening the edit. Review the new cut, not the previous export.

Use a single event frame for action and sound: `globalFrame = shotStart + localFrame`; cue at `globalFrame / fps` seconds. Mix after the silent action reads. For narration-led work, reserve speech time up front. Check the **decoded export** against the master at an early and a late transient. Check the first and last spoken words against caption entrances and exits. A fixed offset suggests a start-time error; growing drift warrants checking time bases and resampling. [A creator reply flagged sync issues](https://x.com/Nik7517/status/2137312697020506354); test the actual export rather than assuming a tool always fails or passes.

## Choose one tool

The [Dec 19 kit announcement](https://x.com/Nik7517/status/2134317129209885139) links to [VALEX / shadow-starter](https://github.com/valex0x/shadow-starter). Its [current production notes](https://github.com/valex0x/shadow-starter/blob/main/docs/auto.md) illustrate labelled contact points, shot-local acting and global audio. Current upstream features may postdate the articles. Study the method without importing an engine into an existing project.

The [Dec 26 list](https://x.com/Nik7517/status/2136974705483726966) supplies these 16 leads, regrouped by job. They are alternatives, not an install list. Follow the [upstream checks](repo-stack-matrix.md) before reuse. GitHub did not identify a license for `shadow-starter` or `free_stick_man_video_skill` at review. Do not infer permission from public access or “free”.

| Need | Compare | Smallest useful trial |
|---|---|---|
| Narrated short | [Stickman Video Director](https://github.com/doorlessai/stickman-video-director) for script breakdown; [stickman-skill](https://github.com/krishnagoswami52/stickman-skill) for camera and voice staging | Cut one narrated sentence into two shots. Check decoded caption timing across the cut. |
| Pose control | [Free Stickman](https://github.com/i-amraj/free_stick_man_video_skill) for joint chains; [Stickman Studio](https://github.com/atharv01h/Stickman-Studio) for interactive direction | Bend an elbow with the wrist on a handle. Inspect reach and limb length. |
| Vector staging | [Two.js](https://github.com/jonobr1/two.js) for paths; [Konva](https://github.com/konvajs/konva) for interactive layered objects | Rotate a grouped prop around its hinge at export resolution. |
| Seekable timing | [Anime.js](https://github.com/juliangarnier/anime) or [GSAP](https://github.com/greensock/GSAP) | Pause autoplay. Seek from frame 90 back to 12 and compare with a fresh render of 12. |
| Depth | [Zdog](https://github.com/metafizzy/zdog) for simple illustrated solids; [Three.js](https://github.com/mrdoob/three.js) for perspective and true occlusion | Inspect the silhouette halfway through a turn. |
| Authored motion | [Lottie Web](https://github.com/airbnb/lottie-web) for existing animation data; [Motion Canvas](https://github.com/motion-canvas/motion-canvas) for scripted diagrams | Scrub a masked reveal and compare preview with export. |
| Physical or graphic loops | [Matter.js](https://github.com/liabru/matter-js) for contacts; [p5.js](https://github.com/processing/p5.js) for procedural drawing | Bake fixed-step physics or sample seeded curves. Compare velocity across the loop seam. |
| Video composition | [Remotion](https://github.com/remotion-dev/remotion) for React sequences; [HyperFrames](https://github.com/heygen-com/hyperframes) for HTML scenes | Export two short shots; check the cut, frame count and audio onset. |
