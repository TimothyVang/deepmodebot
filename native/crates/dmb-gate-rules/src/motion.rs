use crate::motion_craft;
use dmb_gate_base::util::{
    advance_c_like_scanner, json_escape, normalize_rel, parallel_map, walk_files, CScanState,
    SKIP_DIRS,
};
use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;

const STORYBOARD_MD: &str =
    include_str!("../../../../plugins/deepmodebot/skills/motion-graphics/assets/templates/STORYBOARD.md");

pub const MOTION_EXTS: &[&str] = &["ts", "tsx", "js", "jsx", "mjs", "cjs", "css", "scss", "py"];

const STORYBOARD_CANDIDATES: &[&str] = &[
    "STORYBOARD.md",
    "docs/STORYBOARD.md",
    ".deepmodebot/storyboard.md",
    "MOTION_SPEC.md",
    "docs/MOTION_SPEC.md",
    ".deepmodebot/motion-spec.md",
];

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct MotionFinding {
    pub severity: &'static str,
    pub rule: &'static str,
    pub file: String,
    pub line: usize,
    pub message: &'static str,
    pub fix: &'static str,
}

fn strip_comments_keep_lines(text: &str) -> String {
    let bytes = text.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut state = CScanState::Normal;
    let mut i = 0;
    while i < bytes.len() {
        i = advance_c_like_scanner(bytes, i, &mut state, true, false, &mut out);
    }
    String::from_utf8(out).unwrap_or_else(|e| String::from_utf8_lossy(e.as_bytes()).into_owned())
}

pub fn has_storyboard(root: &Path) -> bool {
    STORYBOARD_CANDIDATES.iter().any(|rel| root.join(rel).is_file())
}

pub fn is_remotion_file(text: &str) -> bool {
    text.contains("from 'remotion'")
        || text.contains("from \"remotion\"")
        || text.contains("@remotion/")
        || text.contains("useCurrentFrame(")
}

fn is_excluded_motion_path(low: &str) -> bool {
    low.contains("/tests/")
        || low.contains("/__tests__/")
        || low.contains("/fixtures/")
        || low.starts_with("tests/")
        || low.starts_with("evals/")
        || low.starts_with("plugins/deepmodebot/")
}

pub fn is_motion_graphics_file(rel: &str, text: &str) -> bool {
    let low = rel.replace('\\', "/").to_ascii_lowercase();
    if is_excluded_motion_path(&low) || low.ends_with(".py") {
        return false;
    }
    if is_remotion_file(text)
        || text.contains("@react-three/rapier")
        || text.contains("@react-three/postprocessing")
        || text.contains("p5.brush")
        || text.contains("pixelfx")
        || text.contains("hyperframes")
        || text.contains("boilSeed(")
        || text.contains("beatF(")
    {
        return true;
    }
    low.starts_with("remotion/")
        || low.contains("/remotion/")
        || low.starts_with("compositions/")
        || low.contains("/compositions/")
}

fn has_css_motion_in_remotion(line: &str) -> bool {
    let low = line.to_ascii_lowercase();
    if low.contains("@keyframes")
        || low.contains("transitionproperty")
        || low.contains("transition-all")
        || low.contains("transition-transform")
        || low.contains("transition-opacity")
        || low.contains("transition-colors")
        || low.contains("animate-bounce")
        || low.contains("animate-pulse")
        || low.contains("animate-spin")
        || low.contains("animate-ping")
    {
        return true;
    }
    let Some(idx) = low.find("transition") else {
        return false;
    };
    let tail = low[idx + "transition".len()..].trim_start();
    if !tail.starts_with(':') {
        return false;
    }
    let val = tail[1..].trim_start();
    !val.starts_with("none") && !val.starts_with("'none'") && !val.starts_with("\"none\"")
}

fn has_unbaked_useframe_delta(line: &str) -> bool {
    let Some(pos) = line.find("useFrame(") else {
        return false;
    };
    let rest = &line[pos + "useFrame(".len()..];
    if rest.contains("fixedStep") || rest.contains("baked") {
        return false;
    }
    let Some(arrow) = rest.find("=>") else {
        return false;
    };
    let params = &rest[..arrow];
    let Some(comma) = params.find(',') else {
        return false;
    };
    let second = params[comma + 1..].trim().trim_matches(|c| c == '(' || c == ')');
    !second.is_empty() && !second.starts_with('_')
}

