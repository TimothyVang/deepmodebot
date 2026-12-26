//! How busy the processors of this machine are.

#[cfg(target_os = "linux")]
use std::fs;
use std::thread;
use std::time::Duration;

/// The share of all processors in use over `window`. An unreadable counter counts as fully busy.
pub fn busy(window: Duration) -> f64 {
    let Some((idle_before, total_before)) = cpu_ticks() else { return 1.0 };
    thread::sleep(window);
    let Some((idle_after, total_after)) = cpu_ticks() else { return 1.0 };
    let total = total_after.saturating_sub(total_before);
    if total == 0 { return 1.0; }
    1.0 - (idle_after.saturating_sub(idle_before) as f64 / total as f64).min(1.0)
}

#[cfg(target_os = "windows")]
fn cpu_ticks() -> Option<(u64, u64)> {
    #[link(name = "kernel32")]
    extern "system" { fn GetSystemTimes(idle: *mut u64, kernel: *mut u64, user: *mut u64) -> i32; }
    let (mut idle, mut kernel, mut user) = (0u64, 0u64, 0u64);
    if unsafe { GetSystemTimes(&mut idle, &mut kernel, &mut user) } == 0 { return None; }
    // Kernel time includes idle time.
    Some((idle, kernel + user))
}

#[cfg(target_os = "linux")]
fn cpu_ticks() -> Option<(u64, u64)> {
    let text = fs::read_to_string("/proc/stat").ok()?;
    let ticks: Vec<u64> = text.lines().next()?.strip_prefix("cpu ")?
        .split_whitespace().take(8).filter_map(|n| n.parse().ok()).collect();
    Some((ticks.get(3)? + ticks.get(4)?, ticks.iter().sum()))
}

#[cfg(target_os = "macos")]
fn cpu_ticks() -> Option<(u64, u64)> {
    use std::os::raw::{c_int, c_uint};
    unsafe extern "C" {
        fn mach_host_self() -> c_uint;
        fn host_statistics(host: c_uint, flavor: c_int, info: *mut c_int, count: *mut c_uint) -> c_int;
    }
    const HOST_CPU_LOAD_INFO: c_int = 3;
    const IDLE: usize = 2;
    static HOST: std::sync::OnceLock<c_uint> = std::sync::OnceLock::new();
    let host = *HOST.get_or_init(|| unsafe { mach_host_self() });
    let mut ticks = [0u32; 4];
    let mut count = ticks.len() as c_uint;
    if unsafe { host_statistics(host, HOST_CPU_LOAD_INFO, ticks.as_mut_ptr().cast(), &mut count) } != 0 {
        return None;
    }
    Some((u64::from(ticks[IDLE]), ticks.iter().map(|t| u64::from(*t)).sum()))
}

#[cfg(not(any(target_os = "windows", target_os = "linux", target_os = "macos")))]
fn cpu_ticks() -> Option<(u64, u64)> { None }
