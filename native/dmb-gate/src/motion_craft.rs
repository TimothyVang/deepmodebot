use crate::motion::MotionFinding;
use crate::craft_scan::{arguments, call_bodies, Lines};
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
    detector: Detector,
}

#[derive(Clone, Copy)]
enum Detector {
    Composition(fn(&Ctx) -> Vec<usize>),
    Encode(fn(&crate::encode::Output) -> bool),
    Python(fn(&Ctx) -> Vec<usize>),
}

const fn rule(
    id: &'static str,
    detector: Detector,
    severity: &'static str,
    message: &'static str,
    fix: &'static str,
    sources: &'static [&'static str],
) -> MotionCraftRule {
    MotionCraftRule { id, severity, message, fix, sources, detector }
}

pub const MOTION_CRAFT_RULES: &[MotionCraftRule] = &[
    rule("motion-remotion-native-media", Detector::Composition(remotion_native_media), "P1", "Native <img>/<video>/<audio> in a Remotion composition is not awaited before the frame is captured (blank or flickering frames).", "Use Remotion <Img>, <Video> (@remotion/media) or <OffthreadVideo>, and <Audio> so every asset blocks the render until loaded.", &["remotion-dev/remotion"]),
    rule("motion-remotion-font-unloaded", Detector::Composition(remotion_font_unloaded), "P1", "Web font loaded in a Remotion composition without loadFont()/delayRender(); early frames render in the fallback face.", "Load fonts with @remotion/google-fonts or @remotion/fonts loadFont(), or wrap FontFace loading in delayRender()/continueRender().", &["remotion-dev/remotion"]),
    rule("motion-delayrender-unbalanced", Detector::Composition(delayrender_unbalanced), "P1", "delayRender() without a matching continueRender()/cancelRender() makes the render hang until timeout.", "Pair every delayRender handle with continueRender(handle) on success and cancelRender(err) on failure.", &["remotion-dev/remotion"]),
    rule("motion-interpolate-unclamped", Detector::Composition(interpolate_unclamped), "P1", "interpolate() without extrapolateLeft/extrapolateRight keeps extrapolating past its input range (opacity > 1, overshooting positions).", "Pass { extrapolateLeft: 'clamp', extrapolateRight: 'clamp' } unless extrapolation is intended.", &["remotion-dev/remotion"]),
    rule("motion-hardcoded-frame-numbers", Detector::Composition(hardcoded_frame_numbers), "P1", "Literal frame ranges with no fps reference break timing when the composition fps changes.", "Derive frames from seconds: const { fps } = useVideoConfig(); interpolate(frame, [0, 1.5 * fps], ...).", &["motion-canvas/motion-canvas", "midrender/revideo"]),
    rule("motion-odd-dimensions", Detector::Composition(odd_dimensions), "P1", "Odd composition width/height cannot be encoded as H.264 yuv420p.", "Use even width and height (e.g. 1920x1080, 1080x1920).", &["remotion-dev/remotion"]),
    rule("motion-text-below-floor", Detector::Composition(text_below_floor), "P1", "Composition text under 40 px is unreadable at 1080p playback and after platform re-encoding.", "Keep headlines >= 84 px and captions >= 56 px at 1080p (scale for other sizes).", &["remotion-dev/remotion"]),
    rule("motion-engine-wall-clock", Detector::Composition(engine_wall_clock), "P0", "Engine wall clock (THREE.Clock, clock.getElapsedTime/getDelta, state.clock, p5 millis()) makes frames depend on render speed.", "Derive time from the frame index: t = frame / fps (useCurrentFrame() / seek(t)).", &["pmndrs/react-three-fiber", "processing/p5.js"]),
    rule("motion-engine-ticker", Detector::Composition(engine_ticker), "P1", "Engine ticker callbacks (PIXI app.ticker, gsap.ticker) advance on wall-clock deltas, not on the rendered frame.", "Stop the ticker and render explicitly per frame (app.ticker.stop(); app.render() with frame-derived state).", &["pixijs/pixijs"]),
    rule("motion-autoplay-timeline", Detector::Composition(autoplay_timeline), "P1", "Autoplaying timeline (.play(), autoplay: true, unpaused gsap.timeline) runs on real time instead of being seeked per frame.", "Create timelines paused and drive them from the frame: tl.seek(frame / fps), sequence.position = t, anim.goToAndStop(frame, true).", &["heygen-com/hyperframes", "theatre-js/theatre", "mojs/mojs"]),
    rule("motion-tween-wallclock-update", Detector::Composition(tween_wallclock_update), "P1", "TWEEN.update()/group.update() with no time argument reads performance.now().", "Pass the frame-derived time: group.update(frame / fps * 1000).", &["tweenjs/tween.js"]),
    rule("motion-unseeded-noise", Detector::Composition(unseeded_noise), "P1", "p5 random()/noise(), simplex-noise createNoise*(), canvas-sketch-util random or @thi.ng/random SYSTEM without a seed changes every render.", "Seed it: randomSeed(n)/noiseSeed(n), createNoise2D(alea(seed)), random.setSeed(seed), new SFC32(seed).", &["processing/p5.js", "mattdesl/canvas-sketch-util", "thi-ng/umbrella"]),
    rule("motion-rough-unseeded", Detector::Composition(rough_unseeded), "P1", "rough.js shapes without a seed re-randomize their sketchy strokes on every frame (unwanted boil).", "Pass a stable per-shape seed option (rc.rectangle(x, y, w, h, { seed })).", &["rough-stuff/rough", "excalidraw/excalidraw"]),
    rule("motion-realtime-capture", Detector::Composition(realtime_capture), "P1", "MediaRecorder/canvas.captureStream() records in real time and drops frames under load.", "Render frame-by-frame with explicit timestamps (CCapture, Remotion renderer, Mediabunny CanvasSource.add(timestamp, duration)).", &["spite/ccapture.js", "Vanilagy/mediabunny"]),
    rule("motion-encode-missing-yuv420p", Detector::Encode(|output| output.missing_yuv420p), "P1", "H.264/H.265 ffmpeg encode without -pix_fmt yuv420p produces yuv444 output many players and platforms reject.", "Add -pix_fmt yuv420p to the encode arguments.", &["ffmpegwasm/ffmpeg.wasm"]),
    rule("motion-audio-unnormalized", Detector::Encode(|output| output.unnormalized_audio), "P1", "ffmpeg audio export without loudness normalization ships uneven loudness.", "Add -af loudnorm=I=-14:TP=-1:LRA=11 (two-pass for finals).", &["Vincentwei1021/video-shotcraft"]),
    rule("motion-python-unseeded-random", Detector::Python(python_unseeded_random), "P1", "Manim scene uses random/numpy.random without a seed; re-renders change.", "Seed once (random.seed(n), np.random.seed(n)/default_rng(n)) or set config.seed.", &["ManimCommunity/manim"]),
];

