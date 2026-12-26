use super::*;
use std::net::TcpListener;

const ENABLE: &str = "DMB_CI_BUILD_WORKER";

struct Configuration {
    worker: PathBuf,
    cargo: PathBuf,
    rustc: PathBuf,
    common: PathBuf,
    identity: String,
}

fn output(command: &mut Command) -> Result<String, String> {
    let result = command.output().map_err(|error| format!("build worker command failed: {error}"))?;
    if !result.status.success() {
        return Err(format!("build worker command failed: {}", String::from_utf8_lossy(&result.stderr).trim()));
    }
    String::from_utf8(result.stdout).map_err(|_| "build worker command returned non-UTF-8 output".into())
}

fn canonical(path: &Path) -> Result<PathBuf, String> {
    fs::canonicalize(path).map(|path| dmb_core::paths::strip_win_namespace(&path))
        .map_err(|error| format!("cannot resolve build path: {error}"))
}

fn executable(path: &Path, root: &Path, explicitly_selected: bool) -> Result<PathBuf, String> {
    if !path.is_absolute() { return Err("build worker executables must have absolute paths".into()); }
    let path = canonical(path)?;
    if !path.is_file() || !explicitly_selected && path.starts_with(root) {
        return Err("discovered build executable must be a file outside the source worktree".into());
    }
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        if fs::metadata(&path).map_err(|error| error.to_string())?.permissions().mode() & 0o111 == 0 {
            return Err("build executable is not executable".into());
        }
    }
    #[cfg(windows)]
    if !path.extension().and_then(|extension| extension.to_str()).is_some_and(|extension| extension.eq_ignore_ascii_case("exe")) {
        return Err("build executable must be a native .exe".into());
    }
    Ok(path)
}

fn installed(root: &Path, name: &str) -> Result<PathBuf, String> {
    let path = cache::resolve_tool(root, name).ok_or_else(|| format!("build worker requires {name} on PATH"))?;
    executable(&path, root, false)
}

impl Configuration {
    fn discover(root: &Path, worker: &Path) -> Result<Self, String> {
        let root = canonical(root)?;
        let worker = executable(worker, &root, true)?;
        let git = installed(&root, "git")?;
        let common = output(Command::new(&git).current_dir(&root)
            .args(["rev-parse", "--path-format=absolute", "--git-common-dir"]))?;
        let common = canonical(Path::new(common.trim()))?;
        let git_dir = output(Command::new(&git).current_dir(&root).args(["rev-parse", "--absolute-git-dir"]))?;
        let git_dir = canonical(Path::new(git_dir.trim()))?;
        if git_dir != common && !git_dir.starts_with(common.join("worktrees")) {
            return Err("Git worktree is not registered in its common directory".into());
        }
        let resolve = |name: &str| -> Result<PathBuf, String> {
            if let Ok(rustup) = installed(&root, "rustup") {
                let path = output(Command::new(rustup).current_dir(&root).args(["which", name]))?;
                executable(Path::new(path.trim()), &root, false)
            } else { installed(&root, name) }
        };
        let cargo = resolve("cargo")?;
        let rustc = resolve("rustc")?;
        let version = output(Command::new(&worker).arg("--version"))?;
        if !version.trim().starts_with("sccache ") { return Err("DMB_CI_BUILD_WORKER must name sccache".into()); }
        let rust_version = output(Command::new(&rustc).arg("-vV"))?;
        let cargo_version = output(Command::new(&cargo).arg("-V"))?;
        let mut identity = format!("build-pool-v1\0{}\0{version}\0{rust_version}\0{cargo_version}", common.display());
        for path in [&worker, &cargo, &rustc] {
            let digest = cache::file_identity(path).ok_or_else(|| format!("cannot fingerprint {}", path.display()))?;
            identity.push_str(&format!("\0{}\0{digest}", path.display()));
        }
        Ok(Self { worker, cargo, rustc, common, identity: sha256_hex(identity.as_bytes()) })
    }
}

pub(super) fn receipt_identity(root: &Path) -> Result<String, String> {
    match std::env::var_os(ENABLE) {
        None => Ok("disabled".into()),
        Some(path) => Configuration::discover(root, Path::new(&path)).map(|config| config.identity),
    }
}

pub(super) fn directory(parent: &Path, name: &str) -> Result<PathBuf, String> {
    let path = parent.join(name);
    match fs::create_dir(&path) {
        Ok(()) => {},
        Err(error) if error.kind() == std::io::ErrorKind::AlreadyExists => {},
        Err(error) => return Err(format!("cannot create build cache: {error}")),
    }
    let metadata = fs::symlink_metadata(&path).map_err(|error| error.to_string())?;
    if !metadata.is_dir() || metadata.file_type().is_symlink()
        || canonical(&path)? != path {
        return Err("build cache directories must not be symlinks or redirected directories".into());
    }
    Ok(path)
}

