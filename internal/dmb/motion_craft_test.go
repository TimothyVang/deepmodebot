package dmb

import (
	"testing"
)

func Test_MotionCraft_MotionCraftDetectorsDistinguishThePairedRustFixtures(t *testing.T) {
	fixtures := [][]string{[]string{"motion-remotion-native-media", "compositions/A.tsx", "export const A = () => <img src=\"a.png\" />;", "import { Img } from \"remotion\";\nexport const A = () => <Img src=\"a.png\" />;"}, []string{"motion-remotion-font-unloaded", "compositions/A.tsx", "const css = \"@font-face { font-family: X; }\";", "import { loadFont } from \"@remotion/google-fonts/Inter\";\nloadFont();"}, []string{"motion-delayrender-unbalanced", "compositions/A.tsx", "const h = delayRender();", "const h = delayRender();\nfetch(u).then(() => continueRender(h));"}, []string{"motion-interpolate-unclamped", "compositions/A.tsx", "const o = interpolate(frame, [0, 1], [0, 1]);", "const o = interpolate(frame, [0, 1], [0, 1], { extrapolateRight: \"clamp\" });"}, []string{"motion-hardcoded-frame-numbers", "compositions/A.tsx", "import { interpolate } from \"remotion\";\nconst o = interpolate(frame, [0, 45], [0, 1], { extrapolateRight: \"clamp\" });", "const { fps } = useVideoConfig();\nconst o = interpolate(frame, [0, 1.5 * fps], [0, 1], { extrapolateRight: \"clamp\" });"}, []string{"motion-odd-dimensions", "remotion/Root.tsx", "<Composition id=\"a\" width={1081} height={1920} fps={30} />", "<Composition id=\"a\" width={1080} height={1920} fps={30} />"}, []string{"motion-text-below-floor", "compositions/A.tsx", "<h1 style={{ fontSize: 24 }}>Launch</h1>", "<h1 style={{ fontSize: 96 }}>Launch</h1>"}, []string{"motion-engine-wall-clock", "compositions/A.tsx", "const t = clock.getElapsedTime();", "const t = useCurrentFrame() / useVideoConfig().fps;"}, []string{"motion-engine-ticker", "compositions/A.tsx", "app.ticker.add(() => sprite.rotation += 0.1);", "app.ticker.stop();\nsprite.rotation = frame * 0.1;\napp.render();"}, []string{"motion-autoplay-timeline", "compositions/A.tsx", "const tl = gsap.timeline();", "const tl = gsap.timeline({ paused: true });\ntl.seek(frame / fps);"}, []string{"motion-tween-wallclock-update", "compositions/A.tsx", "TWEEN.update();", "group.update((frame / fps) * 1000);"}, []string{"motion-unseeded-noise", "compositions/sketch.js", "new p5((p) => { p.draw = () => { p.random(10); }; });", "new p5((p) => { p.randomSeed(7); p.noiseSeed(7); p.draw = () => { p.random(10); }; });"}, []string{"motion-rough-unseeded", "compositions/A.tsx", "const rc = rough.canvas(c);\nrc.rectangle(0, 0, 10, 10);", "const rc = rough.canvas(c);\nrc.rectangle(0, 0, 10, 10, { seed: 42 });"}, []string{"motion-realtime-capture", "compositions/A.tsx", "const rec = new MediaRecorder(canvas.captureStream(30));", "const source = new CanvasSource(canvas, { codec: \"avc\" });\nawait source.add(frame / fps, 1 / fps);"}, []string{"motion-encode-missing-yuv420p", "scripts/render.mjs", `spawn("ffmpeg", ["-i", "f%04d.png", "-c:v", "libx264", "out.mp4"]);`, `spawn("ffmpeg", ["-i", "f%04d.png", "-c:v", "libx264", "-pix_fmt", "yuv420p", "out.mp4"]);`}, []string{"motion-audio-unnormalized", "scripts/mix.mjs", `spawn("ffmpeg", ["-i", "a.wav", "-c:a", "aac", "out.m4a"]);`, `spawn("ffmpeg", ["-i", "a.wav", "-af", "loudnorm=I=-14:TP=-1", "-c:a", "aac", "out.m4a"]);`}, []string{"motion-python-unseeded-random", "scenes/intro.py", `from manim import *
import random
class A(Scene):
    def construct(self):
        x = random.random()
`, `from manim import *
import random
random.seed(7)
class A(Scene):
    def construct(self):
        x = random.random()
`}}
	if len(fixtures) != len(motionCraftRules) {
		t.Fatal("assert failed: len(fixtures) != len(motionCraftRules)")
	}
	for i := range len(fixtures) {
		row := fixtures[i]
		if row[0] != motionCraftRules[i].ID {
			t.Fatal("assert failed: row[0] != motionCraftRules[i].ID")
		}
		if !motionCraftFixture(row[0], row[1], row[2]) {
			t.Fatal("assert failed: !motionCraftFixture(row[0], row[1], row[2])")
		}
		if motionCraftFixture(row[0], row[1], row[3]) {
			t.Fatal("assert failed: motionCraftFixture(row[0], row[1], row[3])")
		}
	}
}

func Test_MotionCraft_MotionDelayedRenderingPairsCallbacksRefsAndScopedNames(t *testing.T) {
	for _, text := range []string{"const [h] = useState(() => delayRender('font)')); load().then(() => continueRender(h));", "const [h] = React.useState(() => { return delayRender(); }); load().then(() => continueRender(h));", "const h = useMemo(() => delayRender(), []); continueRender(h);", "const h = useRef(delayRender()); continueRender(h.current);", "const [h] = useState(delayRender); continueRender(h);"} {
		if len(motionCraftScanComposition("a.tsx", text, true)) != 0 {
			t.Fatal("assert failed: len(motionCraftScanComposition(\"a.tsx\", text, true)) != 0")
		}
	}
	source := "function a(){ const h = delayRender(); }\nfunction b(){ const h = delayRender(); continueRender(h); }"
	hits := motionCraftScanComposition("a.tsx", source, true)
	if !(len(hits) == 1 && hits[0].Line == 1 && hits[0].Rule == "motion-delayrender-unbalanced") {
		t.Fatal("assert failed: !(len(hits) == 1 && hits[0].Line == 1 && hits[0].Rule == \"motion-delayrender-unbalanced\")")
	}
	if len(motionCraftScanComposition("a.tsx", "const [h] = useState(delayRender); continueRender(H);", true)) != 1 {
		t.Fatal("assert failed: len(motionCraftScanComposition(\"a.tsx\", \"const [h] = useState(delayRender); continueRender(H);\", true)) != 1")
	}
}

func Test_MotionCraft_MotionTimelinePauseMustBeTheFinalEffectiveTopLevelProperty(t *testing.T) {
	if !motionPaused("{nested: fn(')'), paused: true}") {
		t.Fatal("assert failed: !motionPaused(\"{nested: fn(')'), paused: true}\")")
	}
	if !motionPaused("{'paused': true}") {
		t.Fatal("assert failed: !motionPaused(\"{'paused': true}\")")
	}
	if motionPaused("{nested: {paused: true}}") {
		t.Fatal("assert failed: motionPaused(\"{nested: {paused: true}}\")")
	}
	if motionPaused("{paused: true, ...defaults}") {
		t.Fatal("assert failed: motionPaused(\"{paused: true, ...defaults}\")")
	}
	if motionPaused("{paused: true, paused: false}") {
		t.Fatal("assert failed: motionPaused(\"{paused: true, paused: false}\")")
	}
}
