package dmb

import (
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type MotionCraftRule struct {
	ID       string
	Severity string
	Message  string
	Fix      string
	Sources  []string
}

var motionCraftRules []MotionCraftRule = []MotionCraftRule{MotionCraftRule{
	ID:       "motion-remotion-native-media",
	Severity: "P1",
	Message:  "Native <img>/<video>/<audio> in a Remotion composition is not awaited before the frame is captured (blank or flickering frames).",
	Fix:      "Use Remotion <Img>, <Video> (@remotion/media) or <OffthreadVideo>, and <Audio> so every asset blocks the render until loaded.",
	Sources:  []string{"remotion-dev/remotion"},
}, MotionCraftRule{
	ID:       "motion-remotion-font-unloaded",
	Severity: "P1",
	Message:  "Web font loaded in a Remotion composition without loadFont()/delayRender(); early frames render in the fallback face.",
	Fix:      "Load fonts with @remotion/google-fonts or @remotion/fonts loadFont(), or wrap FontFace loading in delayRender()/continueRender().",
	Sources:  []string{"remotion-dev/remotion"},
}, MotionCraftRule{
	ID:       "motion-delayrender-unbalanced",
	Severity: "P1",
	Message:  "delayRender() without a matching continueRender()/cancelRender() makes the render hang until timeout.",
	Fix:      "Pair every delayRender handle with continueRender(handle) on success and cancelRender(err) on failure.",
	Sources:  []string{"remotion-dev/remotion"},
}, MotionCraftRule{
	ID:       "motion-interpolate-unclamped",
	Severity: "P1",
	Message:  "interpolate() without extrapolateLeft/extrapolateRight keeps extrapolating past its input range (opacity > 1, overshooting positions).",
	Fix:      "Pass { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' } unless extrapolation is intended.",
	Sources:  []string{"remotion-dev/remotion"},
}, MotionCraftRule{
	ID:       "motion-hardcoded-frame-numbers",
	Severity: "P1",
	Message:  "Literal frame ranges with no fps reference break timing when the composition fps changes.",
	Fix:      "Derive frames from seconds: const { fps } = useVideoConfig(); interpolate(frame, [0, 1.5 * fps], ...).",
	Sources:  []string{"motion-canvas/motion-canvas", "midrender/revideo"},
}, MotionCraftRule{
	ID:       "motion-odd-dimensions",
	Severity: "P1",
	Message:  "Odd composition width/height cannot be encoded as H.264 yuv420p.",
	Fix:      "Use even width and height (e.g. 1920x1080, 1080x1920).",
	Sources:  []string{"remotion-dev/remotion"},
}, MotionCraftRule{
	ID:       "motion-text-below-floor",
	Severity: "P1",
	Message:  "Composition text under 40 px is unreadable at 1080p playback and after platform re-encoding.",
	Fix:      "Keep headlines >= 84 px and captions >= 56 px at 1080p (scale for other sizes).",
	Sources:  []string{"remotion-dev/remotion"},
}, MotionCraftRule{
	ID:       "motion-engine-wall-clock",
	Severity: "P0",
	Message:  "Engine wall clock (THREE.Clock, clock.getElapsedTime/getDelta, state.clock, p5 millis()) makes frames depend on render speed.",
	Fix:      "Derive time from the frame index: t = frame / fps (useCurrentFrame() / seek(t)).",
	Sources:  []string{"pmndrs/react-three-fiber", "processing/p5.js"},
}, MotionCraftRule{
	ID:       "motion-engine-ticker",
	Severity: "P1",
	Message:  "Engine ticker callbacks (PIXI app.ticker, gsap.ticker) advance on wall-clock deltas, not on the rendered frame.",
	Fix:      "Stop the ticker and render explicitly per frame (app.ticker.stop(); app.render() with frame-derived state).",
	Sources:  []string{"pixijs/pixijs"},
}, MotionCraftRule{
	ID:       "motion-autoplay-timeline",
	Severity: "P1",
	Message:  "Autoplaying timeline (.play(), autoplay: true, unpaused gsap.timeline) runs on real time instead of being seeked per frame.",
	Fix:      "Create timelines paused and drive them from the frame: tl.seek(frame / fps), sequence.position = t, anim.goToAndStop(frame, true).",
	Sources:  []string{"heygen-com/hyperframes", "theatre-js/theatre", "mojs/mojs"},
}, MotionCraftRule{
	ID:       "motion-tween-wallclock-update",
	Severity: "P1",
	Message:  "TWEEN.update()/group.update() with no time argument reads performance.now().",
	Fix:      "Pass the frame-derived time: group.update(frame / fps * 1000).",
	Sources:  []string{"tweenjs/tween.js"},
}, MotionCraftRule{
	ID:       "motion-unseeded-noise",
	Severity: "P1",
	Message:  "p5 random()/noise(), simplex-noise createNoise*(), canvas-sketch-util random or @thi.ng/random SYSTEM without a seed changes every render.",
	Fix:      "Seed it: randomSeed(n)/noiseSeed(n), createNoise2D(alea(seed)), random.setSeed(seed), new SFC32(seed).",
	Sources:  []string{"processing/p5.js", "mattdesl/canvas-sketch-util", "thi-ng/umbrella"},
}, MotionCraftRule{
	ID:       "motion-rough-unseeded",
	Severity: "P1",
	Message:  "rough.js shapes without a seed re-randomize their sketchy strokes on every frame (unwanted boil).",
	Fix:      "Pass a stable per-shape seed option (rc.rectangle(x, y, w, h, { seed })).",
	Sources:  []string{"rough-stuff/rough", "excalidraw/excalidraw"},
}, MotionCraftRule{
	ID:       "motion-realtime-capture",
	Severity: "P1",
	Message:  "MediaRecorder/canvas.captureStream() records in real time and drops frames under load.",
	Fix:      "Render frame-by-frame with explicit timestamps (CCapture, Remotion renderer, Mediabunny CanvasSource.add(timestamp, duration)).",
	Sources:  []string{"spite/ccapture.js", "Vanilagy/mediabunny"},
}, MotionCraftRule{
	ID:       "motion-encode-missing-yuv420p",
	Severity: "P1",
	Message:  "H.264/H.265 ffmpeg encode without -pix_fmt yuv420p produces yuv444 output many players and platforms reject.",
	Fix:      "Add -pix_fmt yuv420p to the encode arguments.",
	Sources:  []string{"ffmpegwasm/ffmpeg.wasm"},
}, MotionCraftRule{
	ID:       "motion-audio-unnormalized",
	Severity: "P1",
	Message:  "ffmpeg audio export without loudness normalization ships uneven loudness.",
	Fix:      "Add -af loudnorm=I=-14:TP=-1:LRA=11 (two-pass for finals).",
	Sources:  []string{"Vincentwei1021/video-shotcraft"},
}, MotionCraftRule{
	ID:       "motion-python-unseeded-random",
	Severity: "P1",
	Message:  "Manim scene uses random/numpy.random without a seed; re-renders change.",
	Fix:      "Seed once (random.seed(n), np.random.seed(n)/default_rng(n)) or set config.seed.",
	Sources:  []string{"ManimCommunity/manim"},
}}

func motionCraftRule(id string) bool {
	for _, rule := range motionCraftRules {
		if rule.ID == id {
			return true
		}
	}
	return false
}

type MotionSource struct {
	Text     string
	Low      string
	Lines    []int
	Remotion bool
}

func motionCraftAdd(out *[]SlopFinding, rel string, index int, lines []int) {
	rule := motionCraftRules[index]
	for _, line := range lines {
		*out = append(*out, SlopFinding{Severity: rule.Severity, Rule: rule.ID, File: rel, Line: line, Message: rule.Message, Fix: rule.Fix})
	}
}

func motionCraftFirst(ctx MotionSource, names []string) []int {
	first := len(ctx.Low)
	for _, name := range names {
		v, ok := rt.Find(ctx.Low, name)
		if !ok {
			v = first
		}
		first = min(first, v)
	}
	if first == len(ctx.Low) {
		return []int{}
	}
	return []int{craftLine(ctx.Lines, first)}
}

func motionCraftUnique(lines []int) []int {
	sorted := slices.Clone(lines)
	rt.Sort(sorted)
	prev := 0
	var result []int
	for _, n := range sorted {
		if n != prev {
			result = append(result, n)
			prev = n
		}
	}
	return result
}

func motionDelayPaired(text string, off int, bindings []Hit, continued []CraftCall) bool {
	k := 0
	for k < len(bindings) && bindings[k].End <= off {
		k++
	}
	if k == 0 {
		return false
	}
	binding := bindings[k-1]
	var name string
	if binding.Groups[1] == "" {
		name = binding.Groups[2]
	} else {
		name = binding.Groups[1]
	}
	init := text[binding.End:off]
	direct := compileRule(`^\s*(?:(?:React\s*\.\s*)?use(?:State|Memo|Ref)\s*\(\s*)?(?:\(\s*\)\s*=>\s*\{?\s*(?:return\s+)?)?\s*$`)
	if findRule(direct, init, 0) == nil {
		return false
	}
	reference := findRule(compileRule(`\buseRef\s*\(`), init, 0) != nil
	for _, call := range continued {
		if call.Offset <= off {
			continue
		}
		arg, ok := rt.At(craftArguments(call.Body), 0)
		if !ok {
			continue
		}
		if reference {
			if !strings.HasSuffix(arg, ".current") {
				continue
			}
			arg = rt.Trim(arg[:len(arg)-8])
		}
		if arg == name && !craftLeavesScope(text[binding.End:call.Offset]) {
			return true
		}
	}
	return false
}

func motionUnbalanced(ctx MotionSource) []int {
	if !strings.Contains(ctx.Text, "delayRender") {
		return []int{}
	}
	continued := craftCallBodies(ctx.Text, compileRule(`\bcontinueRender\s*\(`))
	bindings := craftHits(ctx.Text, compileRule(`\b(?:const|let|var)\s+(?:\[\s*([A-Za-z_$][\w$]*)\s*(?:,[^\]]*)?\]|([A-Za-z_$][\w$]*))\s*=\s*`))
	var lines []int
	for _, pattern := range []string{`\bdelayRender\s*\(`, `\b(?:React\s*\.\s*)?use(?:State|Memo)\s*\(`} {
		for _, call := range craftCallBodies(ctx.Text, compileRule(pattern)) {
			if strings.Contains(pattern, "use") {
				v, _ := rt.At(craftArguments(call.Body), 0)
				if v != "delayRender" {
					continue
				}
			}
			if !motionDelayPaired(ctx.Text, call.Offset, bindings, continued) {
				lines = append(lines, craftLine(ctx.Lines, call.Offset))
			}
		}
	}
	return lines
}

func motionInterpolation(out *[]SlopFinding, rel string, ctx MotionSource) {
	if !strings.Contains(ctx.Low, "interpolate(") {
		return
	}
	var lines []int
	for _, call := range craftCallBodies(ctx.Low, compileRule("\\binterpolate\\(")) {
		if !strings.Contains(call.Body, "extrapolate") {
			lines = append(lines, craftLine(ctx.Lines, call.Offset))
		}
	}
	motionCraftAdd(out, rel, 3, lines)
	if strings.Contains(ctx.Low, "fps") {
		return
	}
	for _, hit := range craftHits(ctx.Low, compileRule(`interpolate\(\s*\w+\s*,\s*\[\s*(\d+)\s*,\s*(\d+)`)) {
		v, _ := rt.ParseUint(hit.Groups[2], uint32(math.MaxUint32))
		if v >= 10 {
			motionCraftAdd(out, rel, 4, []int{craftLine(ctx.Lines, hit.Start)})
			break
		}
	}
}

func motionOddDimensions(ctx MotionSource) []int {
	if !strings.Contains(ctx.Text, "<Composition") {
		return []int{}
	}
	var result []int
	for _, tag := range craftHits(ctx.Text, compileRule("<Composition(?:\\s[^<>]*?)?/?>")) {
		for _, dim := range craftHits(tag.Groups[0], compileRule(`\s(?:width|height)\s*=\s*\{\s*(\d+)\s*\}`)) {
			v, _ := rt.ParseUint(dim.Groups[1], uint32(math.MaxUint32))
			if v%2 == 1 {
				result = append(result, craftLine(ctx.Lines, tag.Start+dim.Offsets[1]))
			}
		}
	}
	return result
}

func motionSmallText(ctx MotionSource) []int {
	if !strings.Contains(ctx.Low, "fontsize") {
		return []int{}
	}
	var lines []int
	for _, hit := range craftHits(ctx.Low, compileRule(`fontsize\s*:\s*['"]?(\d+)(?:px)?['"]?\s*[,}]`)) {
		v, err := rt.ParseUint(hit.Groups[1], uint32(math.MaxUint32))
		if err != nil {
			v = 40
		}
		if v < 40 {
			lines = append(lines, craftLine(ctx.Lines, hit.Start))
		}
	}
	return motionCraftUnique(lines)
}

func motionPaused(body string) bool {
	options, ok := rt.At(craftArguments(body), 0)
	if !ok {
		return false
	}
	if !strings.HasPrefix(options, "{") || !strings.HasSuffix(options, "}") {
		return false
	}
	paused := false
	for _, prop := range craftArguments(options[1 : len(options)-1]) {
		parts := rt.SplitN(prop, ":", 2)
		key := rt.Trim(parts[0])
		if len(parts) == 2 && (key == "paused" || key == "'paused'" || key == "\"paused\"") {
			paused = rt.Trim(parts[1]) == "true"
		} else if strings.HasPrefix(prop, "...") {
			paused = false
		}
	}
	return paused
}

func motionAutoplay(ctx MotionSource) []int {
	lines := craftLinesMatching(ctx.Lines, ctx.Low, compileRule(`\.play\(\s*\)|autoplay\s*[:=]\s*\{?\s*true`))
	if strings.Contains(ctx.Text, "gsap") {
		for _, call := range craftCallBodies(ctx.Text, compileRule(`\bgsap\s*\.\s*timeline\s*\(`)) {
			if !motionPaused(call.Body) {
				lines = append(lines, craftLine(ctx.Lines, call.Offset))
			}
		}
	}
	return motionCraftUnique(lines)
}

func motionUnseeded(ctx MotionSource) []int {
	lines := craftLinesMatching(ctx.Lines, ctx.Low, compileRule(`createnoise[234]d\(\s*\)`))
	if !ctx.Remotion && (strings.Contains(ctx.Low, "p5") || strings.Contains(ctx.Low, "createcanvas(")) {
		for _, name := range []string{"random", "noise"} {
			if strings.Contains(ctx.Low, name+"seed(") {
				continue
			}
			pattern := compileRule(`(?:^|[^\w.]|\bp\.)` + name + "\\(")
			for _, n := range craftLinesMatching(ctx.Lines, ctx.Low, pattern) {
				lines = append(lines, n)
			}
		}
	}
	if !strings.Contains(ctx.Low, "setseed(") {
		for _, n := range motionCraftFirst(ctx, []string{"canvas-sketch-util/random"}) {
			lines = append(lines, n)
		}
	}
	if strings.Contains(ctx.Low, "@thi.ng/random") {
		for _, n := range craftLinesMatching(ctx.Lines, ctx.Low, compileRule(`\bsystem\.\w+\(`)) {
			lines = append(lines, n)
		}
	}
	return motionCraftUnique(lines)
}

func motionCraftScanComposition(rel, text string, remotion bool) []SlopFinding {
	var out []SlopFinding
	ctx := MotionSource{Text: text, Low: rt.AsciiLower(text), Lines: craftLines(text), Remotion: remotion}
	if remotion {
		motionCraftAdd(&out, rel, 0, craftLinesMatching(ctx.Lines, text, compileRule("<(?:img|video|audio)\\b")))
		if !strings.Contains(ctx.Low, "loadfont(") && !strings.Contains(ctx.Low, "delayrender(") {
			motionCraftAdd(&out, rel, 1, motionCraftFirst(ctx, []string{"@font-face", "fonts.googleapis.com", "new fontface("}))
		}
	}
	motionCraftAdd(&out, rel, 2, motionUnbalanced(ctx))
	if remotion {
		motionInterpolation(&out, rel, ctx)
	}
	motionCraftAdd(&out, rel, 5, motionOddDimensions(ctx))
	if remotion {
		motionCraftAdd(&out, rel, 6, motionSmallText(ctx))
	}
	clock := compileRule(`new\s+(?:three\.)?clock\(|\.getelapsedtime\(|\.getdelta\(|\bclock\.elapsedtime\b|(?:^|[^\w.])millis\(\)`)
	motionCraftAdd(&out, rel, 7, craftLinesMatching(ctx.Lines, ctx.Low, clock))
	motionCraftAdd(&out, rel, 8, craftLinesMatching(ctx.Lines, ctx.Low, compileRule(`\bticker\.add\(`)))
	motionCraftAdd(&out, rel, 9, motionAutoplay(ctx))
	update := compileRule(`\b(?:tween|group|tweens|tweengroup)\.update\(\s*\)`)
	motionCraftAdd(&out, rel, 10, craftLinesMatching(ctx.Lines, ctx.Low, update))
	motionCraftAdd(&out, rel, 11, motionUnseeded(ctx))
	if !strings.Contains(ctx.Low, "seed") || findRule(compileRule(`\bseed\s*:\s*0\b`), ctx.Low, 0) != nil {
		motionCraftAdd(&out, rel, 12, motionCraftFirst(ctx, []string{"roughjs", "rough.canvas(", "rough.svg(", "rough.generator("}))
	}
	motionCraftAdd(&out, rel, 13, craftLinesMatching(ctx.Lines, ctx.Low, compileRule(`new\s+mediarecorder\(|\.capturestream\(`)))
	return out
}

func motionCraftScanEncode(rel, text string) []SlopFinding {
	outputs := encodeEncodes(text)
	if len(outputs) == 0 {
		return []SlopFinding{}
	}
	lines := craftLines(text)
	var missing []int
	var unnormalized []int
	for _, item := range outputs {
		if item.MissingYuv420p {
			missing = append(missing, craftLine(lines, item.Offset))
		}
		if item.UnnormalizedAudio {
			unnormalized = append(unnormalized, craftLine(lines, item.Offset))
		}
	}
	var result []SlopFinding
	motionCraftAdd(&result, rel, 14, missing)
	motionCraftAdd(&result, rel, 15, unnormalized)
	return result
}

func motionCraftIsManimScene(text string) bool {
	return strings.Contains(text, "from manim import") || strings.Contains(text, "from manimlib import") || strings.Contains(text, "import manim")
}

func motionCraftScanPython(rel, text string) []SlopFinding {
	low := rt.AsciiLower(text)
	if strings.Contains(low, "seed") {
		return []SlopFinding{}
	}
	ctx := MotionSource{Text: text, Low: low, Lines: craftLines(text), Remotion: false}
	var result []SlopFinding
	motionCraftAdd(&result, rel, 16, motionCraftFirst(ctx, []string{"random.", "np.random.", "numpy.random"}))
	return result
}

func motionCraftFixture(id string, rel, text string) bool {
	var findings []SlopFinding
	if strings.HasSuffix(rel, ".py") {
		findings = motionCraftScanPython(rel, text)
	} else if strings.HasPrefix(rel, "scripts/") {
		findings = motionCraftScanEncode(rel, text)
	} else {
		findings = motionCraftScanComposition(rel, text, strings.HasSuffix(rel, ".tsx"))
	}
	for _, f := range findings {
		if f.Rule == id {
			return true
		}
	}
	return false
}