pub fn craft_rule(id: &str) -> Option<&'static MotionCraftRule> {
    MOTION_CRAFT_RULES.iter().find(|r| r.id == id)
}

struct Ctx<'a> {
    rel: &'a str,
    text: &'a str,
    low: String,
    lines: Lines,
    remotion: bool,
}

impl<'a> Ctx<'a> {
    fn new(rel: &'a str, text: &'a str, remotion: bool) -> Self {
        Ctx { rel, text, low: text.to_ascii_lowercase(), lines: Lines::new(text), remotion }
    }

    fn has_any(&self, needles: &[&str]) -> bool {
        needles.iter().any(|n| self.low.contains(n))
    }

    fn first_of(&self, needles: &[&str]) -> Vec<usize> {
        needles.iter().filter_map(|n| self.low.find(n)).min().map(|o| vec![self.lines.line(o)]).unwrap_or_default()
    }
}

fn remotion_only(ctx: &Ctx, f: impl FnOnce() -> Vec<usize>) -> Vec<usize> {
    if ctx.remotion { f() } else { Vec::new() }
}

fn remotion_native_media(ctx: &Ctx) -> Vec<usize> {
    remotion_only(ctx, || ctx.lines.lines_matching(ctx.text, re!(r"<(?:img|video|audio)\b")))
}

fn remotion_font_unloaded(ctx: &Ctx) -> Vec<usize> {
    remotion_only(ctx, || {
        if ctx.has_any(&["loadfont(", "delayrender("]) {
            return Vec::new();
        }
        ctx.first_of(&["@font-face", "fonts.googleapis.com", "new fontface("])
    })
}

