use std::io;

pub(super) struct Process {
    pub identity: String,
    #[cfg(windows)]
    _handle: std::os::windows::io::OwnedHandle,
}

#[cfg(windows)]
pub(super) fn inspect(pid: u32) -> io::Result<Option<Process>> {
    use std::os::windows::io::{FromRawHandle, OwnedHandle};
    use windows_sys::Win32::Foundation::{ERROR_INVALID_PARAMETER, FILETIME, WAIT_OBJECT_0, WAIT_TIMEOUT};
    use windows_sys::Win32::System::Threading::{GetProcessTimes, OpenProcess, WaitForSingleObject, PROCESS_QUERY_LIMITED_INFORMATION, PROCESS_SYNCHRONIZE};

    let raw = unsafe { OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION | PROCESS_SYNCHRONIZE, 0, pid) };
    if raw.is_null() {
        let error = io::Error::last_os_error();
        if error.raw_os_error() == Some(ERROR_INVALID_PARAMETER as i32) { return Ok(None); }
        return Err(error);
    }
    // A Windows PID cannot be recycled while this handle remains open.
    let handle = unsafe { OwnedHandle::from_raw_handle(raw) };
    match unsafe { WaitForSingleObject(raw, 0) } {
        WAIT_OBJECT_0 => return Ok(None),
        WAIT_TIMEOUT => {}
        _ => return Err(io::Error::last_os_error()),
    }
    let [mut created, mut exited, mut kernel, mut user] = [FILETIME { dwLowDateTime: 0, dwHighDateTime: 0 }; 4];
    if unsafe { GetProcessTimes(raw, &mut created, &mut exited, &mut kernel, &mut user) } == 0 {
        return Err(io::Error::last_os_error());
    }
    let identity = format!("{:08x}{:08x}", created.dwHighDateTime, created.dwLowDateTime);
    Ok(Some(Process { identity, _handle: handle }))
}

#[cfg(target_os = "linux")]
pub(super) fn inspect(pid: u32) -> io::Result<Option<Process>> {
    let stat = match std::fs::read(format!("/proc/{pid}/stat")) {
        Err(error) if error.kind() == io::ErrorKind::NotFound => return Ok(None),
        result => result?,
    };
    // The comm field can contain arbitrary bytes, spaces and closing parentheses.
    let invalid = || io::Error::new(io::ErrorKind::InvalidData, "invalid process stat");
    let end = stat.iter().rposition(|&b| b == b')').ok_or_else(invalid)?;
    let mut fields = std::str::from_utf8(&stat[end + 1..]).map_err(|_| invalid())?.split_ascii_whitespace();
    if matches!(fields.next(), Some("Z" | "X")) { return Ok(None); }
    let group = fields.nth(1).and_then(|s| s.parse::<u32>().ok()).ok_or_else(invalid)?;
    if group != pid { return Ok(None); }
    let start = fields.nth(16).and_then(|s| s.parse::<u64>().ok()).ok_or_else(invalid)?;
    let boot = std::fs::read_to_string("/proc/sys/kernel/random/boot_id")?;
    Ok(Some(Process { identity: format!("{}:{start}", boot.trim()) }))
}

#[cfg(target_os = "macos")]
pub(super) fn inspect(pid: u32) -> io::Result<Option<Process>> {
    let mut info = std::mem::MaybeUninit::<libc::proc_bsdinfo>::uninit();
    let size = std::mem::size_of::<libc::proc_bsdinfo>() as i32;
    let read = unsafe { libc::proc_pidinfo(pid as i32, libc::PROC_PIDTBSDINFO, 0, info.as_mut_ptr().cast(), size) };
    if read != size {
        let error = io::Error::last_os_error();
        if error.raw_os_error() == Some(libc::ESRCH) { return Ok(None); }
        return Err(error);
    }
    let info = unsafe { info.assume_init() };
    if info.pbi_pgid != pid || info.pbi_status == libc::SZOMB as u32 { return Ok(None); }
    Ok(Some(Process { identity: format!("{}:{}", info.pbi_start_tvsec, info.pbi_start_tvusec) }))
}

#[cfg(not(any(windows, target_os = "linux", target_os = "macos")))]
pub(super) fn inspect(_: u32) -> io::Result<Option<Process>> {
    Err(io::Error::new(io::ErrorKind::Unsupported, "cannot verify process creation time"))
}

impl Process {
    pub fn terminate(&self, pid: u32) -> io::Result<()> {
        #[cfg(windows)]
        dmb_core::process::kill_process_tree(pid);
        #[cfg(unix)]
        if unsafe { libc::killpg(pid as i32, libc::SIGKILL) } == -1 {
            let error = io::Error::last_os_error();
            if error.raw_os_error() != Some(libc::ESRCH) { return Err(error); }
        }
        Ok(())
    }
}