fn scan_motion_line(
    rel: &str,
    line_no: usize,
    line: &str,
    remotion: bool,
    out: &mut Vec<MotionFinding>,
) {
    let push = |out: &mut Vec<MotionFinding>,
                severity: &'static str,
                rule: &'static str,
                message: &'static str,
                fix: &'static str| {
        out.push(MotionFinding {
            severity,
            rule,
            file: rel.to_string(),
            line: line_no,
            message,
            fix,
        });
    };
    if line.contains("Math.random(") {
        push(
            out,
            "P0",
            "motion-nondeterministic-random",
            "Unseeded Math.random() breaks deterministic parallel frame rendering.",
            "Use seeded PRNG, Remotion random(seed), hash(i), or boilSeed(key) per skill://motion-graphics.",
        );
    }
    if line.contains("Date.now(") || line.contains("performance.now(") || line.contains("new Date(") {
        push(
            out,
            "P0",
            "motion-wall-clock-time",
            "Wall-clock time (Date.now/performance.now/new Date) breaks pure f(t) video rendering.",
            "Derive every transform, seed, and transition purely from frame / t (useCurrentFrame or seek(t)).",
        );
    }
    if line.contains("setInterval(")
        || line.contains("setTimeout(")
        || line.contains("requestAnimationFrame(")
    {
        push(
            out,
            "P1",
            "motion-timer-or-raf-loop",
            "Timer or requestAnimationFrame accumulation diverges during headless frame seeking.",
            "Replace timers/rAF with pure frame-indexed math f(frame) per skill://motion-graphics.",
        );
    }
    if remotion && has_css_motion_in_remotion(line) {
        push(
            out,
            "P1",
            "motion-css-transition-in-remotion",
            "CSS transitions, @keyframes, or Tailwind animate-* do not advance reliably during Remotion renders.",
            "Drive styles with interpolate() or spring() from useCurrentFrame() per skill://motion-graphics.",
        );
    }
    if has_unbaked_useframe_delta(line) {
        push(
            out,
            "P1",
            "motion-unbaked-physics-delta",
            "useFrame(_, delta) mutation in a video composition causes frame divergence across render workers.",
            "Pre-bake Rapier/3D transforms to keyframes or step deterministically at fixed 1/fps per frame.",
        );
    }
}

pub fn scan_motion(rel: &str, text: &str) -> Vec<MotionFinding> {
    let mut findings = Vec::new();
    if is_motion_graphics_file(rel, text) {
        let cleaned = strip_comments_keep_lines(text);
        if is_motion_graphics_file(rel, &cleaned) {
            scan_composition(rel, &cleaned, &mut findings);
        }
    }
    findings
}

fn scan_composition(rel: &str, cleaned: &str, findings: &mut Vec<MotionFinding>) {
    let remotion = is_remotion_file(cleaned);
    for (idx, line) in cleaned.lines().enumerate() {
        scan_motion_line(rel, idx + 1, line, remotion, findings);
    }
    findings.extend(motion_craft::scan_composition(rel, cleaned, remotion));
}

pub fn scan_motion_file(rel: &str, text: &str) -> (bool, Vec<MotionFinding>) {
    let low = rel.replace('\\', "/").to_ascii_lowercase();
    if is_excluded_motion_path(&low) {
        return (false, Vec::new());
    }
    if low.ends_with(".py") {
        return scan_python_file(rel, text);
    }
    let candidate = is_motion_graphics_file(rel, text);
    if !candidate && !crate::encode::mentions_ffmpeg(text) {
        return (false, Vec::new());
    }
    let cleaned = strip_comments_keep_lines(text);
    let mut found = motion_craft::scan_encode(rel, &cleaned);
    let is_motion = candidate && is_motion_graphics_file(rel, &cleaned);
    if is_motion {
        scan_composition(rel, &cleaned, &mut found);
    }
    (is_motion, found)
}

