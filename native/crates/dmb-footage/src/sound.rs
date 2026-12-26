//! Faults of the sound, from one channel of samples between -1 and 1.

use crate::{stretches, Fault, Kind};

pub const RATE: usize = 48_000;
/// Samples per measured step: a hundredth of a second.
const STEP: usize = RATE / 100;

#[derive(Default)]
pub struct Sound {
    /// Loudness of each step as the root of the mean square.
    level: Vec<f32>,
    /// Steps in which the wave is cut off flat at the limit.
    cut: Vec<bool>,
    step: Vec<f32>,
}

fn decibels(level: f32) -> f32 { 20.0 * level.max(1e-6).log10() }

impl Sound {
    pub fn push(&mut self, samples: impl Iterator<Item = f32>) {
        for sample in samples {
            self.step.push(sample);
            if self.step.len() == STEP { self.close_step(); }
        }
    }

    fn close_step(&mut self) {
        const LIMIT: f32 = 0.999;
        const FLAT: usize = 3;
        let square: f32 = self.step.iter().map(|sample| sample * sample).sum();
        self.level.push((square / self.step.len() as f32).sqrt());
        self.cut.push(self.step.windows(FLAT).any(|run| run.iter().all(|sample| *sample >= LIMIT) || run.iter().all(|sample| *sample <= -LIMIT)));
        self.step.clear();
    }

    /// Whether the recording has a sound track without anything in it.
    pub fn is_empty(&self) -> bool { self.level.is_empty() }

    /// `silence` is how long it may be silent, and `length` how long the recording is. Sound that ends
    /// before the picture is silent from there on, and nobody hears what comes after the picture.
    pub fn faults(&self, silence: f64, length: f64) -> Vec<Fault> {
        const SILENT: f32 = 0.000_56;
        const FEWEST: usize = 5;
        let seconds = |at: usize| at as f64 / 100.0;
        let steps = (length * 100.0).ceil() as usize;
        let heard = self.level.len().min(steps);
        let (level, cut) = (&self.level[..heard], &self.cut[..heard]);
        let missing = steps - heard;
        let quiet = level.iter().map(|level| *level <= SILENT).chain(std::iter::repeat_n(true, missing));
        let silent = stretches(quiet, (silence * 100.0).ceil() as usize);
        let mut found: Vec<Fault> = silent.into_iter()
            .map(|(start, end)| Fault { kind: Kind::Silence, start: seconds(start), end: seconds(end), detail: "no sound".into() }).collect();
        let cut: Vec<usize> = cut.iter().enumerate().filter(|(_, cut)| **cut).map(|(at, _)| at).collect();
        if cut.windows(FEWEST).any(|moments| moments[FEWEST - 1] - moments[0] <= 100) {
            let loudest = level.iter().copied().fold(0.0, f32::max);
            found.push(Fault { kind: Kind::Clipping, start: seconds(cut[0]), end: seconds(cut[cut.len() - 1] + 1),
                detail: format!("the wave is cut off in {} moments, at up to {:.0} dB", cut.len(), decibels(loudest)) });
        }
        found.sort_by(|a, b| a.start.total_cmp(&b.start));
        found
    }
}
