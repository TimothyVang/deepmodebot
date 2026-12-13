# Motion craft detector reference

Run `dmb gate motion`. Any finding in this catalog makes the gate exit 1 by default, whether P0 or P1. `--fail-on-p1` additionally blocks legacy P1 findings outside the catalog. A clean scan does not prove render determinism or encoded quality; verify the actual output. Upstream projects illustrate techniques, not endorsement of these thresholds.

| Finding | Priority | Check or action | Sources |
| --- | --- | --- | --- |
| motion-remotion-native-media | P1 | Use render-aware media components. | [Remotion](https://github.com/remotion-dev/remotion) |
| motion-remotion-font-unloaded | P1 | Await font loading before capture. | [Remotion](https://github.com/remotion-dev/remotion) |
| motion-delayrender-unbalanced | P1 | Pair render delays with continuation or cancellation. | [Remotion](https://github.com/remotion-dev/remotion) |
| motion-interpolate-unclamped | P1 | Review extrapolation; clamp when unintended. | [Remotion](https://github.com/remotion-dev/remotion) |
| motion-hardcoded-frame-numbers | P1 | Derive timing from fps when it can change. | [Motion Canvas](https://github.com/motion-canvas/motion-canvas), [Revideo](https://github.com/midrender/revideo) |
| motion-odd-dimensions | P1 | Use even dimensions for yuv420p encoding. | [Remotion](https://github.com/remotion-dev/remotion) |
| motion-text-below-floor | P1 | Review legibility at delivery resolution. | [Remotion](https://github.com/remotion-dev/remotion) |
| motion-engine-wall-clock | P0 | Derive animation time from frame and fps. | [R3F](https://github.com/pmndrs/react-three-fiber), [p5.js](https://github.com/processing/p5.js) |
| motion-engine-ticker | P1 | Stop wall-clock tickers; render from explicit frame state. | [PixiJS](https://github.com/pixijs/pixijs) |
| motion-autoplay-timeline | P1 | Pause and seek timelines by frame time. | [HyperFrames](https://github.com/heygen-com/hyperframes), [Theatre](https://github.com/theatre-js/theatre), [mo.js](https://github.com/mojs/mojs) |
| motion-tween-wallclock-update | P1 | Pass explicit frame-derived time to tween updates. | [tween.js](https://github.com/tweenjs/tween.js) |
| motion-unseeded-noise | P1 | Seed random and noise generators. | [p5.js](https://github.com/processing/p5.js), [canvas-sketch-util](https://github.com/mattdesl/canvas-sketch-util), [thi.ng](https://github.com/thi-ng/umbrella) |
| motion-rough-unseeded | P1 | Use stable per-shape seeds. | [rough](https://github.com/rough-stuff/rough), [Excalidraw](https://github.com/excalidraw/excalidraw) |
| motion-realtime-capture | P1 | Render frames with explicit timestamps. | [CCapture](https://github.com/spite/ccapture.js), [Mediabunny](https://github.com/Vanilagy/mediabunny) |
| motion-encode-missing-yuv420p | P1 | Review player compatibility and encode pixel format. | [ffmpeg.wasm](https://github.com/ffmpegwasm/ffmpeg.wasm) |
| motion-audio-unnormalized | P1 | Measure and normalize delivery loudness as appropriate. | [video-shotcraft](https://github.com/Vincentwei1021/video-shotcraft) |
| motion-python-unseeded-random | P1 | Seed Python/NumPy randomness in Manim scenes. | [Manim](https://github.com/ManimCommunity/manim) |
