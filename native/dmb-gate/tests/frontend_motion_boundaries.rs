use dmb_gate_rules::{motion::scan_motion_file, ui::scan_ui};

const PREFIXES: &[&str] = &["", "/* café 𝄞 */\n", "/* 雪 */\r\n\r\n", "/* naïve */ "];
const SPACES: &[&str] = &[" ", "\t", "\n", "\r\n", "\u{000c}"];

fn check_ui_case(
    failures: &mut Vec<String>,
    file: &str,
    source: String,
    expected: &[(&str, usize)],
) {
    let findings = scan_ui(file, &source);
    let actual: Vec<_> = findings.iter().map(|f| (f.rule, f.line)).collect();
    if actual != expected || findings.iter().any(|f| f.file != file || f.severity != "P1") {
        failures.push(format!(
            "file={file}\ninput={source:?}\nexpected={expected:?}\nactual={findings:?}"
        ));
    }
}

fn finish_ui_cases(mut failures: Vec<String>) {
    failures.sort_by_key(String::len);
    assert!(
        failures.is_empty(),
        "{} deterministic cases failed; smallest reproducible case:\n{}",
        failures.len(),
        failures.first().map(String::as_str).unwrap_or("")
    );
}

fn line_at(source: &str, marker: &str) -> usize {
    source[..source.find(marker).expect("fixture marker")].bytes().filter(|&b| b == b'\n').count() + 1
}

#[test]
fn property_accessible_svg_names_survive_attribute_order_spacing_and_utf8() {
    let mut failures = Vec::new();
    for prefix in PREFIXES {
        for space in SPACES {
            for name in [
                "aria-label=\"雪 chart\"",
                "aria-labelledby='chart-title'",
                "aria-label={ 'café chart' }",
                "aria-hidden={ true }",
                "aria-hidden='true'",
            ] {
                for reverse in [false, true] {
                    let attrs = if reverse {
                        format!("viewBox=\"0 0 1 1\"{space}{name}")
                    } else {
                        format!("{name}{space}viewBox=\"0 0 1 1\"")
                    };
                    check_ui_case(&mut failures, "Chart.tsx", format!("{prefix}<svg{space}{attrs}/>"), &[]);
                }
            }
            for body in ["<title>雪 chart</title>", "<title id='chart-title'>café</title>"] {
                check_ui_case(&mut failures, "Chart.tsx", format!("{prefix}<svg{space}viewBox='0 0 1 1'>{body}</svg>"), &[]);
            }
            for attrs in ["", "role='img'", "aria-label='  '", "aria-hidden={ false }"] {
                for body in ["<path d='M0'/>", "<title> \t </title>"] {
                    let source = format!("{prefix}<svg{space}{attrs}>{body}</svg>\n<svg><title>Named sibling</title></svg>");
                    let line = line_at(&source, "<svg");
                    check_ui_case(&mut failures, "Chart.tsx", source, &[("ui-inline-svg-unlabeled", line)]);
                }
            }
        }
    }
    finish_ui_cases(failures);
}

#[test]
fn property_jsx_boolean_focus_values_are_not_html_boolean_strings() {
    let mut failures = Vec::new();
    for prefix in PREFIXES {
        for space in SPACES {
            for ext in ["tsx", "jsx", "html"] {
                for (value, jsx_enabled) in [
                    ("", true),
                    ("={true}", true),
                    ("={false}", false),
                    ("={ true }", true),
                    ("={ false }", false),
                    ("={\nfalse\n}", false),
                    ("={\r\ntrue\r\n}", true),
                    ("=\"false\"", true),
                ] {
                    let source = format!("{prefix}<input{space}aria-label=\"Name\"{space}autoFocus{value}/>");
                    let line = line_at(&source, "autoFocus");
                    let expected = if ext != "html" && !jsx_enabled { vec![] } else { vec![("ui-autofocus", line)] };
                    check_ui_case(&mut failures, &format!("Focus.{ext}"), source, &expected);
                }
            }
        }
    }
    finish_ui_cases(failures);
}

