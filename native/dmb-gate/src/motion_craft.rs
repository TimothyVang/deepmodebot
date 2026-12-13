use crate::motion::MotionFinding;
use regex::Regex;

macro_rules! re {
    ($pat:expr) => {{
        static RE: std::sync::LazyLock<Regex> =
            std::sync::LazyLock::new(|| Regex::new($pat).expect("valid motion craft regex"));
        &*RE
    }};
}

pub struct MotionCraftRule {
    pub id: &'static str,
    pub severity: &'static str,
    pub message: &'static str,
    pub fix: &'static str,
    pub sources: &'static [&'static str],
}

const fn rule(
    id: &'static str,
    severity: &'static str,
    message: &'static str,
    fix: &'static str,
    sources: &'static [&'static str],
) -> MotionCraftRule {
    MotionCraftRule { id, severity, message, fix, sources }
}

pub const MOTION_CRAFT_RULES: &[MotionCraftRule] = &[
    rule("motion-remotion-native-media", "P1", "Native <img>/<video>/<audio> in a Remotion composition is not awaited before the frame is captured (blank or flickering frames).", "Use Remotion <Img>, <Video> (@remotion/media) or <OffthreadVideo>, and <Audio> so every asset blocks the render until loaded.", &["remotion-dev/remotion"]),
    rule("motion-remotion-font-unloaded", "P1", "Web font loaded in a Remotion composition without loadFont()/delayRender(); early frames render in the fallback face.", "Load fonts with @remotion/google-fonts or @remotion/fonts loadFont(), or wrap FontFace loading in delayRender()/continueRender().", &["remotion-dev/remotion"]),
    rule("motion-delayrender-unbalanced", "P1", "delayRender() without a matching continueRender()/cancelRender() makes the render hang until timeout.", "Pair every delayRender handle with continueRender(handle) on success and cancelRender(err) on failure.", &["remotion-dev/remotion"]),
    rule("motion-interpolate-unclamped", "P1", "interpolate() without extrapolateLeft/extrapolateRight keeps extrapolating past its input range (opacity > 1, overshooting positions).", "Pass { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' } unless extrapolation is intended.", &["remotion-dev/remotion"]),
    rule("motion-hardcoded-frame-numbers", "P1", "Literal frame ranges with no fps reference break timing when the composition fps changes.", "Derive frames from seconds: const { fps } = useVideoConfig(); interpolate(frame, [0, 1.5 * fps], ...).", &["motion-canvas/motion-canvas", "midrender/revideo"]),
    rule("motion-odd-dimensions", "P1", "Odd composition width/height cannot be encoded as H.264 yuv420p.", "Use even width and height (e.g. 1920x1080, 1080x1920).", &["remotion-dev/remotion"]),
    rule("motion-text-below-floor", "P1", "Composition text under 40 px is unreadable at 1080p playback and after platform re-encoding.", "Keep headlines >= 84 px and captions >= 56 px at 1080p (scale for other sizes).", &["remotion-dev/remotion"]),
    rule("motion-engine-wall-clock", "P0", "Engine wall clock (THREE.Clock, clock.getElapsedTime/getDelta, state.clock, p5 millis()) makes frames depend on render speed.", "Derive time from the frame index: t = frame / fps (useCurrentFrame() / seek(t)).", &["pmndrs/react-three-fiber", "processing/p5.js"]),
    rule("motion-engine-ticker", "P1", "Engine ticker callbacks (PIXI app.ticker, gsap.ticker) advance on wall-clock deltas, not on the rendered frame.", "Stop the ticker and render explicitly per frame (app.ticker.stop(); app.render() with frame-derived state).", &["pixijs/pixijs"]),
    rule("motion-autoplay-timeline", "P1", "Autoplaying timeline (.play(), autoplay: true, unpaused gsap.timeline) runs on real time instead of being seeked per frame.", "Create timelines paused and drive them from the frame: tl.seek(frame / fps), sequence.position = t, anim.goToAndStop(frame, true).", &["heygen-com/hyperframes", "theatre-js/theatre", "mojs/mojs"]),
    rule("motion-tween-wallclock-update", "P1", "TWEEN.update()/group.update() with no time argument reads performance.now().", "Pass the frame-derived time: group.update(frame / fps * 1000).", &["tweenjs/tween.js"]),
    rule("motion-unseeded-noise", "P1", "p5 random()/noise(), simplex-noise createNoise*(), canvas-sketch-util random or @thi.ng/random SYSTEM without a seed changes every render.", "Seed it: randomSeed(n)/noiseSeed(n), createNoise2D(alea(seed)), random.setSeed(seed), new SFC32(seed).", &["processing/p5.js", "mattdesl/canvas-sketch-util", "thi-ng/umbrella"]),
    rule("motion-rough-unseeded", "P1", "rough.js shapes without a seed re-randomize their sketchy strokes on every frame (unwanted boil).", "Pass a stable per-shape seed option (rc.rectangle(x, y, w, h, { seed })).", &["rough-stuff/rough", "excalidraw/excalidraw"]),
    rule("motion-realtime-capture", "P1", "MediaRecorder/canvas.captureStream() records in real time and drops frames under load.", "Render frame-by-frame with explicit timestamps (CCapture, Remotion renderer, Mediabunny CanvasSource.add(timestamp, duration)).", &["spite/ccapture.js", "Vanilagy/mediabunny"]),
    rule("motion-encode-missing-yuv420p", "P1", "H.264/H.265 ffmpeg encode without -pix_fmt yuv420p produces yuv444 output many players and platforms reject.", "Add -pix_fmt yuv420p to the encode arguments.", &["ffmpegwasm/ffmpeg.wasm"]),
    rule("motion-audio-unnormalized", "P1", "ffmpeg audio export without loudness normalization ships uneven loudness.", "Add -af loudnorm=I=-14:TP=-1:LRA=11 (two-pass for finals).", &["Vincentwei1021/video-shotcraft"]),
    rule("motion-python-unseeded-random", "P1", "Manim scene uses random/numpy.random without a seed; re-renders change.", "Seed once (random.seed(n), np.random.seed(n)/default_rng(n)) or set config.seed.", &["ManimCommunity/manim"]),
];

