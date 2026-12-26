use super::*;
use std::sync::mpsc;

#[cfg(target_os = "windows")]
fn available_memory_mb() -> Option<u64> {
    #[repr(C)]
    struct MemoryStatus {
        length: u32, load: u32, total_phys: u64, avail_phys: u64,
        total_page: u64, avail_page: u64, total_virtual: u64, avail_virtual: u64,
        avail_extended: u64,
    }
    #[link(name = "kernel32")]
    extern "system" { fn GlobalMemoryStatusEx(status: *mut MemoryStatus) -> i32; }
    let mut status = MemoryStatus { length: std::mem::size_of::<MemoryStatus>() as u32,
        load: 0, total_phys: 0, avail_phys: 0, total_page: 0, avail_page: 0,
        total_virtual: 0, avail_virtual: 0, avail_extended: 0 };
    if unsafe { GlobalMemoryStatusEx(&mut status) } == 0 { None }
    else { Some(status.avail_phys.min(status.avail_page) / (1024 * 1024)) }
}

#[cfg(target_os = "linux")]
fn available_memory_mb() -> Option<u64> {
    let text = fs::read_to_string("/proc/meminfo").ok()?;
    let host = text.lines().find_map(|line| line.strip_prefix("MemAvailable:")?
        .split_whitespace().next()?.parse::<u64>().ok().map(|kb| kb / 1024))?;
    let bounded = [
        ("/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory.current"),
        ("/sys/fs/cgroup/memory/memory.limit_in_bytes", "/sys/fs/cgroup/memory/memory.usage_in_bytes"),
    ].into_iter().filter_map(|(limit, used)| {
        let limit = fs::read_to_string(limit).ok()?.trim().parse::<u64>().ok()?;
        let used = fs::read_to_string(used).ok()?.trim().parse::<u64>().ok()?;
        Some(limit.saturating_sub(used) / (1024 * 1024))
    }).min();
    Some(bounded.map_or(host, |limit| host.min(limit)))
}

#[cfg(target_os = "macos")]
fn available_memory_mb() -> Option<u64> {
    use std::os::raw::{c_int, c_uint};
    use std::sync::OnceLock;
    #[repr(C)]
    #[allow(dead_code)]
    struct VmStatistics64 {
        free_count: u32, active_count: u32, inactive_count: u32, wire_count: u32,
        zero_fill_count: u64, reactivations: u64, pageins: u64, pageouts: u64, faults: u64,
        cow_faults: u64, lookups: u64, hits: u64, purges: u64,
        purgeable_count: u32, speculative_count: u32,
        decompressions: u64, compressions: u64, swapins: u64, swapouts: u64,
        compressor_page_count: u32, throttled_count: u32,
        external_page_count: u32, internal_page_count: u32,
        total_uncompressed_pages_in_compressor: u64,
    }
    unsafe extern "C" {
        fn mach_host_self() -> c_uint;
        fn host_page_size(host: c_uint, size: *mut usize) -> c_int;
        fn host_statistics64(host: c_uint, flavor: c_int, info: *mut c_int, count: *mut c_uint) -> c_int;
    }
    const HOST_VM_INFO64: c_int = 4;
    static HOST: OnceLock<c_uint> = OnceLock::new();
    let host = *HOST.get_or_init(|| unsafe { mach_host_self() });
    let mut page = 0usize;
    if unsafe { host_page_size(host, &mut page) } != 0 || page == 0 { return None; }
    let mut stats: VmStatistics64 = unsafe { std::mem::zeroed() };
    let mut count = (std::mem::size_of::<VmStatistics64>() / std::mem::size_of::<c_int>()) as c_uint;
    if unsafe { host_statistics64(host, HOST_VM_INFO64, (&mut stats as *mut VmStatistics64).cast(), &mut count) } != 0 {
        return None;
    }
    // Same definition as psutil: free pages net of speculative ones, plus inactive (reclaimable) pages.
    let pages = u64::from(stats.free_count.saturating_sub(stats.speculative_count)) + u64::from(stats.inactive_count);
    Some(pages * page as u64 / (1024 * 1024))
}