fn scan_python_file(rel: &str, text: &str) -> (bool, Vec<MotionFinding>) {
    if !motion_craft::is_manim_scene(text) && !crate::encode::mentions_ffmpeg(text) {
        return (false, Vec::new());
    }
    let source = crate::craft_scan::python_source(text);
    let mut found = motion_craft::scan_encode(rel, &source);
    let manim = motion_craft::is_manim_scene(&source);
    if manim {
        found.extend(motion_craft::scan_python(rel, &source));
    }
    (manim, found)
}

fn init_storyboard(root: &Path, overwrite: bool, json_mode: bool) -> ExitCode {
    let target = root.join("STORYBOARD.md");
    if target.is_file() && !overwrite {
        if json_mode {
            println!(
                "{{\"ok\":true,\"status\":\"exists\",\"path\":{}}}",
                json_escape(&target.to_string_lossy())
            );
        } else {
            println!("dmb-gate motion init [OK]: STORYBOARD.md already exists (pass --overwrite to replace)");
        }
        return ExitCode::SUCCESS;
    }
    if let Err(e) = fs::write(&target, STORYBOARD_MD) {
        eprintln!("dmb-gate motion init error: {e}");
        return ExitCode::from(1);
    }
    if json_mode {
        println!(
            "{{\"ok\":true,\"status\":\"created\",\"path\":{}}}",
            json_escape(&target.to_string_lossy())
        );
    } else {
        println!("dmb-gate motion init [OK]: created {}", target.display());
    }
    ExitCode::SUCCESS
}

fn collect_motion_targets(root: &Path, explicit_files: &[String], target_path: Option<&str>) -> Vec<PathBuf> {
    if !explicit_files.is_empty() {
        return explicit_files
            .iter()
            .map(|f| {
                let p = PathBuf::from(f);
                if p.is_absolute() { p } else { root.join(p) }
            })
            .filter(|p| p.is_file())
            .collect();
    }
    let scan_root = target_path
        .map(|p| {
            let pb = PathBuf::from(p);
            if pb.is_absolute() { pb } else { root.join(pb) }
        })
        .unwrap_or_else(|| root.to_path_buf());
    if scan_root.is_file() {
        return vec![scan_root];
    }
    walk_files(&scan_root, Some(MOTION_EXTS), SKIP_DIRS)
}

fn format_motion_report_json(
    findings: &[MotionFinding],
    scanned_motion_files: usize,
    storyboard_ok: bool,
    blocked: bool,
) -> String {
    let p0 = findings.iter().filter(|f| f.severity == "P0").count();
    let p1 = findings.iter().filter(|f| f.severity == "P1").count();
    let p2 = findings.iter().filter(|f| f.severity == "P2").count();
    let items: Vec<String> = findings
        .iter()
        .map(|f| {
            format!(
                "{{\"severity\":\"{}\",\"rule\":\"{}\",\"file\":{},\"line\":{},\"message\":{},\"fix\":{}}}",
                f.severity,
                f.rule,
                json_escape(&f.file),
                f.line,
                json_escape(f.message),
                json_escape(f.fix),
            )
        })
        .collect();
    format!(
        "{{\"ok\":{},\"motion_files\":{},\"storyboard_present\":{},\"p0\":{},\"p1\":{},\"p2\":{},\"findings\":[{}]}}",
        !blocked,
        scanned_motion_files,
        storyboard_ok,
        p0,
        p1,
        p2,
        items.join(",")
    )
}

fn print_motion_report(
    findings: &[MotionFinding],
    scanned_motion_files: usize,
    storyboard_ok: bool,
    blocked: bool,
    json_mode: bool,
) {
    if json_mode {
        println!("{}", format_motion_report_json(findings, scanned_motion_files, storyboard_ok, blocked));
        return;
    }
    let p0 = findings.iter().filter(|f| f.severity == "P0").count();
    let p1 = findings.iter().filter(|f| f.severity == "P1").count();
    let p2 = findings.iter().filter(|f| f.severity == "P2").count();
    let tag = if blocked { "BLOCKED" } else { "OK" };
    println!(
        "dmb-gate motion [{tag}]: {scanned_motion_files} motion file(s), storyboard={storyboard_ok} — P0:{p0} P1:{p1} P2:{p2}"
    );
    for f in findings {
        println!(
            "  {}:{} [{}:{}] {} -> {}",
            f.file, f.line, f.severity, f.rule, f.message, f.fix
        );
    }
}

