//! Windows Job Object RAII guard for reliable child-tree termination & memory limits.
//! On non-Windows platforms this is a lightweight no-op wrapper.

#[cfg(windows)]
mod imp {
    use std::ffi::c_void;
    use std::mem::zeroed;
    use std::ptr::null_mut;
    use std::io;
    use std::os::windows::io::{AsRawHandle, FromRawHandle, OwnedHandle};
    use std::os::windows::process::CommandExt;
    use std::process::{Child, Command};
    use windows_sys::Win32::Foundation::{CloseHandle, HANDLE, INVALID_HANDLE_VALUE};
    use windows_sys::Win32::System::Diagnostics::ToolHelp::{
        CreateToolhelp32Snapshot, Thread32First, Thread32Next, THREADENTRY32, TH32CS_SNAPTHREAD,
    };
    use windows_sys::Win32::System::JobObjects::{
        AssignProcessToJobObject, CreateJobObjectW, JobObjectExtendedLimitInformation,
        QueryInformationJobObject, SetInformationJobObject, TerminateJobObject,
        JOBOBJECT_EXTENDED_LIMIT_INFORMATION, JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
    };
    use windows_sys::Win32::System::Threading::{
        OpenProcess, OpenThread, ResumeThread, CREATE_SUSPENDED, PROCESS_SET_QUOTA,
        PROCESS_TERMINATE, THREAD_SUSPEND_RESUME,
    };

    pub struct JobGuard {
        handle: HANDLE,
    }

    unsafe impl Send for JobGuard {}
    unsafe impl Sync for JobGuard {}

    impl JobGuard {
        /// A job that accounts for its processes and leaves them running when it is dropped.
        pub fn new_tracking() -> std::io::Result<Self> {
            let handle = unsafe { CreateJobObjectW(null_mut(), null_mut()) };
            if handle.is_null() {
                return Err(std::io::Error::last_os_error());
            }
            Ok(Self { handle })
        }

        pub fn new_kill_on_close() -> std::io::Result<Self> {
            let job = Self::new_tracking()?;
            unsafe {
                let mut info: JOBOBJECT_EXTENDED_LIMIT_INFORMATION = zeroed();
                info.BasicLimitInformation.LimitFlags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
                let ok = SetInformationJobObject(
                    job.handle,
                    JobObjectExtendedLimitInformation,
                    (&mut info as *mut JOBOBJECT_EXTENDED_LIMIT_INFORMATION).cast::<c_void>(),
                    std::mem::size_of::<JOBOBJECT_EXTENDED_LIMIT_INFORMATION>() as u32,
                );
                if ok == 0 {
                    return Err(std::io::Error::last_os_error());
                }
            }
            Ok(job)
        }

        /// The most memory, in bytes, that all processes of the job had committed at one time.
        pub fn peak_memory(&self) -> std::io::Result<u64> {
            unsafe {
                let mut info: JOBOBJECT_EXTENDED_LIMIT_INFORMATION = zeroed();
                let ok = QueryInformationJobObject(
                    self.handle,
                    JobObjectExtendedLimitInformation,
                    (&mut info as *mut JOBOBJECT_EXTENDED_LIMIT_INFORMATION).cast::<c_void>(),
                    std::mem::size_of::<JOBOBJECT_EXTENDED_LIMIT_INFORMATION>() as u32,
                    null_mut(),
                );
                if ok == 0 {
                    return Err(std::io::Error::last_os_error());
                }
                Ok(info.PeakJobMemoryUsed as u64)
            }
        }

        pub fn assign_pid(&self, pid: u32) -> std::io::Result<()> {
            unsafe {
                let proc_handle = OpenProcess(PROCESS_SET_QUOTA | PROCESS_TERMINATE, 0, pid);
                if proc_handle.is_null() {
                    return Err(std::io::Error::last_os_error());
                }
                let ok = AssignProcessToJobObject(self.handle, proc_handle);
                let err = std::io::Error::last_os_error();
                CloseHandle(proc_handle);
                if ok == 0 {
                    return Err(err);
                }
                Ok(())
            }
        }

        pub(crate) fn spawn_owned(&self, command: &mut Command) -> io::Result<Child> {
            command.creation_flags(crate::process::CREATE_NO_WINDOW | CREATE_SUSPENDED);
            let mut child = command.spawn()?;
            let attached = unsafe { AssignProcessToJobObject(self.handle, child.as_raw_handle()) };
            let start = if attached == 0 {
                Err(io::Error::last_os_error())
            } else {
                resume_initial_thread(child.id())
            };
            if let Err(error) = start {
                let _ = child.kill();
                let _ = child.wait();
                return Err(error);
            }
            Ok(child)
        }

        pub fn terminate(&self, exit_code: u32) {
            unsafe {
                let _ = TerminateJobObject(self.handle, exit_code);
            }
        }
    }

    fn resume_initial_thread(pid: u32) -> io::Result<()> {
        // std::process::Child retains the process handle, not the initial thread handle.
        // A newly created suspended process has exactly one thread and cannot fork yet.
        unsafe {
            let snapshot = CreateToolhelp32Snapshot(TH32CS_SNAPTHREAD, 0);
            if snapshot == INVALID_HANDLE_VALUE {
                return Err(io::Error::last_os_error());
            }
            let snapshot = OwnedHandle::from_raw_handle(snapshot);
            let mut entry: THREADENTRY32 = zeroed();
            entry.dwSize = std::mem::size_of::<THREADENTRY32>() as u32;
            let mut available = Thread32First(snapshot.as_raw_handle(), &mut entry);
            while available != 0 {
                if entry.th32OwnerProcessID == pid {
                    let thread = OpenThread(THREAD_SUSPEND_RESUME, 0, entry.th32ThreadID);
                    if thread.is_null() {
                        return Err(io::Error::last_os_error());
                    }
                    let thread = OwnedHandle::from_raw_handle(thread);
                    return match ResumeThread(thread.as_raw_handle()) {
                        1 => Ok(()),
                        u32::MAX => Err(io::Error::last_os_error()),
                        _ => Err(io::Error::other("unexpected initial thread suspend count")),
                    };
                }
                entry.dwSize = std::mem::size_of::<THREADENTRY32>() as u32;
                available = Thread32Next(snapshot.as_raw_handle(), &mut entry);
            }
            Err(io::Error::other("initial thread not found"))
        }
    }

    impl Drop for JobGuard {
        fn drop(&mut self) {
            unsafe {
                if !self.handle.is_null() {
                    CloseHandle(self.handle);
                }
            }
        }
    }
}

#[cfg(not(windows))]
mod imp {
    pub struct JobGuard;

    impl JobGuard {
        pub fn new_kill_on_close() -> std::io::Result<Self> {
            Ok(Self)
        }
        pub fn assign_pid(&self, _pid: u32) -> std::io::Result<()> {
            Ok(())
        }
        pub fn terminate(&self, _exit_code: u32) {}
    }
}

pub use imp::JobGuard;

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn creates_job_guard() {
        let res = JobGuard::new_kill_on_close();
        assert!(res.is_ok(), "JobGuard::new_kill_on_close failed: {:?}", res.as_ref().err());
        let j = res.expect("create job guard");
        j.terminate(0);
        drop(j);
    }
}
