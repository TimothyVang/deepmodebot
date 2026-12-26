//! Who may start now. Decided from the list alone, so every waiting process reaches the same answer.

use super::{Entry, Kind};

/// How long smaller work may pass a command that needs more cores than are free.
const PATIENCE_MS: u64 = 5 * 60 * 1000;

#[derive(Clone, Copy, Debug)]
pub struct Machine {
    pub cores: usize,
}

impl Machine {
    pub fn this() -> Self {
        Self { cores: std::thread::available_parallelism().map_or(1, |cores| cores.get()) }
    }

    /// Cores that normal work may hold together. The rest keeps the machine usable.
    pub fn budget(&self) -> usize {
        (self.cores - self.cores / 8).max(1)
    }

    /// Cores that heavy commands may always hold, however busy other programs keep the machine.
    fn floor(&self) -> usize {
        (self.cores * 3 / 8).max(1)
    }
}

fn cores<'a>(entries: impl Iterator<Item = &'a Entry>) -> usize {
    entries.map(|entry| entry.cores).sum()
}

fn fits(cores: usize, held: usize, machine: &Machine, busy: f64) -> bool {
    // Other programs share the processor with new work, so their load counts half.
    let outside = (busy * machine.cores as f64 - held as f64).max(0.0) / 2.0;
    held == 0 || held + cores <= machine.floor() || (held + cores) as f64 + outside <= machine.budget() as f64
}

pub fn may_start(me: &Entry, entries: &[Entry], machine: &Machine, busy: f64, now: u64) -> bool {
    let running: Vec<&Entry> = entries.iter().filter(|entry| entry.running).collect();
    let before_me = |kind: Kind| {
        entries.iter().filter(move |entry| !entry.running && entry.kind == kind && (entry.since, &entry.id) < (me.since, &me.id))
    };
    if running.iter().any(|entry| entry.kind == Kind::Alone) { return false; }
    let held = cores(running.iter().copied());
    let landing = cores(running.iter().filter(|entry| entry.kind == Kind::Landing).copied());
    match me.kind {
        Kind::Landing => before_me(Kind::Landing).next().is_none() && (landing == 0 || landing + me.cores <= machine.cores / 2),
        _ if entries.iter().any(|entry| !entry.running && entry.kind == Kind::Landing) => false,
        Kind::Alone => held == 0 && before_me(Kind::Alone).next().is_none(),
        Kind::Normal => {
            let mut ahead = before_me(Kind::Normal);
            before_me(Kind::Alone).next().is_none()
                && fits(me.cores, held, machine, busy)
                && ahead.all(|other| !fits(other.cores, held, machine, busy) && now.saturating_sub(other.since) < PATIENCE_MS)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const MACHINE: Machine = Machine { cores: 32 };
    const MINUTE: u64 = 60_000;

    fn entry(id: &str, kind: Kind, cores: usize, running: bool, since: u64) -> Entry {
        Entry { id: id.into(), who: id.into(), kind, cores, running, since }
    }

    fn normal(id: &str, cores: usize, running: bool, since: u64) -> Entry { entry(id, Kind::Normal, cores, running, since) }

    /// Who of the waiting may start, on a machine kept `busy` by everything together.
    fn next(entries: &[Entry], busy: f64, now: u64) -> Vec<String> {
        entries.iter().filter(|me| !me.running && may_start(me, entries, &MACHINE, busy, now)).map(|me| me.id.clone()).collect()
    }

    #[test]
    fn cores_are_shared_out_up_to_the_budget_in_order() {
        let mut list = vec![normal("a", 8, true, 1), normal("b", 8, true, 2), normal("c", 8, false, 3), normal("d", 8, false, 4)];
        assert_eq!(next(&list, 0.5, 5), ["c"], "only the first in line starts");
        list[2].running = true;
        assert!(next(&list, 0.75, 5).is_empty(), "24 of 28 are taken");
        list.push(normal("small", 4, false, 5));
        assert_eq!(next(&list, 0.75, 6), ["small"], "fits beside work that cannot start yet");
        assert!(next(&list, 0.75, 4 + 5 * MINUTE).is_empty(), "but not once the first has waited five minutes");
    }

    #[test]
    fn a_busy_machine_slows_heavy_work_but_never_stops_it() {
        let list = [normal("a", 12, true, 1), normal("b", 8, false, 2), normal("c", 4, false, 3)];
        assert_eq!(next(&list, 0.3, 4), ["b"]);
        assert_eq!(next(&list, 1.0, 4), ["c"], "other programs use the rest, and their load counts half");
        assert_eq!(next(&[normal("a", 4, true, 1), normal("b", 8, false, 2)], 1.0, 3), ["b"], "12 cores are always available");
        assert_eq!(next(&[normal("big", 28, false, 1)], 1.0, 2), ["big"], "with nothing running, anything starts");
    }

    #[test]
    fn a_landing_starts_first_and_beside_running_work() {
        let list = [normal("a", 28, true, 1), normal("b", 4, false, 2), entry("land", Kind::Landing, 8, false, 9)];
        assert_eq!(next(&list, 1.0, 10), ["land"]);
        let list = [entry("one", Kind::Landing, 8, true, 1), entry("two", Kind::Landing, 8, false, 2), entry("three", Kind::Landing, 8, false, 3)];
        assert_eq!(next(&list, 0.2, 4), ["two"]);
    }

    #[test]
    fn a_measurement_waits_for_silence_and_keeps_it() {
        let mut list = vec![normal("a", 4, true, 1), entry("measure", Kind::Alone, 32, false, 2), normal("b", 1, false, 3)];
        assert!(next(&list, 0.1, 4).is_empty(), "nobody passes a waiting measurement");
        list.remove(0);
        assert_eq!(next(&list, 0.1, 4), ["measure"]);
        list[0].running = true;
        list.push(entry("land", Kind::Landing, 8, false, 5));
        assert!(next(&list, 0.1, 6).is_empty(), "nobody joins a running measurement");
    }

    #[test]
    fn a_small_machine_still_runs_everything() {
        for cores in 1..=4 {
            let machine = Machine { cores };
            for kind in [Kind::Normal, Kind::Landing, Kind::Alone] {
                let me = entry("a", kind, machine.budget(), false, 1);
                assert!(may_start(&me, std::slice::from_ref(&me), &machine, 1.0, 2), "{cores} {kind:?}");
            }
        }
    }
}
