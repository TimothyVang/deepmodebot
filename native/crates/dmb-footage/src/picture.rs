//! Faults of the moving picture, from small grey frames.

use crate::{stretches, Fault, Kind};

pub const WIDTH: usize = 160;
pub const HEIGHT: usize = 90;
const ACROSS: usize = 20;
const DOWN: usize = 10;
const BLOCKS: usize = ACROSS * DOWN;

/// What is kept of every frame. Whole frames would need gigabytes for a long recording.
pub struct Picture {
    rate: f64,
    /// Mean brightness of each part of the picture.
    blocks: Vec<[u8; BLOCKS]>,
    /// Mean change since the previous frame, and since the one before it.
    changed: Vec<f32>,
    changed_twice: Vec<f32>,
    last: Vec<Vec<u8>>,
}

fn difference(a: &[u8], b: &[u8]) -> f32 {
    let total: u64 = a.iter().zip(b).map(|(a, b)| u64::from(a.abs_diff(*b))).sum();
    total as f32 / a.len() as f32
}

fn block_means(frame: &[u8]) -> [u8; BLOCKS] {
    const WIDE: usize = WIDTH / ACROSS;
    const HIGH: usize = HEIGHT / DOWN;
    let mut sums = [0u32; BLOCKS];
    for (at, value) in frame.iter().enumerate() {
        sums[at / WIDTH / HIGH * ACROSS + at % WIDTH / WIDE] += u32::from(*value);
    }
    sums.map(|sum| (sum / (WIDE * HIGH) as u32) as u8)
}

/// How much brightness changes in one step when something appears or goes away.
const JUMP: u8 = 20;

/// Frames at which a brightness jumps between the same two levels, in runs of at least `fewest` jumps
/// within `window` frames.
fn blinks(values: &[u8], fewest: usize, window: usize) -> Vec<Vec<usize>> {
    const SAME: u8 = 7;
    let mut runs = Vec::new();
    let mut run: Vec<usize> = Vec::new();
    for at in 1..values.len() {
        let (before, after) = (values[at - 1], values[at]);
        if before.abs_diff(after) < JUMP { continue; }
        let goes_on = run.last().is_some_and(|&last| {
            let (from, to) = (values[last - 1], values[last]);
            before.abs_diff(to) <= SAME && after.abs_diff(from) <= SAME && values[last..at].iter().all(|value| value.abs_diff(to) <= SAME)
        });
        if !goes_on { runs.push(std::mem::take(&mut run)); }
        run.push(at);
    }
    runs.push(run);
    let quick = |run: &Vec<usize>| run.windows(fewest).any(|jumps| jumps[fewest - 1] - jumps[0] <= window);
    runs.into_iter().filter(quick).collect()
}

impl Picture {
    pub fn new(rate: f64) -> Self {
        Self { rate, blocks: Vec::new(), changed: Vec::new(), changed_twice: Vec::new(), last: Vec::new() }
    }

    /// Adds one frame of `WIDTH` by `HEIGHT` grey values.
    pub fn push(&mut self, frame: &[u8]) {
        let before = |back: usize| self.last.len().checked_sub(back).map_or(f32::MAX, |at| difference(&self.last[at], frame));
        let (once, twice) = (before(1), before(2));
        self.changed.push(once);
        self.changed_twice.push(twice);
        self.blocks.push(block_means(frame));
        if self.last.len() == 2 { self.last.remove(0); }
        self.last.push(frame.to_vec());
    }

    pub fn seconds(&self) -> f64 { self.blocks.len() as f64 / self.rate }

    fn frames(&self, seconds: f64) -> usize { (seconds * self.rate).ceil() as usize }

    fn fault(&self, kind: Kind, (start, end): (usize, usize), detail: String) -> Fault {
        Fault { kind, start: start as f64 / self.rate, end: end as f64 / self.rate, detail }
    }

    /// `freeze` is how long the picture may stand still.
    pub fn faults(&self, freeze: f64) -> Vec<Fault> {
        let black = self.black();
        let mut found = self.freezes(freeze, &black);
        found.extend(self.flicker());
        found.extend(self.flashes());
        found.extend(black);
        found.sort_by(|a, b| a.start.total_cmp(&b.start).then(a.kind.cmp(&b.kind)));
        found
    }

