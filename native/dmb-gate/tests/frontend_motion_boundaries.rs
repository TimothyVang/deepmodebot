use dmb_gate::{motion::scan_motion_file, ui::scan_ui};

#[test]
fn frontend_motion_100_color_units_and_cascade_do_not_invert_contrast_verdicts() {
    let bad = ".label { color: rgb(100% 100% 100%); background: white; }";
    let good = ".label { color: white; color: oklch(1% 0 0); background: white; }";
    assert!(scan_ui("card.css", bad).iter().any(|f| f.rule == "ui-static-low-contrast"));
    assert!(!scan_ui("card.css", good).iter().any(|f| f.rule == "ui-static-low-contrast"));
}

#[test]
fn frontend_motion_100_hidden_controls_and_opt_out_media_do_not_block() {
    let page = r#"<input disabled aria-hidden="true"/><button tabIndex={-1} aria-hidden="true"/>
        <video autoPlay={false}/><audio autoPlay muted/><video autoPlay controls/>"#;
    assert!(!scan_ui("player.tsx", page).iter().any(|f| matches!(f.rule, "ui-aria-hidden-focusable" | "ui-autoplay-media-unmuted")));
}

#[test]
fn frontend_motion_100_image_and_composition_dimensions_are_independent() {
    let scene = "import { Composition, Img } from 'remotion';\n<Composition width={1280} height={720}/><Img width={301} height={201}/>";
    assert!(!scan_motion_file("compositions/frame.tsx", scene).1.iter().any(|f| f.rule == "motion-odd-dimensions"));
}

#[test]
fn frontend_motion_100_random_seed_does_not_seed_p5_noise() {
    let drawing = "new p5(p => { p.randomSeed(7); p.draw = () => p.noise(1); });";
    assert!(scan_motion_file("compositions/field.js", drawing).1.iter().any(|f| f.rule == "motion-unseeded-noise"));
}

#[test]
fn frontend_motion_100_quoted_delimiters_do_not_hide_following_calls() {
    let code = r#"import {useFrame} from '@react-three/fiber';
useFrame(() => {
  debug(")");
  setAngle(1);
});"#;
    let hits = scan_ui("Scene.tsx", code);
    assert!(hits.iter().any(|f| f.rule == "ui-r3f-setstate-in-useframe" && f.line == 4), "{hits:?}");

    let scene = r#"import {interpolate} from 'remotion';
const alpha = interpolate(frame, [0, 1], [0, 1], {easing: choose(')'), extrapolateRight: 'clamp'});
const beta = interpolate(frame, [0, 1], [0, 1]);"#;
    let (_, findings) = scan_motion_file("compositions/alpha.ts", scene);
    let lines: Vec<_> = findings.iter().filter(|f| f.rule == "motion-interpolate-unclamped")
        .map(|f| f.line).collect();
    assert_eq!(lines, [3]);
}

#[test]
fn frontend_motion_100_python_comments_do_not_supply_seeds_or_encode_flags() {
    let scene = r#"from manim import *
import random
# random.seed(10)
point = random.random()
subprocess.run(["FFMPEG", "-i", "take#2.png", "-c:v", "libx264", "out.mp4"]) # -pix_fmt yuv420p"#;
    let (is_scene, hits) = scan_motion_file("tools/movie.py", scene);
    assert!(is_scene);
    assert!(hits.iter().any(|f| f.rule == "motion-python-unseeded-random" && f.line == 4), "{hits:?}");
    assert!(hits.iter().any(|f| f.rule == "motion-encode-missing-yuv420p" && f.line == 5), "{hits:?}");
}
