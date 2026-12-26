//! A command that must stop before its caller gives back a file lock.

use std::fs::File;
use std::io;
use std::process::{Child, ChildStdin, Command, ExitStatus};

pub struct LeasedChild {
    child: Child,
    #[cfg(unix)]
    cancel: Option<io::PipeWriter>,
    #[cfg(windows)]
    job: crate::windows_job::JobGuard,
}

impl LeasedChild {
    pub fn spawn(lock: &File, command: Command, configure: impl FnOnce(&mut Command)) -> io::Result<Self> {
        #[cfg(unix)]
        {
            use std::os::fd::AsRawFd;
            use std::os::unix::process::CommandExt;

            let (reader, writer) = io::pipe()?;
            let lease = lock.as_raw_fd();
            let cancel = reader.as_raw_fd();
            let mut guard = Command::new(std::env::current_exe()?);
            guard.process_group(0).arg("__leased").arg(lease.to_string()).arg(cancel.to_string())
                .arg(command.get_program()).args(command.get_args());
            configure(&mut guard);
            // Only this fork inherits the lease. Other workers may be spawning concurrently.
            unsafe { guard.pre_exec(move || inherit(lease, true).and_then(|()| inherit(cancel, true))); }
            Ok(Self { child: guard.spawn()?, cancel: Some(writer) })
        }
        #[cfg(windows)]
        {
            let _ = lock;
            let mut command = command;
            configure(&mut command);
            let job = crate::windows_job::JobGuard::new_kill_on_close()?;
            Ok(Self { child: job.spawn_owned(&mut command)?, job })
        }
    }

    pub fn take_stdin(&mut self) -> Option<ChildStdin> { self.child.stdin.take() }
    pub fn try_wait(&mut self) -> io::Result<Option<ExitStatus>> { self.child.try_wait() }
    pub fn wait(mut self) -> io::Result<ExitStatus> { self.child.wait() }
}

impl Drop for LeasedChild {
    fn drop(&mut self) {
        #[cfg(unix)]
        drop(self.cancel.take());
        #[cfg(windows)]
        self.job.terminate(1);
        let _ = self.child.wait();
    }
}

#[cfg(unix)]
fn inherit(fd: i32, enabled: bool) -> io::Result<()> {
    let flags = if enabled { 0 } else { libc::FD_CLOEXEC };
    if unsafe { libc::fcntl(fd, libc::F_SETFD, flags) } == -1 { return Err(io::Error::last_os_error()); }
    Ok(())
}

#[cfg(unix)]
pub fn supervise(args: &[String]) -> io::Result<std::process::ExitCode> {
    use std::os::unix::process::CommandExt;
    use std::process::ExitCode;

    let [lease, cancel, program, rest @ ..] = args else { return Err(io::Error::other("missing leased command")); };
    let fd = |s: &str| s.parse::<i32>().map_err(io::Error::other);
    let cancel = fd(cancel)?;
    inherit(fd(lease)?, false)?;
    inherit(cancel, false)?;
    #[cfg(target_os = "linux")]
    if unsafe { libc::prctl(libc::PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0) } != 0 { return Err(io::Error::last_os_error()); }

    let mut pipe = libc::pollfd { fd: cancel, events: libc::POLLIN, revents: 0 };
    let mut child = Command::new(program).args(rest).process_group(0).spawn()
        .map_err(|error| io::Error::other(format!("cannot start {program}: {error}")))?;
    unsafe { libc::close(libc::STDIN_FILENO); }
    let group = child.id() as i32;
    let result = loop {
        match child.try_wait() {
            Ok(None) => {}
            result => break result,
        }
        match unsafe { libc::poll(&mut pipe, 1, 20) } {
            0 => {}
            -1 if io::Error::last_os_error().kind() == io::ErrorKind::Interrupted => {}
            _ => break Ok(None),
        }
    };
    unsafe { libc::kill(-group, libc::SIGKILL); }
    let _ = child.wait();
    drain(group);
    Ok(ExitCode::from(result?.and_then(|s| s.code()).unwrap_or(1) as u8))
}

#[cfg(target_os = "linux")]
fn drain(_group: i32) {
    // As a subreaper we also adopt grandchildren that started their own sessions.
    loop {
        match unsafe { libc::waitpid(-1, std::ptr::null_mut(), libc::WNOHANG) } {
            -1 if io::Error::last_os_error().raw_os_error() == Some(libc::ECHILD) => return,
            0 => {
                if let Ok(children) = std::fs::read_to_string("/proc/thread-self/children") {
                    for pid in children.split_whitespace().filter_map(|pid| pid.parse::<i32>().ok()) {
                        unsafe { libc::kill(pid, libc::SIGKILL); }
                    }
                }
                std::thread::sleep(std::time::Duration::from_millis(5));
            }
            _ => {}
        }
    }
}

#[cfg(all(unix, not(target_os = "linux")))]
fn drain(group: i32) {
    while unsafe { libc::kill(-group, libc::SIGKILL) } == 0 {
        std::thread::sleep(std::time::Duration::from_millis(5));
    }
}
