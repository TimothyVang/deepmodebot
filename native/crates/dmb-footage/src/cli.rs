use std::fs;
use std::path::{Path, PathBuf};
use std::process::ExitCode;

use serde_json::json;

use crate::media::{read, save_frame, save_sound, Recording};
use crate::{new_faults, Fault, Kind};

const USAGE: &str = "Usage: dmb footage RECORDING [OPTIONS]

Finds faults that only show over time in a recording of a running program: a frozen or black
picture, flicker, single wrong frames, silence and clipped sound. Needs FFmpeg.

  --good RECORDING   A known good recording of the same scene. What it has at the same time is expected
  --allow KINDS      Faults that are fine here, separated by commas:
                     freeze, black, flicker, flash, silence, clipping, mute
  --freeze SECONDS   How long the picture may stand still (default: 2)
  --silence SECONDS  How long it may be silent (default: 3)
  --look DIR         Save the frames to look at, and a picture of the sound, into DIR.
                     A flicker is saved as eight frames in a row
  --json             Print the result as JSON

Flicker can be meant: pulsing effects blink too. Compare with --good, or look at the saved frames.

Ends with 0 when there is no fault, 1 when there is one, and 2 when it cannot tell.";

struct Options {
    recording: PathBuf,
    good: Option<PathBuf>,
    allow: Vec<Kind>,
    freeze: f64,
    silence: f64,
    look: Option<PathBuf>,
    json: bool,
}

fn kinds(list: &str) -> Result<Vec<Kind>, String> {
    list.split(',').map(str::trim).map(|name| Kind::ALL.into_iter().find(|kind| kind.name() == name).ok_or_else(|| format!("there is no fault called {name}"))).collect()
}

fn parse(args: &[String]) -> Result<Options, String> {
    let mut recording = None;
    let mut options = Options { recording: PathBuf::new(), good: None, allow: Vec::new(), freeze: 2.0, silence: 3.0, look: None, json: false };
    let mut args = args.iter();
    while let Some(arg) = args.next() {
        let mut value = || args.next().filter(|value| !value.starts_with("--")).ok_or(format!("{arg} needs a value"));
        let seconds = |text: &String| text.parse::<f64>().ok().filter(|seconds| *seconds > 0.0 && seconds.is_finite()).ok_or(format!("{arg} needs a number of seconds"));
        match arg.as_str() {
            "--good" => options.good = Some(value()?.into()),
            "--allow" => options.allow = kinds(value()?)?,
            "--freeze" => options.freeze = seconds(value()?)?,
            "--silence" => options.silence = seconds(value()?)?,
            "--look" => options.look = Some(value()?.into()),
            "--json" => options.json = true,
            _ if arg.starts_with('-') || recording.is_some() => return Err(format!("unexpected argument {arg}")),
            _ => recording = Some(PathBuf::from(arg)),
        }
    }
    options.recording = recording.ok_or("name a recording")?;
    Ok(options)
}

fn faults(recording: &Recording, options: &Options) -> Vec<Fault> {
    let mut found = recording.picture.faults(options.freeze);
    match &recording.sound {
        Some(sound) => found.extend(sound.faults(options.silence, recording.picture.seconds())),
        None => found.push(Fault { kind: Kind::Mute, start: 0.0, end: recording.picture.seconds(), detail: "the recording has no sound".into() }),
    }
    found.retain(|fault| !options.allow.contains(&fault.kind));
    found
}

/// The frames worth a look, as time, reason and whether to show eight in a row: one place in each
/// fault, and some spread over the whole recording. Blinking cannot be seen in a single frame.
fn moments(faults: &[Fault], seconds: f64) -> Vec<(f64, &'static str, bool)> {
    const SPREAD: usize = 6;
    const MOST_FAULTS: usize = 20;
    let inside = faults.iter().filter(|fault| fault.kind < Kind::Silence).take(MOST_FAULTS)
        .map(|fault| match fault.kind {
            Kind::Flicker | Kind::Flash => ((fault.start - 0.05).max(0.0), fault.kind.name(), true),
            _ => ((fault.start + fault.end) / 2.0, fault.kind.name(), false),
        });
    let spread = (0..SPREAD).map(|n| (seconds * (n as f64 + 0.5) / SPREAD as f64, "overview", false));
    let mut moments: Vec<_> = inside.chain(spread).collect();
    moments.sort_by(|a, b| a.0.total_cmp(&b.0));
    moments
}

fn save(options: &Options, dir: &Path, faults: &[Fault], recording: &Recording) -> Result<Vec<String>, String> {
    fs::create_dir_all(dir).map_err(|error| format!("{}: {error}", dir.display()))?;
    let mut saved = Vec::new();
    for (at, what, in_a_row) in moments(faults, recording.picture.seconds()) {
        let file = dir.join(format!("{at:07.2}s-{what}.png"));
        save_frame(&options.recording, at, in_a_row, &file)?;
        saved.push(file.to_string_lossy().replace('\\', "/"));
    }
    if recording.sound.is_some() {
        let file = dir.join("sound.png");
        save_sound(&options.recording, &file)?;
        saved.push(file.to_string_lossy().replace('\\', "/"));
    }
    Ok(saved)
}

fn examine(options: &Options) -> Result<bool, String> {
    let recording = read(&options.recording)?;
    let mut found = faults(&recording, options);
    if let Some(good) = &options.good { found = new_faults(found, &faults(&read(good)?, options)); }
    let saved = options.look.as_ref().map_or(Ok(Vec::new()), |dir| save(options, dir, &found, &recording))?;
    let seconds = recording.picture.seconds();
    if options.json {
        println!("{}", json!({ "recording": options.recording, "seconds": seconds, "ok": found.is_empty(), "faults": found, "look": saved }));
    } else {
        for fault in &found { println!("{:>7.2} to {:.2} s  {}: {}", fault.start, fault.end, fault.kind.name(), fault.detail); }
        println!("{}: {} in {seconds:.1} s", options.recording.display(), match found.len() { 0 => "no fault".to_string(), 1 => "1 fault".to_string(), many => format!("{many} faults") });
        for file in &saved { println!("  look at {file}"); }
    }
    Ok(found.is_empty())
}

pub fn run_cli(args: &[String]) -> ExitCode {
    if args.iter().any(|arg| matches!(arg.as_str(), "--help" | "-h")) {
        println!("{USAGE}");
        return ExitCode::SUCCESS;
    }
    match parse(args) {
        Err(error) => { eprintln!("footage: {error}\n{USAGE}"); ExitCode::from(2) }
        Ok(options) => match examine(&options) {
            Ok(true) => ExitCode::SUCCESS,
            Ok(false) => ExitCode::FAILURE,
            Err(error) => { eprintln!("footage: {error}"); ExitCode::from(2) }
        },
    }
}