    fn black(&self) -> Vec<Fault> {
        const DARKEST: u8 = 12;
        const SHORTEST: f64 = 0.2;
        let dark = self.blocks.iter().map(|blocks| blocks.iter().all(|value| *value <= DARKEST));
        stretches(dark, self.frames(SHORTEST)).into_iter().map(|at| self.fault(Kind::Black, at, "the whole picture is black".into())).collect()
    }

    fn freezes(&self, longest: f64, black: &[Fault]) -> Vec<Fault> {
        const STILL: f32 = 0.05;
        stretches(self.changed.iter().map(|change| *change <= STILL), self.frames(longest)).into_iter()
            .map(|at| self.fault(Kind::Freeze, at, "nothing on the screen moves".into()))
            .filter(|freeze| !black.iter().any(|dark| dark.start <= freeze.start + 0.5 && freeze.end <= dark.end + 0.5)).collect()
    }

    fn flashes(&self) -> Vec<Fault> {
        const STRONG: f32 = 12.0;
        let mut found: Vec<Fault> = Vec::new();
        for at in 2..self.changed.len() {
            let (there, back, across) = (self.changed[at - 1], self.changed[at], self.changed_twice[at]);
            if there >= STRONG && back >= STRONG && across <= there.min(back) / 4.0 {
                found.push(self.fault(Kind::Flash, (at - 1, at), format!("one frame differs by {there:.0} of 255 from the frames around it")));
            }
        }
        found
    }

    /// Whether the brightness that this part loses or gains goes to or comes from nearby in the same
    /// frame, most of the time. That is something moving. What blinks shows up nowhere else.
    fn is_movement(&self, jumps: &[usize], block: usize) -> bool {
        const ACROSS_REACH: usize = 6;
        const DOWN_REACH: usize = 4;
        let jump = |at: usize, block: usize| i16::from(self.blocks[at][block]) - i16::from(self.blocks[at - 1][block]);
        let moved = jumps.iter().filter(|&&at| {
            let own = jump(at, block);
            (0..BLOCKS).filter(|other| (other % ACROSS).abs_diff(block % ACROSS) <= ACROSS_REACH && (other / ACROSS).abs_diff(block / ACROSS) <= DOWN_REACH)
                .any(|other| jump(at, other) * own.signum() <= -i16::from(JUMP))
        }).count();
        moved * 2 > jumps.len()
    }

    fn flicker(&self) -> Vec<Fault> {
        const FEWEST: usize = 6;
        let mut found: Vec<(usize, usize, usize)> = Vec::new();
        for block in 0..BLOCKS {
            let values: Vec<u8> = self.blocks.iter().map(|blocks| blocks[block]).collect();
            let runs = blinks(&values, FEWEST, self.frames(1.0)).into_iter();
            found.extend(runs.filter(|run| !self.is_movement(run, block)).map(|run| (run[0], run[run.len() - 1], block)));
        }
        found.sort_unstable();
        let mut faults: Vec<(usize, usize, Vec<usize>)> = Vec::new();
        for (start, end, block) in found {
            match faults.last_mut().filter(|(_, last, _)| start <= *last) {
                Some(open) => { open.1 = open.1.max(end); open.2.push(block); }
                None => faults.push((start, end, vec![block])),
            }
        }
        faults.into_iter().map(|(start, end, blocks)| self.fault(Kind::Flicker, (start, end), place(&blocks))).collect()
    }
}

/// Where on the screen the parts are, in percent from the top left corner.
fn place(blocks: &[usize]) -> String {
    let column = |block: &usize| block % ACROSS;
    let row = |block: &usize| block / ACROSS;
    let range = |values: Vec<usize>, of: usize| (values.iter().min().unwrap_or(&0) * 100 / of, (values.iter().max().unwrap_or(&0) + 1) * 100 / of);
    let (left, right) = range(blocks.iter().map(column).collect(), ACROSS);
    let (top, bottom) = range(blocks.iter().map(row).collect(), DOWN);
    format!("blinks at {left} to {right}% across, {top} to {bottom}% down")
}
