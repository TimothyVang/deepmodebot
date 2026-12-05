//! Windows Job Object RAII guard for reliable child-tree termination & memory limits.
//! On non-Windows platforms this is a lightweight no-op wrapper.

#[cfg(windows)]
mod imp {
    use std::ffi::c_void;
    use std::mem::zeroed;
    use std::ptr::null_mut;
    use windows_sys::Win32::Foundation::{CloseHandle, HANDLE};
    use windows_sys::Win32::System::JobObjects::{
        AssignProcessToJobObject, CreateJobObjectW, JobObjectExtendedLimitInformation,
        SetInformationJobObject, TerminateJobObject, JOBOBJECT_EXTENDED_LIMIT_INFORMATION,
        JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
    };
    use windows_sys::Win32::System::Threading::{
        OpenProcess, PROCESS_SET_QUOTA, PROCESS_TERMINATE,
    };

    pub struct JobGuard {
        handle: HANDLE,
    }

    unsafe impl Send for JobGuard {}
    unsafe impl Sync for JobGuard {}

    impl JobGuard {
        pub fn new_kill_on_close() -> std::io::Result<Self> {
            unsafe {
                let handle = CreateJobObjectW(null_mut(), null_mut());
                if handle.is_null() {
                    return Err(std::io::Error::last_os_error());
                }
                let mut info: JOBOBJECT_EXTENDED_LIMIT_INFORMATION = zeroed();
                info.BasicLimitInformation.LimitFlags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
                let ok = SetInformationJobObject(
                    handle,
                    JobObjectExtendedLimitInformation,
                    (&mut info as *mut JOBOBJECT_EXTENDED_LIMIT_INFORMATION).cast::<c_void>(),
                    std::mem::size_of::<JOBOBJECT_EXTENDED_LIMIT_INFORMATION>() as u32,
                );
                if ok == 0 {
                    let err = std::io::Error::last_os_error();
                    CloseHandle(handle);
                    return Err(err);
                }
                Ok(Self { handle })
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

        pub fn terminate(&self, exit_code: u32) {
            unsafe {
                let _ = TerminateJobObject(self.handle, exit_code);
            }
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
