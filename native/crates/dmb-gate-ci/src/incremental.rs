use super::*;
use serde::{Deserialize, Serialize};

const FILE: &str = ".scratch/dmb-ci-dependencies-v1.json";

#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct Entry {
    stamp: String,
    identity: String,
}

#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct Store {
    version: u32,
    root: String,
    entries: BTreeMap<String, Entry>,
}

#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct Envelope {
    data: String,
    checksum: String,
}

pub(super) struct Cache {
    root: PathBuf,
    old: BTreeMap<String, Entry>,
    current: BTreeMap<String, Entry>,
    #[cfg(test)]
    reads: usize,
}

impl Cache {
    pub(super) fn load(root: &Path) -> Self {
        let old = fs::read(root.join(FILE)).ok().and_then(|bytes| {
            let envelope: Envelope = serde_json::from_slice(&bytes).ok()?;
            if sha256_hex(envelope.data.as_bytes()) != envelope.checksum { return None; }
            let store: Store = serde_json::from_str(&envelope.data).ok()?;
            if store.version != 1 || store.root != root.to_str()? { return None; }
            if store.entries.values().any(|entry| {
                let Some((mode, digest)) = entry.identity.split_once(':') else { return true; };
                mode.parse::<u32>().is_err() || digest.len() != 64
                    || !digest.bytes().all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b))
            }) { return None; }
            Some(store.entries)
        }).unwrap_or_default();
        Self { root: root.to_owned(), old, current: BTreeMap::new(), #[cfg(test)] reads: 0 }
    }

    pub(super) fn identity(&mut self, path: &Path, rel: &str) -> Option<String> {
        let before = if app_alias(path) { None } else { stamp(path) };
        if let Some(stamp) = before.as_ref() {
            if let Some(entry) = self.old.remove(rel) {
                if entry.stamp == *stamp {
                    let identity = entry.identity.clone();
                    self.current.insert(rel.to_owned(), entry);
                    return Some(identity);
                }
            }
        }
        #[cfg(test)]
        { self.reads += 1; }
        let identity = file_identity(path)?;
        if let Some(before) = before {
            if stamp(path).as_ref() != Some(&before) { return None; }
            if identity.split(':').count() == 2 {
                self.current.insert(rel.to_owned(), Entry { stamp: before, identity: identity.clone() });
            }
        }
        Some(identity)
    }

    pub(super) fn save(self) {
        let Some(root) = self.root.to_str() else { return; };
        let store = Store { version: 1, root: root.to_owned(), entries: self.current };
        let Ok(data) = serde_json::to_string(&store) else { return; };
        let envelope = Envelope { checksum: sha256_hex(data.as_bytes()), data };
        let Ok(bytes) = serde_json::to_vec(&envelope) else { return; };
        let path = self.root.join(FILE);
        if dmb_core::paths::real_path(&path) == dmb_core::paths::real_path(&self.root).join(FILE) {
            let _ = dmb_core::paths::atomic_write_bytes(&path, &bytes);
        }
    }
}

#[cfg(target_os = "linux")]
fn stamp(path: &Path) -> Option<String> {
    use std::ffi::CString;
    use std::os::unix::ffi::OsStrExt;
    use std::os::unix::fs::MetadataExt;
    use std::os::raw::{c_char, c_int, c_long};
    unsafe extern "C" { fn statfs(path: *const c_char, buf: *mut c_long) -> c_int; }
    let name = CString::new(path.as_os_str().as_bytes()).ok()?;
    let mut info = [0 as c_long; 32];
    if unsafe { statfs(name.as_ptr(), info.as_mut_ptr()) } != 0 { return None; }
    // Restrict reuse to local filesystems with inode change timestamps.
    if !matches!(info[0] as u64, 0xef53 | 0x58465342 | 0x9123683e | 0x01021994) { return None; }
    let m = fs::metadata(path).ok()?;
    Some(format!("{}:{}:{}:{}:{}:{}:{}:{}", m.dev(), m.ino(), m.mode(), m.len(),
        m.mtime(), m.mtime_nsec(), m.ctime(), m.ctime_nsec()))
}