pub(super) struct BuildPool {
    config: Configuration,
    storage: PathBuf,
    port: u16,
    started: bool,
}

impl BuildPool {
    pub fn start(root: &Path, additional: Option<&Path>) -> Result<Option<Self>, String> {
        let Some(worker) = std::env::var_os(ENABLE) else {
            if additional.is_some() { return Err("--build-worktree requires DMB_CI_BUILD_WORKER".into()); }
            return Ok(None);
        };
        let config = Configuration::discover(root, Path::new(&worker))?;
        if let Some(other) = additional {
            let other = Configuration::discover(other, Path::new(&worker))?;
            if config.identity != other.identity {
                return Err("additional build worktree must share the Git common directory and exact toolchain".into());
            }
        }
        let base = directory(&config.common, "dmb-build-pool")?;
        let storage = directory(&base, &config.identity)?;
        directory(&storage, "cache")?;
        directory(&storage, "targets")?;
        let config_file = storage.join("sccache.toml");
        if config_file.try_exists().map_err(|error| error.to_string())? {
            let metadata = fs::symlink_metadata(&config_file).map_err(|error| error.to_string())?;
            if !metadata.is_file() || metadata.file_type().is_symlink()
                || canonical(&config_file)? != config_file
                || !fs::read(&config_file).map_err(|error| error.to_string())?.is_empty() {
                return Err("build pool sccache configuration must be an empty regular file".into());
            }
        } else {
            fs::OpenOptions::new().write(true).create_new(true).open(&config_file)
                .map_err(|error| format!("cannot create isolated sccache configuration: {error}"))?;
        }
        let listener = TcpListener::bind(("127.0.0.1", 0)).map_err(|error| error.to_string())?;
        let port = listener.local_addr().map_err(|error| error.to_string())?.port();
        let mut pool = Self { config, storage, port, started: false };
        let mut command = Command::new(&pool.config.worker);
        pool.configure(&mut command, root)?;
        drop(listener);
        // --start-server fails if this port was claimed; never attach to an existing server.
        output(command.arg("--start-server"))?;
        pool.started = true;
        Ok(Some(pool))
    }

    pub fn configure(&self, command: &mut Command, root: &Path) -> Result<(), String> {
        let root = canonical(root)?;
        let worktree = sha256_hex(root.to_string_lossy().as_bytes());
        let targets = directory(&self.storage.join("targets"), &worktree)?;
        for (key, _) in std::env::vars_os() {
            if key.to_string_lossy().to_ascii_uppercase().starts_with("SCCACHE_") { command.env_remove(key); }
        }
        let paths = std::env::var_os("PATH").unwrap_or_default();
        let path = std::env::join_paths(std::iter::once(self.config.cargo.parent().expect("cargo parent").to_owned())
            .chain(std::env::split_paths(&paths))).map_err(|error| error.to_string())?;
        command.env("PATH", path).env("RUSTC", &self.config.rustc)
            .env("RUSTC_WRAPPER", &self.config.worker).env_remove("RUSTC_WORKSPACE_WRAPPER")
            .env("CARGO_INCREMENTAL", "0").env("CARGO_TARGET_DIR", targets)
            .env("SCCACHE_DIR", self.storage.join("cache"))
            .env("SCCACHE_CONF", self.storage.join("sccache.toml"))
            .env("SCCACHE_SERVER_PORT", self.port.to_string())
            .env("SCCACHE_IDLE_TIMEOUT", "120").env("SCCACHE_CACHE_SIZE", "2G")
            .env("SCCACHE_BASEDIRS", root);
        Ok(())
    }
}

