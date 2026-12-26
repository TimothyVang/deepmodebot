//! Cores are really shared between processes, and free again when one is killed.

use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::sync::Mutex;
use std::thread::sleep;
use std::time::{Duration, Instant};

use dmb_core::crypto::random_hex;
use dmb_core::load::{entries, take, Kind, Machine};

const HOLD: &str = "DMB_LOAD_TEST_HOLD";
const CHILD: &str = "DMB_LOAD_TEST_CHILD";
const MACHINE: Machine = Machine { cores: 8 };

/// Does nothing in a normal run: the test below starts it as a second process that holds cores.
#[test]
fn hold_cores_until_killed() {
    let Some(dir) = std::env::var_os(HOLD) else { return };
    let held = take(Path::new(&dir), &MACHINE, Kind::Normal, 7, "holder", |_| {}).unwrap();
    assert!(held.entry.running);
    if let Some(program) = std::env::var_os(CHILD) {
        let mut child = Command::new(program);
        held.give_to(&mut child).unwrap();
        child.arg("60").spawn().unwrap().wait().unwrap();
    }
    sleep(Duration::from_secs(60));
}

fn directory() -> PathBuf { std::env::temp_dir().join(format!("dmb-load-{}", random_hex(6))) }

fn wait_until(what: &str, mut done: impl FnMut() -> bool) {
    let start = Instant::now();
    while !done() {
        assert!(start.elapsed() < Duration::from_secs(60), "{what} never happened");
        sleep(Duration::from_millis(50));
    }
}

fn holder(dir: &Path, program: Option<&Path>) -> Child {
    let mut holder = Command::new(std::env::current_exe().unwrap());
    holder.args(["--exact", "hold_cores_until_killed"]).env(HOLD, dir).stdout(Stdio::null());
    if let Some(program) = program { holder.env(CHILD, program); }
    let child = holder.spawn().unwrap();
    wait_until("the holder's start", || entries(dir).unwrap().iter().any(|entry| entry.running));
    child
}

#[test]
fn a_killed_process_gives_its_cores_back() {
    let dir = directory();
    let mut child = holder(&dir, None);
    std::thread::scope(|scope| {
        let waiter = scope.spawn(|| take(&dir, &MACHINE, Kind::Normal, 7, "waiter", |_| {}).unwrap().entry.who.clone());
        wait_until("the waiter's place in line", || entries(&dir).unwrap().len() == 2);
        sleep(Duration::from_secs(2));
        let seen: Vec<_> = entries(&dir).unwrap().into_iter().map(|entry| (entry.who, entry.running)).collect();
        assert_eq!(seen, [("holder".to_string(), true), ("waiter".to_string(), false)]);
        child.kill().unwrap();
        child.wait().unwrap();
        assert_eq!(waiter.join().unwrap(), "waiter");
    });
    assert!(entries(&dir).unwrap().is_empty());
    let _ = std::fs::remove_dir_all(dir);
}

#[test]
fn many_starting_at_once_never_hold_more_than_the_budget() {
    let dir = directory();
    let most = Mutex::new(0);
    std::thread::scope(|scope| {
        for n in 0..6 {
            let (dir, most) = (&dir, &most);
            scope.spawn(move || {
                let _held = take(dir, &MACHINE, Kind::Normal, 3, &format!("job {n}"), |_| {}).unwrap();
                let used: usize = entries(dir).unwrap().iter().filter(|entry| entry.running).map(|entry| entry.cores).sum();
                let mut most = most.lock().unwrap();
                *most = used.max(*most);
                drop(most);
                sleep(Duration::from_millis(700));
            });
        }
    });
    let most = *most.lock().unwrap();
    assert!((3..=MACHINE.budget()).contains(&most), "{most} cores were held at once");
    let _ = std::fs::remove_dir_all(dir);
}

/// On Windows the process tree ends with its holder instead.
#[cfg(unix)]
#[test]
fn a_command_that_outlives_its_killed_wrapper_keeps_its_cores() {
    let dir = directory();
    let script = std::env::temp_dir().join(format!("dmb-load-child-{}", random_hex(6)));
    std::fs::write(&script, format!("#!/bin/sh\necho $$ > {}\nexec sleep \"$1\"\n", script.with_extension("pid").display())).unwrap();
    std::fs::set_permissions(&script, std::os::unix::fs::PermissionsExt::from_mode(0o755)).unwrap();
    let mut wrapper = holder(&dir, Some(&script));
    let pid_file = script.with_extension("pid");
    wait_until("the command's start", || std::fs::read_to_string(&pid_file).is_ok_and(|pid| pid.ends_with('\n')));
    wrapper.kill().unwrap();
    wrapper.wait().unwrap();
    assert!(entries(&dir).unwrap().iter().any(|entry| entry.running), "the command still uses the cores");
    let pid = std::fs::read_to_string(&pid_file).unwrap();
    assert!(Command::new("kill").arg(pid.trim()).status().unwrap().success());
    wait_until("the cores' return", || entries(&dir).unwrap().is_empty());
    let _ = std::fs::remove_dir_all(dir);
}