#[cfg(not(any(target_os = "windows", target_os = "linux", target_os = "macos")))]
fn available_memory_mb() -> Option<u64> { None }

pub(super) struct Adaptive {
    pub limit: usize,
    cap: usize,
    baseline: Option<f64>,
    elapsed: f64,
    completions: usize,
}

impl Adaptive {
    fn new(cap: usize) -> Self {
        Self { limit: 1, cap, baseline: None, elapsed: 0.0, completions: 0 }
    }

    fn observe(&mut self, seconds: f64, saturated: bool) {
        if !saturated { return; }
        self.elapsed += seconds.max(0.000_001);
        self.completions += 1;
        if self.completions < self.limit { return; }
        let rate = self.completions as f64 / self.elapsed;
        if self.baseline.is_some_and(|previous| rate < previous * 0.9) {
            self.limit = self.limit.saturating_sub(1).max(1);
        } else if self.limit < self.cap {
            self.limit += 1;
        }
        self.baseline = Some(rate);
        self.elapsed = 0.0;
        self.completions = 0;
    }
}

fn memory_cap(budget: Option<u64>, available: Option<u64>, per_job: u64, active: usize) -> usize {
    let configured = budget.map(|mb| mb / per_job).unwrap_or(u64::MAX);
    // Keep a quarter of currently available memory free for the OS and other work. Other programs
    // using the memory slow a gate to one job at a time; only a configured budget can refuse it.
    let live = available.map_or(1, |mb| ((mb - mb / 4) / per_job + active as u64).max(1));
    configured.min(live).min(usize::MAX as u64) as usize
}

/// Cargo starts a compiler per core, and each holds 600 MB on a large crate. When tests take most of
/// the run, as in this repository, one compiler finishes the gate as fast as 32 in 1/14 the memory.
fn cargo_jobs_for(available_mb: Option<u64>, cpus: usize) -> usize {
    let affordable = available_mb.map_or(1, |mb| (mb / (12 * 1024)).max(1));
    usize::try_from(affordable).map_or(cpus, |jobs| jobs.min(cpus))
}

fn configured_jobs(root: &Path) -> Option<String> {
    std::env::var("CARGO_BUILD_JOBS").ok().or_else(|| {
        ["config", "config.toml"].iter().find_map(|name| {
            let text = fs::read_to_string(root.join(".cargo").join(name)).ok()?;
            let config = text.parse::<toml::Table>().ok()?;
            Some(config.get("build")?.get("jobs")?.to_string())
        })
    })
}

fn capped_jobs(jobs: &str, cpus: usize, cap: usize) -> usize {
    match jobs.parse::<isize>() {
        Ok(n) if n < 0 => cpus.saturating_add_signed(n).clamp(1, cap),
        Ok(n) if n > 0 => (n as usize).min(cap),
        _ => cap,
    }
}

pub(super) fn cargo_jobs(root: &Path, allocation: Option<usize>) -> Option<usize> {
    let cpus = thread::available_parallelism().map_or(1, |n| n.get());
    match configured_jobs(root) {
        Some(jobs) => allocation.map(|cap| capped_jobs(&jobs, cpus, cap)),
        None => Some(cargo_jobs_for(available_memory_mb(), allocation.unwrap_or(cpus))),
    }
}

