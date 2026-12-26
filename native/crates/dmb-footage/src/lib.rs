//! Finds faults that only show over time in a recording of a running program. Vision models guess at
//! these (12 models scored 49.7 to 54.1 percent on a yes or no task), so they are measured. The tool
//! also saves the frames worth looking at, because a model is good at judging a single picture.

mod cli;
mod media;
pub mod picture;
pub mod sound;

use serde::Serialize;

pub use cli::run_cli;

#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord, Serialize)]
#[serde(rename_all = "lowercase")]
pub enum Kind {
    /// Nothing on the screen moves.
    Freeze,
    Black,
    /// A part of the picture goes bright and dark again and again.
    Flicker,
    /// A picture that is there for one or two frames and does not belong.
    Flash,
    Silence,
    /// Sound louder than the format can hold, which crackles.
    Clipping,
    /// The recording has no sound at all.
    Mute,
}

impl Kind {
    pub const ALL: [Kind; 7] = [Kind::Freeze, Kind::Black, Kind::Flicker, Kind::Flash, Kind::Silence, Kind::Clipping, Kind::Mute];

    pub fn name(self) -> &'static str {
        match self {
            Kind::Freeze => "freeze",
            Kind::Black => "black",
            Kind::Flicker => "flicker",
            Kind::Flash => "flash",
            Kind::Silence => "silence",
            Kind::Clipping => "clipping",
            Kind::Mute => "mute",
        }
    }
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Fault {
    pub kind: Kind,
    /// Seconds from the start of the recording.
    pub start: f64,
    pub end: f64,
    pub detail: String,
}

/// Stretches of consecutive `true` that last at least `shortest` items.
fn stretches(flags: impl Iterator<Item = bool>, shortest: usize) -> Vec<(usize, usize)> {
    let mut found = Vec::new();
    let mut since = None;
    let mut length = 0;
    for (at, flag) in flags.enumerate() {
        length = at + 1;
        match (flag, since) {
            (true, None) => since = Some(at),
            (false, Some(start)) => { found.push((start, at)); since = None; }
            _ => {}
        }
    }
    found.extend(since.map(|start| (start, length)));
    found.retain(|(start, end)| end - start >= shortest.max(1));
    found
}

/// Faults of `found` that a known good recording of the same scene does not have at that time.
pub fn new_faults(found: Vec<Fault>, good: &[Fault]) -> Vec<Fault> {
    const SLACK: f64 = 0.5;
    found.into_iter().filter(|fault| {
        !good.iter().any(|known| known.kind == fault.kind && known.start - SLACK <= fault.start && fault.end <= known.end + SLACK)
    }).collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    fn fault(kind: Kind, start: f64, end: f64) -> Fault { Fault { kind, start, end, detail: String::new() } }

    #[test]
    fn a_fault_the_good_recording_has_too_is_expected() {
        let good = [fault(Kind::Black, 1.0, 2.0)];
        let found = vec![fault(Kind::Black, 1.2, 2.3), fault(Kind::Black, 1.2, 4.0), fault(Kind::Black, 7.0, 7.5), fault(Kind::Freeze, 1.0, 2.0)];
        assert_eq!(new_faults(found.clone(), &good), found[1..]);
    }
}