pub fn craft_rule(id: &str) -> Option<&'static MotionCraftRule> {
    MOTION_CRAFT_RULES.iter().find(|r| r.id == id)
}

struct Ctx<'a> {
    rel: &'a str,
    text: &'a str,
    low: String,
    starts: Vec<usize>,
    remotion: bool,
}

impl<'a> Ctx<'a> {
    fn new(rel: &'a str, text: &'a str, remotion: bool) -> Self {
        let mut starts = vec![0];
        starts.extend(text.match_indices('\n').map(|(i, _)| i + 1));
        Ctx { rel, text, low: text.to_ascii_lowercase(), starts, remotion }
    }

    fn line(&self, off: usize) -> usize {
        match self.starts.binary_search(&off) {
            Ok(i) => i + 1,
            Err(i) => i,
        }
    }

    fn has_any(&self, needles: &[&str]) -> bool {
        needles.iter().any(|n| self.low.contains(n))
    }

    fn first_of(&self, needles: &[&str]) -> Vec<usize> {
        needles.iter().filter_map(|n| self.low.find(n)).min().map(|o| vec![self.line(o)]).unwrap_or_default()
    }

    fn lines_matching(&self, hay: &str, re: &Regex) -> Vec<usize> {
        let mut v: Vec<usize> = re.find_iter(hay).map(|m| self.line(m.start())).collect();
        v.dedup();
        v
    }
}

fn remotion_only(ctx: &Ctx, f: impl FnOnce() -> Vec<usize>) -> Vec<usize> {
    if ctx.remotion { f() } else { Vec::new() }
}

fn remotion_native_media(ctx: &Ctx) -> Vec<usize> {
    remotion_only(ctx, || ctx.lines_matching(ctx.text, re!(r"<(?:img|video|audio)\b")))
}

fn remotion_font_unloaded(ctx: &Ctx) -> Vec<usize> {
    remotion_only(ctx, || {
        if ctx.has_any(&["loadfont(", "delayrender("]) {
            return Vec::new();
        }
        ctx.first_of(&["@font-face", "fonts.googleapis.com", "new fontface("])
    })
}