fn execute(root: &Path, id: &str, job: &Job, hash: Option<String>, pool: Option<&build_pool::BuildPool>,
    limits: WorkLimits) -> JobResult
{
    let started = Instant::now();
    for step in &job.steps {
        let (ok, output) = run_shell(root, &step.run, pool, limits);
        let failure = if ok && !step.allow_zero_tests { test_count_failure(&step.run, &output) } else { None };
        if failure.is_some() || !ok && !step.continue_on_error {
            let report = failure_report(root, id, &output);
            return JobResult { id: id.into(), status: "failed", seconds: started.elapsed().as_secs_f64(), hash: None,
                tail: failure.map_or_else(|| report.clone(), |reason| format!("{reason}\n{report}")) };
        }
    }
    JobResult { id: id.into(), status: "passed", seconds: started.elapsed().as_secs_f64(), hash, tail: String::new() }
}

fn settled_without_dispatch(id: &str, job: &Job, hashes: &BTreeMap<String, String>,
    cache: &BTreeMap<String, String>, done: &BTreeMap<String, JobResult>) -> Option<JobResult>
{
    if job.needs.iter().any(|dep| !matches!(done[dep].status, "passed" | "cached")) {
        return Some(JobResult { id: id.into(), status: "skipped", seconds: 0.0, hash: None,
            tail: "prerequisite did not pass".into() });
    }
    let hash = hashes.get(id)?;
    if cache.get(id) != Some(hash) || job.needs.iter().any(|dep| done[dep].status != "cached") {
        return None;
    }
    Some(JobResult { id: id.into(), status: "cached", seconds: 0.0, hash: Some(hash.clone()), tail: String::new() })
}

fn execute_guarded(root: &Path, id: String, job: &Job, hash: Option<String>, pool: Option<&build_pool::BuildPool>,
    limits: WorkLimits) -> JobResult
{
    std::panic::catch_unwind(|| execute(root, &id, job, hash, pool, limits))
        .unwrap_or_else(|_| JobResult { id, status: "failed", seconds: 0.0, hash: None,
            tail: "worker thread panicked".into() })
}

fn refuse_pending(pending: &mut HashSet<String>, done: &mut BTreeMap<String, JobResult>) {
    for id in pending.drain() {
        done.insert(id.clone(), JobResult { id, status: "failed", seconds: 0.0, hash: None,
            tail: "insufficient available memory for job reservation".into() });
    }
}

fn ready_jobs<'a>(wf: &'a Workflow, hashes: &BTreeMap<String, String>, cache: &BTreeMap<String, String>,
    pending: &mut HashSet<String>, done: &mut BTreeMap<String, JobResult>) -> Vec<(&'a String, &'a Job)>
{
    let mut ready = Vec::new();
    for (id, job) in &wf.jobs {
        if !pending.contains(id) || !job.needs.iter().all(|dep| done.contains_key(dep)) { continue; }
        if let Some(result) = settled_without_dispatch(id, job, hashes, cache, done) {
            pending.remove(id);
            done.insert(id.clone(), result);
        } else {
            ready.push((id, job));
        }
    }
    ready
}

#[derive(Default)]
struct CoreBudget {
    allocation: Option<WorkLimits>,
    reserved: usize,
}

impl CoreBudget {
    fn reserve(&mut self, waiting: usize) -> Option<WorkLimits> {
        let mut limits = *self.allocation.get_or_insert_with(WorkLimits::acquire);
        if let Some(total) = limits.cores {
            let free = total - self.reserved;
            if free == 0 { return None; }
            let share = free.div_ceil(waiting);
            self.reserved += share;
            limits.cores = Some(share);
        }
        Some(limits)
    }
}

#[cfg(test)]
pub(super) fn dispatch(root: &Path, wf: &Workflow, hashes: &BTreeMap<String, String>,
    cache: &BTreeMap<String, String>, options: &options::Options) -> Vec<JobResult>
{
    dispatch_with_pool(root, wf, hashes, cache, options, None)
}

