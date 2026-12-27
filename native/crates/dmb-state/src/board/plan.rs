use std::cmp::Reverse;
use std::collections::{BTreeMap, BTreeSet, HashMap};

use dmb_core::walk::glob_match;
use serde::{Deserialize, Serialize};

/// How often clashing jobs may start ahead of a waiting job before its files are kept for it.
const MAX_PASSES: u32 = 3;

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum State {
    #[default]
    Ready,
    Working,
    /// Finished in its worktree and waiting to land.
    Built,
    Landed,
    Parked,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
pub struct Job {
    pub id: String,
    pub title: String,
    /// What a worker has to know beyond the title.
    #[serde(default)]
    pub details: String,
    pub needs: Vec<String>,
    /// Paths or globs the job expects to change.
    pub files: Vec<String>,
    /// Paths Git says the job has changed.
    pub touched: Vec<String>,
    pub minutes: u32,
    pub state: State,
    /// Sent back after a failed check, so nearly finished.
    pub fix: bool,
    pub owner: String,
    /// Why the job was sent back or set aside.
    pub note: String,
    pub worktree: String,
    /// Unix seconds of the last sign of progress.
    pub progress: i64,
    /// Times a clashing job started while this one was waiting.
    pub passed_over: u32,
    /// The commit whose merge was undone, so that it does not count as landed again.
    #[serde(default)]
    pub undone: String,
    /// How often a worker ended without a result.
    #[serde(default)]
    pub failed: u32,
    /// How often the merge queue sent it back (review comments, conflict, failed check). That is progress.
    #[serde(default)]
    pub returned: u32,
    /// The head commit the job had when it landed.
    #[serde(default)]
    pub head: String,
    /// The commit that put the job on the trunk, empty when unknown.
    #[serde(default)]
    pub trunk_commit: String,
}

impl Job {
    fn open(&self) -> bool { !matches!(self.state, State::Landed | State::Parked) }

    fn occupies(&self) -> bool { matches!(self.state, State::Working | State::Built) }

    pub fn stalled(&self, now: i64, stall_after: i64) -> bool {
        self.state == State::Working && now - self.progress > stall_after
    }

    fn scope(&self) -> BTreeSet<&str> {
        self.files.iter().chain(&self.touched).map(String::as_str).collect()
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
pub struct Clash {
    pub a: String,
    pub b: String,
    pub files: Vec<String>,
}

#[derive(Debug, Serialize)]
pub struct Plan {
    /// Jobs in one group can run side by side. A group starts after the groups its jobs need.
    pub groups: Vec<Vec<String>>,
    /// The longest chain of jobs that need each other. Only shortening it finishes everything sooner.
    pub longest_chain: Vec<String>,
    pub longest_chain_minutes: u32,
    pub clashes: Vec<Clash>,
    /// The job that clashes with the most others, and how many.
    pub most_connected: Option<(String, usize)>,
}

fn literal_prefix(glob: &str) -> &str {
    &glob[..glob.find(['*', '?', '[', '{']).unwrap_or(glob.len())]
}

fn paths_overlap(a: &str, b: &str) -> bool {
    let (left, right) = (literal_prefix(a), literal_prefix(b));
    match (left.len() == a.len(), right.len() == b.len()) {
        (true, true) => a == b,
        (false, true) => glob_match(a, b),
        (true, false) => glob_match(b, a),
        (false, false) => left.starts_with(right) || right.starts_with(left),
    }
}

pub fn shared_files(a: &Job, b: &Job) -> Vec<String> {
    let theirs = b.scope();
    a.scope().into_iter().filter(|mine| theirs.iter().any(|other| paths_overlap(mine, other)))
        .map(String::from).collect()
}

/// Jobs in the order their needs allow, or the reason there is no such order.
fn ordered(jobs: &[Job]) -> Result<Vec<&Job>, String> {
    let by_id: HashMap<&str, &Job> = jobs.iter().map(|job| (job.id.as_str(), job)).collect();
    let mut missing: BTreeMap<&str, usize> = BTreeMap::new();
    for job in jobs {
        if let Some(need) = job.needs.iter().find(|need| !by_id.contains_key(need.as_str())) {
            return Err(format!("job {} needs unknown job {need}", job.id));
        }
        missing.insert(&job.id, job.needs.len());
    }
    let mut order = Vec::with_capacity(jobs.len());
    while let Some(id) = missing.iter().find(|(_, count)| **count == 0).map(|(id, _)| *id) {
        missing.remove(id);
        order.push(by_id[id]);
        for job in jobs.iter().filter(|job| job.needs.iter().any(|need| need == id)) {
            if let Some(count) = missing.get_mut(job.id.as_str()) {
                *count -= job.needs.iter().filter(|need| *need == id).count();
            }
        }
    }
    if missing.is_empty() { return Ok(order); }
    Err(format!("these jobs need each other in a circle: {}", missing.keys().copied().collect::<Vec<_>>().join(", ")))
}

/// Minutes from the start of each open job to the end of the longest chain that needs it.
fn remaining(order: &[&Job]) -> HashMap<String, (u32, Option<String>)> {
    let mut tail: HashMap<String, (u32, Option<String>)> = HashMap::new();
    for job in order.iter().rev().filter(|job| job.open()) {
        let next = order.iter().filter(|other| other.open() && other.needs.contains(&job.id))
            .map(|other| (tail[&other.id].0, Reverse(other.id.clone()))).max();
        let (after, follower) = next.map_or((0, None), |(minutes, Reverse(id))| (minutes, Some(id)));
        tail.insert(job.id.clone(), (job.minutes + after, follower));
    }
    tail
}

fn clashes(open: &[&Job]) -> Vec<Clash> {
    let mut found = Vec::new();
    for (index, a) in open.iter().enumerate() {
        for b in &open[index + 1..] {
            let files = shared_files(a, b);
            if !files.is_empty() { found.push(Clash { a: a.id.clone(), b: b.id.clone(), files }); }
        }
    }
    found
}

fn grouped(open: &[&Job], clashes: &[Clash]) -> Vec<Vec<String>> {
    let meets = |a: &str, b: &str| clashes.iter().any(|c| (c.a == a && c.b == b) || (c.a == b && c.b == a));
    let mut groups: Vec<Vec<String>> = Vec::new();
    for job in open {
        let after = groups.iter().rposition(|group| group.iter().any(|id| job.needs.contains(id)))
            .map_or(0, |index| index + 1);
        let free = (after..groups.len()).find(|&index| !groups[index].iter().any(|id| meets(id, &job.id)));
        match free {
            Some(index) => groups[index].push(job.id.clone()),
            None => groups.push(vec![job.id.clone()]),
        }
    }
    groups
}

pub fn plan(jobs: &[Job]) -> Result<Plan, String> {
    let order = ordered(jobs)?;
    let tail = remaining(&order);
    let open: Vec<&Job> = order.iter().copied().filter(|job| job.open()).collect();
    let clashes = clashes(&open);

    let start = open.iter().max_by_key(|job| (tail[&job.id].0, Reverse(&job.id)));
    let mut longest_chain = Vec::new();
    let mut cursor = start.map(|job| job.id.clone());
    while let Some(id) = cursor {
        cursor = tail[&id].1.clone();
        longest_chain.push(id);
    }
    let mut meetings: BTreeMap<&str, usize> = BTreeMap::new();
    for clash in &clashes {
        *meetings.entry(&clash.a).or_default() += 1;
        *meetings.entry(&clash.b).or_default() += 1;
    }
    let most_connected = meetings.iter().max_by_key(|(id, count)| (**count, Reverse(**id)))
        .map(|(id, count)| (id.to_string(), *count));
    Ok(Plan {
        groups: grouped(&open, &clashes),
        longest_chain_minutes: start.map_or(0, |job| tail[&job.id].0),
        longest_chain,
        most_connected,
        clashes,
    })
}

fn unmet_needs<'a>(job: &'a Job, jobs: &[Job]) -> Vec<&'a str> {
    job.needs.iter().map(String::as_str)
        .filter(|need| !jobs.iter().any(|other| other.id == *need && other.state == State::Landed)).collect()
}

/// Whether nothing on the board can move any more: every job has landed, is set aside, or waits for one
/// that is set aside.
pub fn settled(jobs: &[Job]) -> bool {
    let mut dead: BTreeSet<&str> = jobs.iter().filter(|job| job.state == State::Parked).map(|job| job.id.as_str()).collect();
    loop {
        let more: Vec<&str> = jobs.iter().filter(|job| job.state == State::Ready && !dead.contains(job.id.as_str()))
            .filter(|job| job.needs.iter().any(|need| dead.contains(need.as_str()))).map(|job| job.id.as_str()).collect();
        if more.is_empty() { break; }
        dead.extend(more);
    }
    jobs.iter().all(|job| job.state == State::Landed || dead.contains(job.id.as_str()))
}

/// Why a ready job cannot start now, or `None` when it can.
pub fn held_back(job: &Job, jobs: &[Job]) -> Option<String> {
    let unmet = unmet_needs(job, jobs);
    if !unmet.is_empty() { return Some(format!("needs {}", unmet.join(", "))); }
    // Returned work already changed its files and is nearly done, so waiting could only make it older.
    if job.fix { return None; }
    let others = || jobs.iter().filter(|other| other.id != job.id);
    let busy = others().filter(|other| other.occupies()).find_map(|other| {
        let files = shared_files(job, other);
        (!files.is_empty()).then(|| format!("changes the same files as {}: {}", other.id, files.join(", ")))
    });
    if busy.is_some() || job.passed_over >= MAX_PASSES { return busy; }
    others().find(|other| {
        other.state == State::Ready && other.passed_over >= MAX_PASSES
            && unmet_needs(other, jobs).is_empty() && !shared_files(job, other).is_empty()
    }).map(|other| format!("lets {} go first, which has waited {} times", other.id, other.passed_over))
}

/// True when starting `job` before the jobs it clashes with finishes everything sooner.
fn better_first(job: &Job, rivals: &[&Job], tail: &HashMap<String, (u32, Option<String>)>) -> bool {
    let Some(rival_tail) = rivals.iter().map(|rival| tail[&rival.id].0).max() else { return true };
    let rival_minutes = rivals.iter().map(|rival| rival.minutes).max().unwrap_or(0);
    let own_tail = tail[&job.id].0;
    own_tail.max(job.minutes + rival_tail) < rival_tail.max(rival_minutes + own_tail)
}

/// The job a free worker should take: work sent back first, then work another worker left behind,
/// then the job that keeps the most other workers busy.
pub fn next_job(jobs: &[Job], now: i64, stall_after: i64) -> Result<Option<String>, String> {
    let tail = remaining(&ordered(jobs)?);
    let free: Vec<&Job> = jobs.iter().filter(|job| job.state == State::Ready && held_back(job, jobs).is_none()).collect();
    let rank = |job: &Job| {
        let started = if job.fix { 2 } else { u8::from(job.state == State::Working) };
        let rivals: Vec<&Job> = free.iter().copied()
            .filter(|other| other.id != job.id && !shared_files(job, other).is_empty()).collect();
        (started, job.passed_over >= MAX_PASSES, better_first(job, &rivals, &tail), Reverse(rivals.len()), tail[&job.id].0,
            Reverse(job.id.clone()))
    };
    Ok(free.iter().copied().chain(jobs.iter().filter(|job| job.stalled(now, stall_after)))
        .max_by_key(|job| rank(job)).map(|job| job.id.clone()))
}

/// Records which waiting jobs were passed over because `started` changes the same files.
pub fn count_passed_over(jobs: &mut [Job], started: &str) {
    let snapshot = jobs.to_vec();
    let Some(taken) = snapshot.iter().find(|job| job.id == started) else { return };
    for job in jobs.iter_mut().filter(|job| job.state == State::Ready && job.id != started) {
        if unmet_needs(job, &snapshot).is_empty() && !shared_files(job, taken).is_empty() { job.passed_over += 1; }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn job(id: &str, minutes: u32, needs: &[&str], files: &[&str]) -> Job {
        let own = |list: &[&str]| list.iter().map(|s| s.to_string()).collect();
        Job { id: id.into(), minutes, needs: own(needs), files: own(files), ..Job::default() }
    }

    #[test]
    fn one_blocking_job_is_named_and_the_rest_still_run_together() {
        let jobs = [
            job("guilds", 60, &[], &["sim/folk.ts", "sim/market.ts", "sim/factions.ts"]),
            job("guards", 20, &[], &["sim/folk.ts"]),
            job("prices", 20, &[], &["sim/market.ts"]),
            job("killers", 20, &[], &["sim/factions.ts"]),
        ];
        let plan = plan(&jobs).unwrap();
        assert_eq!(plan.most_connected, Some(("guilds".into(), 3)));
        assert_eq!(plan.groups, [vec!["guards", "killers", "prices"], vec!["guilds"]]);
        assert_ne!(next_job(&jobs, 0, 60).unwrap().as_deref(), Some("guilds"), "it would leave three workers idle");
    }

    #[test]
    fn a_clashing_job_starts_first_when_a_long_chain_waits_for_it() {
        let jobs = [
            job("root", 10, &[], &["a.rs"]), job("chain", 190, &["root"], &["b.rs"]),
            job("small", 30, &[], &["a.rs"]),
        ];
        assert_eq!(next_job(&jobs, 0, 60).unwrap().as_deref(), Some("root"));
    }

    #[test]
    fn a_big_job_is_not_passed_over_forever() {
        let mut jobs = vec![job("big", 90, &[], &["a.rs", "b.rs", "c.rs"]), job("a", 5, &[], &["a.rs"]),
            job("b", 5, &[], &["b.rs"]), job("c", 5, &[], &["c.rs"])];
        for expected in ["a", "b", "c"] {
            assert_eq!(next_job(&jobs, 0, 60).unwrap().as_deref(), Some(expected));
            jobs.iter_mut().find(|job| job.id == expected).unwrap().state = State::Working;
            count_passed_over(&mut jobs, expected);
        }
        for done in &mut jobs[1..] { done.state = State::Landed; }
        jobs.push(job("late", 5, &[], &["a.rs"]));
        assert!(held_back(&jobs[4], &jobs).unwrap().contains("lets big go first"));
        assert_eq!(next_job(&jobs, 0, 60).unwrap().as_deref(), Some("big"));
    }

    #[test]
    fn the_longest_chain_counts_minutes_not_jobs() {
        let jobs = [
            job("a", 5, &[], &[]), job("b", 5, &["a"], &[]), job("c", 5, &["b"], &[]),
            job("slow", 40, &[], &[]), job("end", 1, &["c", "slow"], &[]),
        ];
        let plan = plan(&jobs).unwrap();
        assert_eq!((plan.longest_chain, plan.longest_chain_minutes), (vec!["slow".into(), "end".into()], 41));
        assert_eq!(next_job(&jobs, 0, 60).unwrap().as_deref(), Some("slow"));
    }

    #[test]
    fn globs_clash_with_the_paths_they_cover_and_with_overlapping_globs() {
        let covers = |a: &str, b: &str| !shared_files(&job("a", 1, &[], &[a]), &job("b", 1, &[], &[b])).is_empty();
        assert!(covers("src/ui/**", "src/ui/menu.ts"));
        assert!(covers("src/**", "src/ui/*.ts"));
        assert!(!covers("src/ui/**", "src/sim/folk.ts"));
        assert!(!covers("src/sim/folk.ts", "src/sim/folk.tsx"));
    }

    #[test]
    fn a_circle_or_an_unknown_need_is_refused_by_name() {
        let circle = plan(&[job("a", 1, &["b"], &[]), job("b", 1, &["a"], &[]), job("c", 1, &[], &[])]).unwrap_err();
        assert!(circle.ends_with(": a, b"), "{circle}");
        assert!(plan(&[job("a", 1, &["gone"], &[])]).unwrap_err().contains("unknown job gone"));
    }

    #[test]
    fn returned_work_goes_before_left_work_and_both_before_new_work() {
        let mut jobs = vec![job("new", 90, &[], &[]), job("left", 5, &[], &[]), job("returned", 5, &[], &[])];
        jobs[1].state = State::Working;
        jobs[2].fix = true;
        assert_eq!(next_job(&jobs, 100, 60).unwrap().as_deref(), Some("returned"));
        jobs[2].state = State::Landed;
        assert_eq!(next_job(&jobs, 100, 60).unwrap().as_deref(), Some("left"));
        assert_eq!(next_job(&jobs, 30, 60).unwrap().as_deref(), Some("new"));
    }

    #[test]
    fn returned_work_never_waits_for_a_job_that_started_later() {
        let mut jobs = vec![job("big", 90, &[], &["a.rs"]), job("returned", 5, &[], &["a.rs"]), job("other", 5, &[], &["a.rs"])];
        jobs[0].state = State::Working;
        jobs[1].fix = true;
        assert_eq!(held_back(&jobs[1], &jobs), None);
        assert!(held_back(&jobs[2], &jobs).is_some());
        assert_eq!(next_job(&jobs, 0, 60).unwrap().as_deref(), Some("returned"));
    }

    #[test]
    fn a_built_job_holds_its_files_until_it_lands() {
        let mut jobs = vec![job("first", 1, &[], &["a.rs"]), job("second", 1, &[], &["a.rs"])];
        jobs[0].state = State::Built;
        assert!(held_back(&jobs[1], &jobs).unwrap().contains("first"));
        jobs[0].state = State::Landed;
        assert_eq!(held_back(&jobs[1], &jobs), None);
    }
}