fn delayrender_unbalanced(ctx: &Ctx) -> Vec<usize> {
    if ctx.low.contains("delayrender(") && !ctx.has_any(&["continuerender(", "cancelrender("]) {
        return ctx.first_of(&["delayrender("]);
    }
    Vec::new()
}

fn call_bodies<'t>(text: &'t str, re: &Regex) -> Vec<(usize, &'t str)> {
    let bytes = text.as_bytes();
    re.find_iter(text)
        .map(|m| {
            let mut depth = 1i32;
            let mut i = m.end();
            while i < bytes.len() && depth > 0 {
                match bytes[i] {
                    b'(' => depth += 1,
                    b')' => depth -= 1,
                    _ => {}
                }
                i += 1;
            }
            (m.start(), &text[m.end()..i.max(m.end())])
        })
        .collect()
}

fn interpolate_unclamped(ctx: &Ctx) -> Vec<usize> {
    remotion_only(ctx, || {
        call_bodies(&ctx.low, re!(r"\binterpolate\("))
            .into_iter()
            .filter(|(_, body)| !body.contains("extrapolate"))
            .map(|(off, _)| ctx.line(off))
            .collect()
    })
}

fn hardcoded_frame_numbers(ctx: &Ctx) -> Vec<usize> {
    if !ctx.remotion || ctx.low.contains("fps") {
        return Vec::new();
    }
    let ranged = re!(r"interpolate\(\s*\w+\s*,\s*\[\s*(\d+)\s*,\s*(\d+)");
    ranged
        .captures_iter(&ctx.low)
        .filter(|c| c[2].parse::<u32>().is_ok_and(|n| n >= 10))
        .map(|c| ctx.line(c.get(0).map_or(0, |m| m.start())))
        .take(1)
        .collect()
}

fn odd_dimensions(ctx: &Ctx) -> Vec<usize> {
    let dims = re!(r"\s(?:width|height)\s*=\s*\{\s*(\d+)\s*\}");
    let mut lines = Vec::new();
    for tag in re!(r"<Composition(?:\s[^<>]*?)?/?>").find_iter(ctx.text) {
        for cap in dims.captures_iter(tag.as_str()) {
            if cap[1].parse::<u32>().is_ok_and(|n| n % 2 == 1) {
                lines.push(ctx.line(tag.start() + cap.get(1).expect("dimension capture").start()));
            }
        }
    }
    lines
}

fn text_below_floor(ctx: &Ctx) -> Vec<usize> {
    remotion_only(ctx, || {
        let mut v: Vec<usize> = re!(r"fontsize\s*:\s*['\x22]?(\d+)(?:px)?['\x22]?\s*[,}]")
            .captures_iter(&ctx.low)
            .filter(|c| c[1].parse::<u32>().is_ok_and(|n| n < 40))
            .map(|c| ctx.line(c.get(0).map_or(0, |m| m.start())))
            .collect();
        v.dedup();
        v
    })
}

fn engine_wall_clock(ctx: &Ctx) -> Vec<usize> {
    let re = re!(r"new\s+(?:three\.)?clock\(|\.getelapsedtime\(|\.getdelta\(|\bclock\.elapsedtime\b|(?:^|[^\w.])millis\(\)");
    ctx.lines_matching(&ctx.low, re)
}

fn engine_ticker(ctx: &Ctx) -> Vec<usize> {
    ctx.lines_matching(&ctx.low, re!(r"\bticker\.add\("))
}

fn unpaused_gsap_timelines(ctx: &Ctx) -> Vec<usize> {
    let lines: Vec<&str> = ctx.low.lines().collect();
    lines
        .iter()
        .enumerate()
        .filter(|(i, l)| l.contains("gsap.timeline(") && !lines[*i..lines.len().min(i + 3)].iter().any(|w| w.contains("paused")))
        .map(|(i, _)| i + 1)
        .collect()
}

fn autoplay_timeline(ctx: &Ctx) -> Vec<usize> {
    let mut v = ctx.lines_matching(&ctx.low, re!(r"\.play\(\s*\)|autoplay\s*[:=]\s*\{?\s*true"));
    v.extend(unpaused_gsap_timelines(ctx));
    v.sort_unstable();
    v.dedup();
    v
}