#[test]
fn property_css_supports_requires_the_used_feature_in_the_enclosing_guard() {
    let mut failures = Vec::new();
    for prefix in PREFIXES {
        for space in SPACES {
            for (property, value) in [("animation-timeline", "view()"), ("position-anchor", "--target")] {
                for (condition, guarded) in [
                    (format!("({property}:{space}{value})"), true),
                    (format!("(display: grid) and ({property}: {value})"), true),
                    ("(display: grid)".to_string(), false),
                    (format!("not ({property}: {value})"), false),
                    (format!("(display: grid) or ({property}: {value})"), false),
                ] {
                    let source = format!("{prefix}@supports{space}{condition} {{ .a {{ {property}:{space}{value}; }} }}");
                    let marker = format!("{property}:{space}{value};");
                    let expected = if guarded { vec![] } else { vec![("ui-unguarded-newer-css", line_at(&source, &marker))] };
                    check_ui_case(&mut failures, "Feature.css", source, &expected);
                }
                for safe_first in [false, true] {
                    let safe = format!("@supports ({property}: {value}) {{ .safe {{ {property}: {value}; }} }}");
                    let bad = format!(".bad {{ {property}:{space}{value}; }}");
                    let source = if safe_first { format!("{prefix}{safe}\n{bad}") } else { format!("{prefix}{bad}\n{safe}") };
                    let line = line_at(&source, ".bad");
                    check_ui_case(&mut failures, "Feature.css", source, &[("ui-unguarded-newer-css", line)]);
                }
            }
        }
    }
    finish_ui_cases(failures);
}

#[test]
fn property_hover_transform_guards_do_not_cover_touch_or_sibling_rules() {
    let mut failures = Vec::new();
    for prefix in PREFIXES {
        for space in SPACES {
            for declaration in ["transform: rotate(2deg)", "translate: 0 2px", "scale: 1.05"] {
                for (condition, guarded) in [
                    ("(hover: hover)", true),
                    ("(hover: none)", false),
                    ("not all and (hover: hover)", false),
                    ("(hover: hover), (pointer: coarse)", false),
                ] {
                    let source = format!("{prefix}@media{space}{condition} {{ .a:hover {{ {declaration}; }} }}");
                    let expected = if guarded { vec![] } else { vec![("ui-hover-motion-on-touch", line_at(&source, ".a:hover"))] };
                    check_ui_case(&mut failures, "Hover.css", source, &expected);
                }
                for safe_first in [false, true] {
                    let safe = format!("@media (hover: hover) {{ .safe:hover {{ {declaration}; }} }}");
                    let bad = format!(".bad:hover {{{space}{declaration}; }}");
                    let source = if safe_first { format!("{prefix}{safe}\n{bad}") } else { format!("{prefix}{bad}\n{safe}") };
                    let line = line_at(&source, ".bad:hover");
                    check_ui_case(&mut failures, "Hover.css", source, &[("ui-hover-motion-on-touch", line)]);
                }
            }
        }
    }
    finish_ui_cases(failures);
}

#[test]
fn property_motion_safe_transformation_is_local_to_each_animated_utility() {
    let mut failures = Vec::new();
    for prefix in PREFIXES {
        for space in SPACES {
            for utility in ["animate-in", "animate-bounce", "motion-preset-slide-right"] {
                for variant in ["", "hover:", "md:hover:"] {
                    let unsafe_class = format!("{variant}{utility}");
                    let safe_class = format!("{variant}motion-safe:{utility}");
                    for quote in ["\"", "'"] {
                        let tag = |class: &str| format!("<div className={quote}{class}{quote}/>");
                        check_ui_case(&mut failures, "Motion.tsx", format!("{prefix}{}", tag(&safe_class)), &[]);
                        let source = format!("{prefix}{}", tag(&unsafe_class));
                        let line = line_at(&source, "className");
                        check_ui_case(&mut failures, "Motion.tsx", source, &[("ui-tailwind-motion-no-safe-variant", line)]);
                        for safe_first in [false, true] {
                            let source = if safe_first {
                                format!("{prefix}{}{space}{}", tag(&safe_class), tag(&unsafe_class))
                            } else {
                                format!("{prefix}{}{space}{}", tag(&unsafe_class), tag(&safe_class))
                            };
                            let marker = format!("className={quote}{unsafe_class}");
                            let line = line_at(&source, &marker);
                            check_ui_case(&mut failures, "Motion.tsx", source, &[("ui-tailwind-motion-no-safe-variant", line)]);
                        }
                    }
                    let source = format!("{prefix}<div className=\"{unsafe_class}{space}motion-reduce:animate-none\"/>");
                    check_ui_case(&mut failures, "Motion.tsx", source, &[]);
                }
            }
        }
    }
    finish_ui_cases(failures);
}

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