impl Drop for BuildPool {
    fn drop(&mut self) {
        if !self.started { return; }
        let mut command = Command::new(&self.config.worker);
        // Only the explicitly started, run-scoped endpoint is ever stopped.
        if self.configure(&mut command, &self.config.common).is_ok() {
            let _ = command.arg("--stop-server").output();
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn efficiency_build_rejects_missing_and_relative_worker() {
        let root = std::env::current_dir().unwrap();
        assert!(Configuration::discover(&root, Path::new("sccache")).is_err());
        assert!(Configuration::discover(&root, &root.join("missing-sccache.exe")).is_err());
    }

    #[test]
    fn efficiency_build_real_second_compile_and_scoped_worker() {
        let fixture = dmb_gate_base::testing::TestRepo::new("efficiency-build");
        let root = canonical(&fixture.0).unwrap();
        let source = root.join("lib.rs");
        fs::write(&source, "pub fn answer() -> u32 { 42 }\n").unwrap();
        let compiler = if let Ok(rustup) = installed(&root, "rustup") {
            let path = output(Command::new(rustup).args(["which", "rustc"])).unwrap();
            executable(Path::new(path.trim()), &root, false).unwrap()
        } else { installed(&root, "rustc").unwrap() };
        let artifact = root.join("libefficiency_build.rlib");
        for _ in 0..2 {
            output(Command::new(&compiler).current_dir(&root).args(["--crate-name", "efficiency_build",
                "--crate-type", "lib"]).arg(&source).arg("-o").arg(&artifact)).unwrap();
            assert!(fs::metadata(&artifact).unwrap().len() > 0);
            fs::remove_file(&artifact).unwrap();
        }
        let Some(worker) = std::env::var_os(ENABLE) else {
            assert!(Configuration::discover(&root, &root.join("missing-worker")).is_err());
            return;
        };
        let git = installed(&root, "git").unwrap();
        output(Command::new(&git).arg("-C").arg(&root).args(["init", "-q"])).unwrap();
        let hooks = root.join(".scratch/hooks");
        fs::create_dir_all(&hooks).unwrap();
        output(Command::new(&git).arg("-C").arg(&root).args(["add", "lib.rs"])).unwrap();
        output(Command::new(&git).arg("-C").arg(&root).arg("-c").arg(format!("core.hooksPath={}", hooks.display()))
            .args(["-c", "user.name=Build Test",
            "-c", "user.email=build@example.invalid", "-c", "commit.gpgsign=false",
            "commit", "-qm", "fixture"])).unwrap();
        let other = root.join("other");
        output(Command::new(&git).arg("-C").arg(&root).arg("-c").arg(format!("core.hooksPath={}", hooks.display()))
            .args(["worktree", "add", "--detach"])
            .arg(&other).arg("HEAD")).unwrap();
        let expected = Configuration::discover(&root, Path::new(&worker)).unwrap().identity;
        assert_eq!(expected, Configuration::discover(&other, Path::new(&worker)).unwrap().identity);
        let pool = BuildPool::start(&root, Some(&other)).unwrap().unwrap();
        let port = pool.port;
        for worktree in [&root, &other] {
            let out = worktree.join(".scratch");
            fs::create_dir_all(&out).unwrap();
            let mut command = Command::new(&pool.config.worker);
            pool.configure(&mut command, worktree).unwrap();
            output(command.current_dir(worktree).arg(&compiler).args(["--crate-name", "efficiency_build",
                "--crate-type", "lib", "--emit", "link", "lib.rs", "--out-dir"]).arg(&out)).unwrap();
            assert!(out.join("libefficiency_build.rlib").is_file());
        }
        let mut stats = Command::new(&pool.config.worker);
        pool.configure(&mut stats, &root).unwrap();
        let stats = output(stats.args(["--show-stats", "--stats-format=json"])).unwrap();
        let stats: serde_json::Value = serde_json::from_str(&stats).unwrap();
        assert_eq!(stats["stats"]["compile_requests"].as_u64(), Some(2));
        assert_eq!(pool.port, port);
        let mut first = Command::new(&compiler);
        let mut second = Command::new(&compiler);
        pool.configure(&mut first, &root).unwrap();
        pool.configure(&mut second, &other).unwrap();
        let target = |command: &Command| command.get_envs().find(|(key, _)| *key == "CARGO_TARGET_DIR")
            .unwrap().1.unwrap().to_owned();
        assert_ne!(target(&first), target(&second));
        drop(pool);
        let endpoint = std::net::SocketAddr::from(([127, 0, 0, 1], port));
        assert!(std::net::TcpStream::connect_timeout(&endpoint, std::time::Duration::from_millis(500)).is_err());
    }

    #[test]
    fn efficiency_build_refuses_redirected_cache_storage() {
        let root = std::env::current_dir().unwrap().join(".scratch/tmp");
        fs::create_dir_all(&root).unwrap();
        let root = canonical(&root).unwrap();
        let path = root.join(format!("build-pool-error-{}", std::process::id()));
        fs::write(&path, b"not a directory").unwrap();
        assert!(directory(&root, path.file_name().unwrap().to_str().unwrap()).is_err());
        fs::remove_file(path).unwrap();
    }
}