fn delay_binding<'a>(text: &'a str, assignments: &[regex::Captures<'a>], off: usize) -> Option<(usize, &'a str, bool)> {
    let preceding = assignments.partition_point(|cap| cap.get(0).expect("assignment capture").end() <= off);
    let cap = assignments.get(preceding.checked_sub(1)?)?;
    let name = cap.get(1).or_else(|| cap.get(2))?.as_str();
    let start = cap.get(0)?.end();
    let initializer = &text[start..off];
    let direct = re!(r"^\s*(?:(?:React\s*\.\s*)?use(?:State|Memo|Ref)\s*\(\s*)?(?:\(\s*\)\s*=>\s*\{?\s*(?:return\s+)?)?\s*$");
    direct.is_match(initializer).then(|| (start, name, re!(r"\buseRef\s*\(").is_match(initializer)))
}

fn delayrender_unbalanced(ctx: &Ctx) -> Vec<usize> {
    if !ctx.text.contains("delayRender") {
        return Vec::new();
    }
    let continued: Vec<_> = call_bodies(ctx.text, re!(r"\bcontinueRender\s*\("))
        .filter_map(|(off, body)| arguments(body).next().map(|arg| (off, arg)))
        .collect();
    let assignment = re!(r"\b(?:const|let|var)\s+(?:\[\s*([A-Za-z_$][\w$]*)\s*(?:,[^\]]*)?\]|([A-Za-z_$][\w$]*))\s*=\s*");
    let assignments: Vec<_> = assignment.captures_iter(ctx.text).collect();
    let lazy_handles = call_bodies(ctx.text, re!(r"\b(?:React\s*\.\s*)?use(?:State|Memo)\s*\("))
        .filter(|(_, body)| arguments(body).next() == Some("delayRender"));
    call_bodies(ctx.text, re!(r"\bdelayRender\s*\("))
        .chain(lazy_handles)
        .filter(|(off, _)| {
            let Some((start, name, reference)) = delay_binding(ctx.text, &assignments, *off) else { return true };
            !continued.iter().any(|&(end, argument)| {
                let handle = if reference { argument.strip_suffix(".current").map(str::trim) } else { Some(argument) };
                end > *off && handle == Some(name) && !crate::craft_scan::leaves_scope(&ctx.text[start..end])
            })
        })
        .map(|(off, _)| ctx.lines.line(off))
        .collect()
}