struct MotionArgs {
    sub: String,
    root: PathBuf,
    explicit_files: Vec<String>,
    target_path: Option<String>,
    fail_on_p1: bool,
    overwrite: bool,
    json_mode: bool,
}

fn parse_motion_args(args: &[String]) -> MotionArgs {
    let mut sub = "scan".to_string();
    let mut i = 0usize;
    if let Some(first) = args.first().map(String::as_str) {
        if matches!(first, "init" | "scan") {
            sub = first.to_string();
            i = 1;
        }
    }
    let mut parsed = MotionArgs {
        sub,
        root: std::env::current_dir().unwrap_or_else(|_| PathBuf::from(".")),
        explicit_files: Vec::new(),
        target_path: None,
        fail_on_p1: false,
        overwrite: false,
        json_mode: false,
    };
    while i < args.len() {
        match args[i].as_str() {
            "--root" if i + 1 < args.len() => {
                parsed.root = PathBuf::from(&args[i + 1]);
                i += 2;
            }
            "--files" => {
                i += 1;
                while i < args.len() && !args[i].starts_with("--") {
                    parsed.explicit_files.push(args[i].clone());
                    i += 1;
                }
            }
            "--fail-on-p1" => {
                parsed.fail_on_p1 = true;
                i += 1;
            }
            "--overwrite" => {
                parsed.overwrite = true;
                i += 1;
            }
            "--json" => {
                parsed.json_mode = true;
                i += 1;
            }
            a if !a.starts_with('-') && parsed.target_path.is_none() => {
                parsed.target_path = Some(a.to_string());
                i += 1;
            }
            _ => i += 1,
        }
    }
    parsed
}

fn run_scan(cfg: &MotionArgs) -> ExitCode {
    let targets = collect_motion_targets(&cfg.root, &cfg.explicit_files, cfg.target_path.as_deref());
    let root_ref = cfg.root.clone();
    let per_file = parallel_map(&targets, |path: &PathBuf| {
        let rel = normalize_rel(&root_ref, path);
        let Ok(text) = fs::read_to_string(path) else {
            return (false, Vec::new());
        };
        scan_motion_file(&rel, &text)
    });

    let mut scanned_motion_files = 0usize;
    let mut findings = Vec::new();
    for (is_motion, mut found) in per_file {
        if is_motion {
            scanned_motion_files += 1;
        }
        findings.append(&mut found);
    }
    let storyboard_ok = has_storyboard(&cfg.root);
    if scanned_motion_files > 0 && !storyboard_ok {
        findings.push(MotionFinding {
            severity: "P2",
            rule: "motion-missing-storyboard",
            file: "STORYBOARD.md".to_string(),
            line: 1,
            message: "Motion-graphics compositions present without STORYBOARD.md or MOTION_SPEC.md.",
            fix: "Run `dmb gate motion init` and lock logline, palette, Banned list, BPM, and shot reads per skill://motion-graphics.",
        });
    }
    let blocked = findings.iter().any(|f| {
        f.severity == "P0" || (f.severity == "P1" && (cfg.fail_on_p1 || motion_craft::craft_rule(f.rule).is_some()))
    });
    print_motion_report(&findings, scanned_motion_files, storyboard_ok, blocked, cfg.json_mode);
    if blocked { ExitCode::from(1) } else { ExitCode::SUCCESS }
}

