use std::collections::HashSet;
use std::path::PathBuf;

pub(super) const HELP: &str = "Usage: dmb gate ci [run|validate|plan] [OPTIONS]\n\n  --root PATH          Repository containing .deepmodebot/ci.yml\n  --jobs ID[,ID...]     Select jobs and their transitive prerequisites\n  --cached             Reuse successful input snapshots, sharing identical test runs\n                       across registered worktrees at the same commit\n  --full               Run every job without reading or writing the cache; a passing\n                       full run for the same file contents is reused instead\n  --rerun              With --full, run again even when a matching receipt exists\n  --parallelism N      Maximum concurrent jobs (also capped by available CPUs)\n  --memory-mb N        Maximum aggregate job memory budget in MiB\n  --job-memory-mb N    Reserved memory per job, default 512 MiB\n  --json               Emit a JSON result\n  -h, --help           Print this help\n\nDispatch is dependency-ready, CPU/memory bounded and throughput-adaptive.\nCache snapshots include undeclared repository files, workflow, environment and\nresolved executable bytes. Missing inputs, unreadable files, symlinks or unknown\ncommands disable reuse. --full cannot be combined with --cached or --jobs.\nA successful unchanged --full writes .scratch/dmb-ci-full.json. Merge requires a workflow and a fresh full receipt.\nLocal node_modules and virtualenv contents are verification inputs.";
pub(super) const BUILD_HELP: &str = "\nCargo steps get one compiler per 12 GB of free memory. For a faster first build,\nset CARGO_BUILD_JOBS=<n>, or build.jobs in the repository's .cargo/config.toml.\n\nBuild worker (opt-in): DMB_CI_BUILD_WORKER=<absolute sccache executable>.\n  --build-worktree PATH  Run one additional registered Git worktree using the\n                        same scoped compiler server; requires identical toolchain.\nCompiler artifacts are shared only through the Git common directory. Cargo\ntargets are isolated per worktree. The server stops when CI exits (120s idle\nfallback); no global configuration is changed. With --json, each worktree\nemits a separate JSON line. Full CI still executes every job.\n";
#[derive(Clone)]
pub(super) struct Options {
    pub root: PathBuf,
    pub action: String,
    pub cached: bool,
    pub full: bool,
    pub rerun: bool,
    pub json: bool,
    pub jobs: HashSet<String>,
    pub parallelism: usize,
    pub memory_mb: Option<u64>,
    pub job_memory_mb: u64,
    pub build_worktree: Option<PathBuf>,
}

impl Options {
    pub fn parse(args: &[String]) -> Result<Option<Self>, String> {
        let mut out = Self { root: ".".into(), action: "run".into(), cached: false, full: false, rerun: false,
            json: false, jobs: HashSet::new(), parallelism: usize::MAX,
            memory_mb: None, job_memory_mb: 512, build_worktree: None };
        let mut seen = HashSet::new();
        let mut args = args.iter();
        while let Some(arg) = args.next() {
            let arg = arg.as_str();
            if matches!(arg, "--help" | "-h") { return Ok(None); }
            let key = if matches!(arg, "run" | "validate" | "plan") { "action" } else { arg };
            if !seen.insert(key.to_owned()) { return Err(format!("duplicate option: {arg}")); }
            out.apply_argument(arg, &mut args)?;
        }
        out.validate()?;
        Ok(Some(out))
    }

    fn apply_argument(&mut self, arg: &str, args: &mut std::slice::Iter<'_, String>) -> Result<(), String> {
        match arg {
            "run" | "validate" | "plan" => self.action = arg.into(),
            "--cached" => self.cached = true,
            "--full" => self.full = true,
            "--rerun" => self.rerun = true,
            "--json" => self.json = true,
            "--root" => self.root = required_value(arg, args)?.into(),
            "--build-worktree" => self.build_worktree = Some(required_value(arg, args)?.into()),
            "--jobs" => self.jobs = job_ids(required_value(arg, args)?)?,
            "--parallelism" => self.parallelism = usize::try_from(positive_value(arg, args)?)
                .map_err(|_| "--parallelism is too large")?,
            "--memory-mb" => self.memory_mb = Some(positive_value(arg, args)?),
            "--job-memory-mb" => self.job_memory_mb = positive_value(arg, args)?,
            _ => return Err(format!("unknown CI argument: {arg}")),
        }
        Ok(())
    }

    fn validate(&self) -> Result<(), String> {
        if self.build_worktree.is_some() && self.action != "run" {
            return Err("--build-worktree applies only to run".into());
        }
        if self.rerun && !self.full {
            return Err("--rerun applies only with --full".into());
        }
        if self.full && (self.cached || !self.jobs.is_empty()) {
            return Err("--full cannot be combined with --cached or --jobs".into());
        }
        if self.action != "run" && (self.cached || self.full) {
            return Err("--cached and --full apply only to run".into());
        }
        Ok(())
    }
}

fn required_value<'a>(arg: &str, args: &mut std::slice::Iter<'a, String>) -> Result<&'a str, String> {
    args.next().map(String::as_str).filter(|value| !value.is_empty() && !value.starts_with('-'))
        .ok_or_else(|| format!("{arg} requires a value"))
}

fn positive_value(arg: &str, args: &mut std::slice::Iter<'_, String>) -> Result<u64, String> {
    required_value(arg, args)?.parse::<u64>().ok().filter(|value| *value > 0)
        .ok_or_else(|| format!("{arg} requires a positive integer"))
}

fn job_ids(value: &str) -> Result<HashSet<String>, String> {
    value.split(',').map(str::trim).map(|job| {
        if job.is_empty() { Err("--jobs contains an empty job ID".into()) }
        else { Ok(job.to_owned()) }
    }).collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn efficiency_build_worktree_arguments_fail_closed() {
        for args in [
            vec!["--build-worktree"],
            vec!["--build-worktree", "--json"],
            vec!["validate", "--build-worktree", "other"],
            vec!["plan", "--build-worktree", "other"],
            vec!["--build-worktree", "one", "--build-worktree", "two"],
            vec!["--build-workers", "other"],
        ] {
            let args = args.into_iter().map(str::to_owned).collect::<Vec<_>>();
            assert!(Options::parse(&args).is_err());
        }
        let args = ["run", "--root", "one", "--build-worktree", "two", "--full"]
            .into_iter().map(str::to_owned).collect::<Vec<_>>();
        let options = Options::parse(&args).unwrap().unwrap();
        assert_eq!(options.build_worktree.as_deref(), Some(std::path::Path::new("two")));
        assert!(options.full);
    }
}