pub(super) fn dispatch_with_pool(root: &Path, wf: &Workflow, hashes: &BTreeMap<String, String>,
    cache: &BTreeMap<String, String>, options: &options::Options,
    pool: Option<&build_pool::BuildPool>) -> Vec<JobResult>
{
    let cpus = thread::available_parallelism().map_or(1, |n| n.get());
    let cap = cpus.min(options.parallelism).min(wf.jobs.len()).max(1);
    let mut adaptive = Adaptive::new(cap);
    let mut pending = wf.jobs.keys().cloned().collect::<HashSet<_>>();
    let mut done = BTreeMap::<String, JobResult>::new();
    let (sender, receiver) = mpsc::channel();
    thread::scope(|scope| {
        let mut active = 0;
        let mut budget = CoreBudget::default();
        let mut last_completion = Instant::now();
        while !pending.is_empty() || active > 0 {
            let mut limit = adaptive.limit.min(memory_cap(options.memory_mb, available_memory_mb(), options.job_memory_mb, active));
            let ready = ready_jobs(wf, hashes, cache, &mut pending, &mut done);
            let count = ready.len().min(limit.saturating_sub(active));
            for (index, (id, job)) in ready.into_iter().take(count).enumerate() {
                let Some(limits) = budget.reserve(count - index) else {
                    limit = active;
                    break;
                };
                pending.remove(id);
                active += 1;
                let hash = hashes.get(id).cloned();
                let sender = sender.clone();
                scope.spawn(move || {
                    let result = execute_guarded(root, id.clone(), job, hash, pool, limits);
                    let _ = sender.send((result, limits.cores.unwrap_or(0)));
                });
            }
            let ready_exists = pending.iter().any(|id|
                wf.jobs[id].needs.iter().all(|dep| done.contains_key(dep)));
            if active == 0 && (limit == 0 || !ready_exists) {
                refuse_pending(&mut pending, &mut done);
                break;
            }
            if active < limit && ready_exists { continue; }
            let (result, cores) = receiver.recv().expect("active job always sends a completion");
            budget.reserved -= cores;
            let elapsed = last_completion.elapsed().as_secs_f64();
            last_completion = Instant::now();
            adaptive.observe(elapsed, active >= adaptive.limit && !pending.is_empty());
            active -= 1;
            done.insert(result.id.clone(), result);
        }
    });
    done.into_values().collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn cargo_jobs_follow_free_memory_and_yield_to_the_repository_setting() {
        assert_eq!(cargo_jobs_for(Some(900), 32), 1);
        assert_eq!(cargo_jobs_for(Some(20 * 1024), 32), 1);
        assert_eq!(cargo_jobs_for(Some(48 * 1024), 32), 4);
        assert_eq!(cargo_jobs_for(Some(512 * 1024), 8), 8);
        assert_eq!(cargo_jobs_for(None, 32), 1);

        let root = std::env::temp_dir().join(format!("dmb-gate-cargo-jobs-{}", dmb_core::crypto::random_hex(6)));
        fs::create_dir_all(root.join(".cargo")).unwrap();
        fs::write(root.join(".cargo/config.toml"), "[build]\njobs = 3\n").unwrap();
        assert_eq!(cargo_jobs(&root, None), None);
        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn autonomy_ci_adaptation_respects_memory_and_measured_throughput() {
        assert_eq!(memory_cap(Some(2048), Some(4096), 512, 0), 4);
        assert_eq!(memory_cap(None, Some(256), 512, 0), 1);
        assert_eq!(memory_cap(None, Some(256), 512, 1), 1);
        assert_eq!(memory_cap(Some(256), Some(8192), 512, 0), 0);
        assert_eq!(memory_cap(None, None, 512, 0), 1);
        let mut policy = Adaptive::new(4);
        policy.observe(1.0, true);
        assert_eq!(policy.limit, 2);
        policy.observe(0.4, true);
        policy.observe(0.4, true);
        assert_eq!(policy.limit, 3);
        for _ in 0..3 { policy.observe(2.0, true); }
        assert_eq!(policy.limit, 2);
        for _ in 0..20 { policy.observe(0.01, true); }
        assert!(policy.limit <= 4);
    }
}