pub fn run(args: &[String]) -> ExitCode {
    if let Some(code) = dmb_gate_base::util::gate_args("motion", args, "dmb gate motion [init|scan] [PATH] [--root DIR] [--files PATH...] [--fail-on-p1] [--overwrite] [--json]", &["--fail-on-p1", "--overwrite", "--json"], &["--root"], if matches!(args.first().map(String::as_str), Some("init" | "scan")) { 2 } else { 1 }, true, false) { return code; }
    let cfg = parse_motion_args(args);
    if cfg.sub == "init" {
        init_storyboard(&cfg.root, cfg.overwrite, cfg.json_mode)
    } else {
        run_scan(&cfg)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn detects_nondeterministic_and_css_remotion_bugs_without_web_app_false_positives() {
        let bad_remotion = r#"
import { useCurrentFrame, interpolate } from "remotion";
import { useFrame } from "@react-three/fiber";
export const HeroShot = () => {
  const frame = useCurrentFrame();
  const jitter = Math.random() * 10;
  const now = Date.now();
  setTimeout(() => {}, 100);
  useFrame((state, delta) => { state.camera.position.z += delta; });
  return <div className="transition-all animate-bounce" style={{ opacity: interpolate(frame, [0, 30], [0, 1]) }} />;
};
"#;
        let found = scan_motion("src/compositions/HeroShot.tsx", bad_remotion);
        let rules: Vec<&str> = found.iter().map(|f| f.rule).collect();
        assert!(rules.contains(&"motion-nondeterministic-random"), "got {rules:?}");
        assert!(rules.contains(&"motion-wall-clock-time"), "got {rules:?}");
        assert!(rules.contains(&"motion-timer-or-raf-loop"), "got {rules:?}");
        assert!(rules.contains(&"motion-css-transition-in-remotion"), "got {rules:?}");
        assert!(rules.contains(&"motion-unbaked-physics-delta"), "got {rules:?}");

        let clean_remotion = r#"
import { useCurrentFrame, useVideoConfig, interpolate, random } from "remotion";
export const CleanShot = () => {
  const frame = useCurrentFrame();
  const { fps } = useVideoConfig();
  const jitter = random(`seed-${frame}`) * 10;
  // Math.random() inside comments must be ignored
  return <div style={{ transform: `translateY(${jitter}px)`, opacity: interpolate(frame, [0, 0.66 * fps], [0, 1], { extrapolateRight: 'clamp' }), transition: 'none' }} />;
};
"#;
        let clean = scan_motion("src/compositions/CleanShot.tsx", clean_remotion);
        assert!(clean.is_empty(), "expected clean remotion shot, got {clean:?}");

        let ordinary_web = r#"
import React from "react";
export const Dashboard = () => {
  const id = Math.random();
  return <div className="transition-all">{Date.now()} {id}</div>;
};
"#;
        let web = scan_motion("src/components/Dashboard.tsx", ordinary_web);
        assert!(web.is_empty(), "ordinary web React component must not trigger motion gate: {web:?}");
    }

    #[test]
    fn motion_init_scaffolds_storyboard_and_clears_p2() {
        let dir = dmb_gate_base::testing::TestRepo::new("motion-init");
        let comp = dir.0.join("compositions");
        fs::create_dir_all(&comp).expect("mkdir");
        fs::write(
            comp.join("Intro.tsx"),
            "import { useCurrentFrame } from 'remotion';\nexport const Intro = () => <div>{useCurrentFrame()}</div>;\n",
        )
        .expect("write");

        assert!(!has_storyboard(&dir.0));
        let rc = run(&[
            "init".to_string(),
            "--root".to_string(),
            dir.0.to_string_lossy().to_string(),
            "--json".to_string(),
        ]);
        assert_eq!(rc, ExitCode::SUCCESS);
        assert!(has_storyboard(&dir.0));

        let scan_rc = run(&[
            "scan".to_string(),
            "--root".to_string(),
            dir.0.to_string_lossy().to_string(),
            "--fail-on-p1".to_string(),
            "--json".to_string(),
        ]);
        assert_eq!(scan_rc, ExitCode::SUCCESS);
    }

    #[test]
    fn motion_json_report_is_strictly_valid_json() {
        let findings = scan_motion(
            "compositions/Bad.tsx",
            "import { useCurrentFrame } from 'remotion';\nexport const Bad = () => <div className='animate-bounce'>{Math.random() + useCurrentFrame()}</div>;\n",
        );
        let raw = format_motion_report_json(&findings, 1, false, true);
        let parsed: serde_json::Value = serde_json::from_str(&raw).expect("motion JSON must parse cleanly");
        assert_eq!(parsed["ok"], serde_json::json!(false));
        assert_eq!(parsed["p0"], serde_json::json!(1));
        assert_eq!(parsed["p1"], serde_json::json!(1));
        assert_eq!(parsed["findings"][0]["file"], serde_json::json!("compositions/Bad.tsx"));
    }
}