fn tween_wallclock_update(ctx: &Ctx) -> Vec<usize> {
    ctx.lines_matching(&ctx.low, re!(r"\b(?:tween|group|tweens|tweengroup)\.update\(\s*\)"))
}

fn p5_unseeded(ctx: &Ctx) -> Vec<usize> {
    let p5 = ctx.low.contains("p5") || ctx.low.contains("createcanvas(");
    if !p5 || ctx.remotion { return Vec::new(); }
    let calls = [("randomseed(", re!(r"(?:^|[^\w.]|\bp\.)random\(")),
                 ("noiseseed(", re!(r"(?:^|[^\w.]|\bp\.)noise\("))];
    calls.into_iter().filter(|(seed, _)| !ctx.low.contains(seed))
        .flat_map(|(_, pattern)| ctx.lines_matching(&ctx.low, pattern)).collect()
}

fn unseeded_noise(ctx: &Ctx) -> Vec<usize> {
    let mut v = p5_unseeded(ctx);
    v.extend(ctx.lines_matching(&ctx.low, re!(r"createnoise[234]d\(\s*\)")));
    if ctx.low.contains("canvas-sketch-util/random") && !ctx.low.contains("setseed(") {
        v.extend(ctx.first_of(&["canvas-sketch-util/random"]));
    }
    if ctx.low.contains("@thi.ng/random") {
        v.extend(ctx.lines_matching(&ctx.low, re!(r"\bsystem\.\w+\(")));
    }
    v.sort_unstable();
    v.dedup();
    v
}

fn rough_unseeded(ctx: &Ctx) -> Vec<usize> {
    let rough = ["roughjs", "rough.canvas(", "rough.svg(", "rough.generator("];
    let falsy_seed = re!(r"\bseed\s*:\s*0\b").is_match(&ctx.low);
    if ctx.has_any(&rough) && (!ctx.low.contains("seed") || falsy_seed) {
        return ctx.first_of(&rough);
    }
    Vec::new()
}

fn realtime_capture(ctx: &Ctx) -> Vec<usize> {
    ctx.lines_matching(&ctx.low, re!(r"new\s+mediarecorder\(|\.capturestream\("))
}

type Detect = fn(&Ctx) -> Vec<usize>;

const COMPOSITION_DETECTORS: &[(&str, Detect)] = &[
    ("motion-remotion-native-media", remotion_native_media),
    ("motion-remotion-font-unloaded", remotion_font_unloaded),
    ("motion-delayrender-unbalanced", delayrender_unbalanced),
    ("motion-interpolate-unclamped", interpolate_unclamped),
    ("motion-hardcoded-frame-numbers", hardcoded_frame_numbers),
    ("motion-odd-dimensions", odd_dimensions),
    ("motion-text-below-floor", text_below_floor),
    ("motion-engine-wall-clock", engine_wall_clock),
    ("motion-engine-ticker", engine_ticker),
    ("motion-autoplay-timeline", autoplay_timeline),
    ("motion-tween-wallclock-update", tween_wallclock_update),
    ("motion-unseeded-noise", unseeded_noise),
    ("motion-rough-unseeded", rough_unseeded),
    ("motion-realtime-capture", realtime_capture),
];

fn encode_missing_yuv420p(ctx: &Ctx) -> Vec<usize> {
    let codecs = ["libx264", "libx265", "h264_nvenc", "hevc_nvenc", "libopenh264"];
    let containers = [".mp4\"", ".mp4'", ".mov\"", ".mov'", ".mp4`", ".mov`"];
    let reencode = ctx.has_any(&codecs) || (ctx.has_any(&containers) && !ctx.low.contains("copy"));
    if reencode && !ctx.low.contains("yuv420p") {
        return ctx.first_of(&codecs).into_iter().chain(ctx.first_of(&containers)).take(1).collect();
    }
    Vec::new()
}

fn audio_unnormalized(ctx: &Ctx) -> Vec<usize> {
    let audio = ["-c:a", "-acodec", "libopus", "libmp3lame", "-b:a"];
    if ctx.has_any(&audio) && !ctx.has_any(&["loudnorm", "ebur128"]) {
        return ctx.first_of(&audio);
    }
    Vec::new()
}