#[cfg(windows)]
fn stamp(path: &Path) -> Option<String> {
    use std::os::windows::ffi::OsStrExt;
    use std::os::windows::io::AsRawHandle;
    use std::ffi::c_void;
    #[repr(C)]
    struct Basic { creation: i64, access: i64, write: i64, change: i64, attributes: u32 }
    #[repr(C)]
    struct ByHandle { attributes: u32, creation: [u32; 2], access: [u32; 2], write: [u32; 2], volume: u32,
        size_high: u32, size_low: u32, links: u32, index_high: u32, index_low: u32 }
    #[link(name = "kernel32")]
    unsafe extern "system" {
        fn GetVolumePathNameW(path: *const u16, volume: *mut u16, len: u32) -> i32;
        fn GetDriveTypeW(root: *const u16) -> u32;
        fn GetVolumeInformationW(root: *const u16, name: *mut u16, name_len: u32, serial: *mut u32,
            max_component: *mut u32, flags: *mut u32, filesystem: *mut u16, filesystem_len: u32) -> i32;
        fn GetFileInformationByHandle(handle: *mut c_void, info: *mut ByHandle) -> i32;
        fn GetFileInformationByHandleEx(handle: *mut c_void, class: u32, info: *mut c_void, size: u32) -> i32;
    }
    let name: Vec<u16> = path.as_os_str().encode_wide().chain(Some(0)).collect();
    let mut volume = [0u16; 32768];
    if unsafe { GetVolumePathNameW(name.as_ptr(), volume.as_mut_ptr(), volume.len() as u32) } == 0
        || unsafe { GetDriveTypeW(volume.as_ptr()) } != 3 { return None; }
    let mut filesystem = [0u16; 32];
    if unsafe { GetVolumeInformationW(volume.as_ptr(), std::ptr::null_mut(), 0, std::ptr::null_mut(),
        std::ptr::null_mut(), std::ptr::null_mut(), filesystem.as_mut_ptr(), filesystem.len() as u32) } == 0
        || !filesystem.starts_with(&[78, 84, 70, 83, 0]) { return None; }
    let file = fs::File::open(path).ok()?;
    let handle = file.as_raw_handle() as *mut c_void;
    let mut basic: Basic = unsafe { std::mem::zeroed() };
    let mut info: ByHandle = unsafe { std::mem::zeroed() };
    if unsafe { GetFileInformationByHandle(handle, &mut info) } == 0
        || unsafe { GetFileInformationByHandleEx(handle, 0, &mut basic as *mut _ as *mut c_void,
            std::mem::size_of::<Basic>() as u32) } == 0 { return None; }
    Some(format!("{}:{}:{}:{}:{}:{}:{}:{}:{}", info.volume, info.index_high, info.index_low,
        info.size_high, info.size_low, basic.attributes, basic.creation, basic.write, basic.change))
}

#[cfg(not(any(target_os = "linux", windows)))]
fn stamp(_path: &Path) -> Option<String> { None }

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn efficiency_fingerprint_includes_installed_generated_and_editor_files() {
        let repo = dmb_gate_base::testing::TestRepo::new("efficiency-fingerprint-packages");
        let root = &repo.0;
        let package = root.join(".venv/Lib/site-packages/pkg/__pycache__/module.pyc");
        let editor = root.join("node_modules/pkg/cache.tmp");
        let scratch = root.join("nested/.scratch/ignored");
        for path in [&package, &editor, &scratch] {
            fs::create_dir_all(path.parent().unwrap()).unwrap();
            fs::write(path, b"before").unwrap();
        }
        let first = super::super::source_digest(root).unwrap();
        fs::write(&scratch, b"after").unwrap();
        assert_eq!(first, super::super::source_digest(root).unwrap());
        fs::write(&package, b"after").unwrap();
        let second = super::super::source_digest(root).unwrap();
        assert_ne!(first, second);
        fs::write(&editor, b"after").unwrap();
        assert_ne!(second, super::super::source_digest(root).unwrap());
    }

    #[test]
    fn efficiency_fingerprint_reuses_bytes_and_rejects_drift_replacement_and_corruption() {
        let repo = dmb_gate_base::testing::TestRepo::new("efficiency-fingerprint");
        let root = &repo.0;
        let path = root.join("node_modules/pkg/index.js");
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        fs::write(&path, b"first").unwrap();
        let modified = fs::metadata(&path).unwrap().modified().unwrap();
        let reliable = stamp(&path).is_some();
        let mut first = Cache::load(root);
        let original = first.identity(&path, "node_modules/pkg/index.js").unwrap();
        assert_eq!(first.reads, 1);
        first.save();
        let mut second = Cache::load(root);
        assert_eq!(second.identity(&path, "node_modules/pkg/index.js").unwrap(), original);
        assert_eq!(second.reads, usize::from(!reliable));
        second.save();
        fs::write(&path, b"other").unwrap();
        fs::File::options().write(true).open(&path).unwrap()
            .set_times(fs::FileTimes::new().set_modified(modified)).unwrap();
        let mut drift = Cache::load(root);
        let changed = drift.identity(&path, "node_modules/pkg/index.js").unwrap();
        assert_ne!(changed, original);
        assert_eq!(drift.reads, 1);
        drift.save();
        let replacement = root.join("replacement");
        fs::write(&replacement, b"third").unwrap();
        fs::remove_file(&path).unwrap();
        fs::rename(replacement, &path).unwrap();
        fs::File::options().write(true).open(&path).unwrap()
            .set_times(fs::FileTimes::new().set_modified(modified)).unwrap();
        let mut replaced = Cache::load(root);
        assert_ne!(replaced.identity(&path, "node_modules/pkg/index.js").unwrap(), changed);
        assert_eq!(replaced.reads, 1);
        replaced.save();
        fs::write(root.join(FILE), b"corrupt").unwrap();
        let mut corrupt = Cache::load(root);
        corrupt.identity(&path, "node_modules/pkg/index.js").unwrap();
        assert_eq!(corrupt.reads, 1);
    }
}
