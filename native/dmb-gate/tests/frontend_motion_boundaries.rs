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