const ENCODE_DETECTORS: &[(&str, Detect)] = &[
    ("motion-encode-missing-yuv420p", encode_missing_yuv420p),
    ("motion-audio-unnormalized", audio_unnormalized),
];

fn python_unseeded_random(ctx: &Ctx) -> Vec<usize> {
    let random = ["random.", "np.random.", "numpy.random"];
    if ctx.has_any(&random) && !ctx.low.contains("seed") {
        return ctx.first_of(&random);
    }
    Vec::new()
}

const PYTHON_DETECTORS: &[(&str, Detect)] = &[("motion-python-unseeded-random", python_unseeded_random)];

pub fn detector_ids() -> impl Iterator<Item = &'static str> {
    COMPOSITION_DETECTORS.iter().chain(ENCODE_DETECTORS).chain(PYTHON_DETECTORS).map(|(id, _)| *id)
}

fn run(ctx: &Ctx, detectors: &[(&str, Detect)]) -> Vec<MotionFinding> {
    let mut out = Vec::new();
    for (id, detect) in detectors {
        let Some(r) = craft_rule(id) else { continue };
        out.extend(detect(ctx).into_iter().map(|line| MotionFinding {
            severity: r.severity,
            rule: r.id,
            file: ctx.rel.to_string(),
            line,
            message: r.message,
            fix: r.fix,
        }));
    }
    out
}

pub fn scan_composition(rel: &str, cleaned: &str, remotion: bool) -> Vec<MotionFinding> {
    run(&Ctx::new(rel, cleaned, remotion), COMPOSITION_DETECTORS)
}

pub fn scan_encode(rel: &str, text: &str) -> Vec<MotionFinding> {
    if !text.contains("ffmpeg") {
        return Vec::new();
    }
    run(&Ctx::new(rel, text, false), ENCODE_DETECTORS)
}

pub fn is_manim_scene(text: &str) -> bool {
    ["from manim import", "from manimlib import", "import manim"].iter().any(|k| text.contains(k))
}

pub fn scan_python(rel: &str, text: &str) -> Vec<MotionFinding> {
    run(&Ctx::new(rel, text, false), PYTHON_DETECTORS)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::motion::scan_motion_file;
    use std::collections::BTreeSet;

    use crate::craft_fixtures::MOTION_FIXTURES;

    fn rules_for(rel: &str, text: &str) -> Vec<&'static str> {
        scan_motion_file(rel, text).1.into_iter().map(|f| f.rule).collect()
    }

    #[test]
    fn frontend_motion_100_every_motion_rule_fires_on_bad_and_spares_good_fixture() {
        for (id, rel, bad, good) in MOTION_FIXTURES {
            assert!(rules_for(rel, bad).contains(id), "{id} must fire on {bad:?}: {:?}", rules_for(rel, bad));
            assert!(!rules_for(rel, good).contains(id), "{id} must not fire on {good:?}");
        }
    }

    #[test]
    fn frontend_motion_100_motion_tables_detectors_and_fixtures_match_one_to_one() {
        let rules: BTreeSet<&str> = MOTION_CRAFT_RULES.iter().map(|r| r.id).collect();
        let detectors: BTreeSet<&str> = detector_ids().collect();
        let fixture_ids: BTreeSet<&str> = MOTION_FIXTURES.iter().map(|f| f.0).collect();
        assert_eq!(rules, detectors);
        assert_eq!(rules, fixture_ids);
        assert_eq!(rules.len(), MOTION_CRAFT_RULES.len(), "duplicate rule ids");
        assert_eq!(fixture_ids.len(), MOTION_FIXTURES.len(), "duplicate fixture ids");
    }

    #[test]
    fn frontend_motion_100_ordinary_web_code_and_test_paths_stay_out_of_motion_scope() {
        let web = "const rec = new MediaRecorder(stream);\nconst t = clock.getElapsedTime();\nrc.rectangle(0, 0, 1, 1);";
        assert!(rules_for("src/components/Recorder.tsx", web).is_empty());
        let ffmpeg_test = "spawn(\"ffmpeg\", [\"-c:v\", \"libx264\", \"out.mp4\"]);";
        assert!(rules_for("tests/render.test.mjs", ffmpeg_test).is_empty());
        assert!(rules_for("tools/plain.py", "import random\nrandom.random()\n").is_empty());
    }
}