fn interpolate_unclamped(ctx: &Ctx) -> Vec<usize> {
    remotion_only(ctx, || {
        call_bodies(&ctx.low, re!(r"\binterpolate\("))
            .filter(|(_, body)| !body.contains("extrapolate"))
            .map(|(off, _)| ctx.lines.line(off))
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
        .map(|c| ctx.lines.line(c.get(0).map_or(0, |m| m.start())))
        .take(1)
        .collect()
}

fn odd_dimensions(ctx: &Ctx) -> Vec<usize> {
    let dims = re!(r"\s(?:width|height)\s*=\s*\{\s*(\d+)\s*\}");
    let mut lines = Vec::new();
    for tag in re!(r"<Composition(?:\s[^<>]*?)?/?>").find_iter(ctx.text) {
        for cap in dims.captures_iter(tag.as_str()) {
            if cap[1].parse::<u32>().is_ok_and(|n| n % 2 == 1) {
                lines.push(ctx.lines.line(tag.start() + cap.get(1).expect("dimension capture").start()));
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
            .map(|c| ctx.lines.line(c.get(0).map_or(0, |m| m.start())))
            .collect();
        v.dedup();
        v
    })
}

fn engine_wall_clock(ctx: &Ctx) -> Vec<usize> {
    let re = re!(r"new\s+(?:three\.)?clock\(|\.getelapsedtime\(|\.getdelta\(|\bclock\.elapsedtime\b|(?:^|[^\w.])millis\(\)");
    ctx.lines.lines_matching(&ctx.low, re)
}

fn engine_ticker(ctx: &Ctx) -> Vec<usize> {
    ctx.lines.lines_matching(&ctx.low, re!(r"\bticker\.add\("))
}

fn unpaused_gsap_timelines(ctx: &Ctx) -> Vec<usize> {
    call_bodies(ctx.text, re!(r"\bgsap\s*\.\s*timeline\s*\("))
        .filter(|(_, body)| {
            let Some(options) = arguments(body).next() else { return true };
            let Some(properties) = options.strip_prefix('{').and_then(|s| s.strip_suffix('}')) else { return true };
            let mut paused = false;
            for property in arguments(properties) {
                if let Some((_, value)) = property.split_once(':').filter(|(key, _)| matches!(key.trim(), "paused" | "'paused'" | "\"paused\"")) {
                    paused = value.trim() == "true";
                } else if property.starts_with("...") {
                    paused = false;
                }
            }
            !paused
        })
        .map(|(off, _)| ctx.lines.line(off))
        .collect()
}

fn autoplay_timeline(ctx: &Ctx) -> Vec<usize> {
    let mut v = ctx.lines.lines_matching(&ctx.low, re!(r"\.play\(\s*\)|autoplay\s*[:=]\s*\{?\s*true"));
    v.extend(unpaused_gsap_timelines(ctx));
    v.sort_unstable();
    v.dedup();
    v
}

fn tween_wallclock_update(ctx: &Ctx) -> Vec<usize> {
    ctx.lines.lines_matching(&ctx.low, re!(r"\b(?:tween|group|tweens|tweengroup)\.update\(\s*\)"))
}

fn p5_unseeded(ctx: &Ctx) -> Vec<usize> {
    let p5 = ctx.low.contains("p5") || ctx.low.contains("createcanvas(");
    if !p5 || ctx.remotion { return Vec::new(); }
    let calls = [("randomseed(", re!(r"(?:^|[^\w.]|\bp\.)random\(")),
                 ("noiseseed(", re!(r"(?:^|[^\w.]|\bp\.)noise\("))];
    calls.into_iter().filter(|(seed, _)| !ctx.low.contains(seed))
        .flat_map(|(_, pattern)| ctx.lines.lines_matching(&ctx.low, pattern)).collect()
}

fn unseeded_noise(ctx: &Ctx) -> Vec<usize> {
    let mut v = p5_unseeded(ctx);
    v.extend(ctx.lines.lines_matching(&ctx.low, re!(r"createnoise[234]d\(\s*\)")));
    if ctx.low.contains("canvas-sketch-util/random") && !ctx.low.contains("setseed(") {
        v.extend(ctx.first_of(&["canvas-sketch-util/random"]));
    }
    if ctx.low.contains("@thi.ng/random") {
        v.extend(ctx.lines.lines_matching(&ctx.low, re!(r"\bsystem\.\w+\(")));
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
    ctx.lines.lines_matching(&ctx.low, re!(r"new\s+mediarecorder\(|\.capturestream\("))
}


fn python_unseeded_random(ctx: &Ctx) -> Vec<usize> {
    let random = ["random.", "np.random.", "numpy.random"];
    if ctx.has_any(&random) && !ctx.low.contains("seed") {
        return ctx.first_of(&random);
    }
    Vec::new()
}

pub fn detector_ids() -> impl Iterator<Item = &'static str> {
    MOTION_CRAFT_RULES.iter().map(|rule| rule.id)
}

fn finding(rel: &str, rule: &MotionCraftRule, line: usize) -> MotionFinding {
    MotionFinding {
        severity: rule.severity,
        rule: rule.id,
        file: rel.to_string(),
        line,
        message: rule.message,
        fix: rule.fix,
    }
}

fn run(ctx: &Ctx, python: bool) -> Vec<MotionFinding> {
    let mut out = Vec::new();
    for rule in MOTION_CRAFT_RULES {
        let detect = match (python, rule.detector) {
            (false, Detector::Composition(detect)) | (true, Detector::Python(detect)) => detect,
            _ => continue,
        };
        out.extend(detect(ctx).into_iter().map(|line| finding(ctx.rel, rule, line)));
    }
    out
}

pub fn scan_composition(rel: &str, cleaned: &str, remotion: bool) -> Vec<MotionFinding> {
    run(&Ctx::new(rel, cleaned, remotion), false)
}

pub fn scan_encode(rel: &str, cleaned: &str) -> Vec<MotionFinding> {
    let outputs = crate::encode::encodes(cleaned);
    if outputs.is_empty() {
        return Vec::new();
    }
    let lines = Lines::new(cleaned);
    let mut out = Vec::new();
    for rule in MOTION_CRAFT_RULES {
        if let Detector::Encode(detect) = rule.detector {
            out.extend(outputs.iter().filter(|output| detect(output))
                .map(|output| finding(rel, rule, lines.line(output.offset))));
        }
    }
    out
}

pub fn is_manim_scene(text: &str) -> bool {
    ["from manim import", "from manimlib import", "import manim"].iter().any(|k| text.contains(k))
}

pub fn scan_python(rel: &str, text: &str) -> Vec<MotionFinding> {
    run(&Ctx::new(rel, text, false), true)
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
    fn frontend_motion_100_delay_handles_pair_individually_and_case_sensitively() {
        let text = "const Ready = delayRender();\ncontinueRender(Ready);\nconst ready = delayRender();\ncancelRender(error);";
        assert_eq!(delayrender_unbalanced(&Ctx::new("", text, true)), vec![3]);
        for tail in ["continueRender(other)", "continueRender(ready)", "continueRender('Ready')", "'continueRender(Ready)'", "cancelRender(error)"] {
            let text = format!("const Ready = delayRender();\n{tail};");
            assert_eq!(delayrender_unbalanced(&Ctx::new("", &text, true)), vec![1], "{tail}");
        }
        let shadowed = "function a(){ const h = delayRender(); }\nfunction b(){ const h = delayRender(); continueRender(h); }";
        assert_eq!(delayrender_unbalanced(&Ctx::new("", shadowed, true)), vec![1]);
        let text = "const first = delayRender()\nconst second = delayRender()\ncontinueRender(first)";
        assert_eq!(delayrender_unbalanced(&Ctx::new("", text, true)), vec![2]);
    }

    #[test]
    fn frontend_motion_100_delay_handles_support_lazy_callbacks_and_refs() {
        for text in [
            "const [h] = useState(() => delayRender('font)')); load().then(() => continueRender(h));",
            "const [h] = React.useState(() => { return delayRender(); }); load().then(() => continueRender(h));",
            "const h = useMemo(() => delayRender(), []); continueRender(h);",
            "const h = useRef(delayRender()); continueRender(h.current);",
            "const [h] = useState(delayRender); continueRender(h);",
        ] {
            assert!(delayrender_unbalanced(&Ctx::new("", text, true)).is_empty(), "{text}");
        }
        let text = "const [h] = useState(delayRender); continueRender(H);";
        assert_eq!(delayrender_unbalanced(&Ctx::new("", text, true)), vec![1]);
    }

    #[test]
    fn frontend_motion_100_gsap_pause_is_explicit_and_local() {
        let text = "gsap.timeline({paused: true});\ngsap.timeline({paused: false});\ngsap.timeline({nested: {paused: true}});\ngsap.timeline({label: 'paused: true'});\ngsap.timeline();";
        assert_eq!(unpaused_gsap_timelines(&Ctx::new("", text, false)), vec![2, 3, 4, 5]);
        for options in ["{paused: True}", "{paused: 'true'}", "{paused: trueValue}", "{paused: true, paused: false}", "{paused: true, ...defaults}"] {
            let text = format!("gsap.timeline({options});");
            assert_eq!(unpaused_gsap_timelines(&Ctx::new("", &text, false)), vec![1], "{options}");
        }
        assert!(unpaused_gsap_timelines(&Ctx::new("", "gsap.timeline({nested: fn(')'), paused: true});", false)).is_empty());
        assert!(unpaused_gsap_timelines(&Ctx::new("", "gsap.timeline({'paused': true});", false)).is_empty());
        let text = "import {gsap} from 'gsap';\ngsap.timeline({/* paused: true */});\ngsap.timeline({paused: true});";
        let lines: Vec<_> = scan_motion_file("compositions/Timeline.ts", text).1.into_iter()
            .filter(|f| f.rule == "motion-autoplay-timeline").map(|f| f.line).collect();
        assert_eq!(lines, vec![2]);
    }

    #[test]
    fn frontend_motion_100_encode_guards_and_outputs_are_independent() {
        assert!(scan_encode("tools/render.mjs", "const text = 'libx264 -c:a aac';").is_empty());
        let text = "spawn('ffmpeg', ['-i', 'in.mov', '-c:v', 'libx264', '-pix_fmt', 'yuv420p', 'a.mp4']);\nspawn('ffmpeg', ['-i', 'in.mov', '-c:v', 'libx264', 'b.mp4']);";
        let lines: Vec<_> = scan_encode("tools/render.mjs", text).into_iter()
            .filter(|f| f.rule == "motion-encode-missing-yuv420p").map(|f| f.line).collect();
        assert_eq!(lines, vec![2]);
        let mixed = "spawn('FFMPEG', ['-i', 'in.mov', '-c:v', 'libx264', 'out.mp4']);";
        assert!(scan_encode("tools/render.mjs", mixed).iter().any(|f| f.rule == "motion-encode-missing-yuv420p"));
        let frames = "spawn('ffmpeg', ['-i', 'input.mp4', 'frames/%04d.png']);";
        assert!(scan_encode("tools/render.mjs", frames).is_empty());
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
