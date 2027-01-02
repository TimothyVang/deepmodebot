package dmb

import (
	"math"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const ciHelp string = `Usage: dmb gate ci [run|validate|plan] [OPTIONS]

  --root PATH          Repository containing .deepmodebot/ci.yml
  --jobs ID[,ID...]     Select jobs and their transitive prerequisites
  --cached             Reuse successful input snapshots, sharing identical test runs
                       across registered worktrees at the same commit
  --full               Run every job without reading or writing the cache; a passing
                       full run for the same file contents is reused instead
  --rerun              With --full, run again even when a matching receipt exists
  --allow-workflow-change  Approve .deepmodebot/ci.yml for direct local dmb gate slop
                          steps in this run only; not for --full or --build-worktree
  --parallelism N      Maximum concurrent jobs (also capped by available CPUs)
  --memory-mb N        Maximum aggregate job memory budget in MiB
  --job-memory-mb N    Reserved memory per job, default 512 MiB
  --json               Emit a JSON result
  -h, --help           Print this help

Dispatch is dependency-ready, CPU/memory bounded and throughput-adaptive.
Cache snapshots include undeclared repository files, workflow, environment and
resolved executable bytes. Missing inputs, unreadable files, symlinks or unknown
commands disable reuse. --full cannot be combined with --cached or --jobs.
A successful unchanged --full writes .scratch/dmb-ci-full.json. Merge requires a workflow and a fresh full receipt.
Local node_modules and virtualenv contents are verification inputs.
Cargo steps get one compiler per 12 GB of free memory. For a faster first build,
set CARGO_BUILD_JOBS=<n>, or build.jobs in the repository's .cargo/config.toml.

Build worker (opt-in): DMB_CI_BUILD_WORKER=<absolute sccache executable>.
  --build-worktree PATH  Run one additional registered Git worktree using the
                        same scoped compiler server; requires identical toolchain.
Compiler artifacts are shared only through the Git common directory. Cargo
targets are isolated per worktree. The server stops when CI exits (120s idle
fallback); no global configuration is changed. With --json, each worktree
emits a separate JSON line. Full CI still executes every job.
`

func ciRequired(arg string, args []string, i int) (string, error) {
	if i >= len(args) || args[i] == "" || strings.HasPrefix(args[i], "-") {
		return "", UsageError{Message: arg + " requires a value"}
	}
	return args[i], nil
}

func ciPositive(arg, raw string) (int, error) {
	var value string
	if strings.HasPrefix(raw, "+") {
		value = raw[1:len(raw)]
	} else {
		value = raw
	}
	n, _ := rt.ParseCount(value)
	if n == 0 || rt.Trim(value) != value || strings.HasPrefix(value, "+") {
		return 0, UsageError{Message: arg + " requires a positive integer"}
	}
	return n, nil
}

func ciRunScope(opts CiOptions) error {
	if opts.AllowWorkflowChange && (opts.Action != "run" || opts.Full || opts.BuildWorktree != nil) {
		return UsageError{Message: "--allow-workflow-change requires a local run without --full or --build-worktree"}
	}
	if opts.BuildWorktree != nil && opts.Action != "run" {
		return UsageError{Message: "--build-worktree applies only to run"}
	}
	return nil
}

func ciOptionCheck(opts CiOptions) error {
	if err := ciRunScope(opts); err != nil {
		return err
	}
	if opts.Rerun && !opts.Full {
		return UsageError{Message: "--rerun applies only with --full"}
	}
	if opts.Full && (opts.Cached || opts.Jobs.Len() != 0) {
		return UsageError{Message: "--full cannot be combined with --cached or --jobs"}
	}
	if opts.Action != "run" && (opts.Cached || opts.Full) {
		return UsageError{Message: "--cached and --full apply only to run"}
	}
	return nil
}

func ciValueOption(arg, value string, opts *CiOptions) error {
	switch arg {
	case "--root":
		opts.Root = value
	case "--build-worktree":
		opts.BuildWorktree = new(value)
	case "--jobs":
		for _, item := range rt.Split(value, ",") {
			id := rt.Trim(item)
			if id == "" {
				return UsageError{Message: "--jobs contains an empty job ID"}
			}
			opts.Jobs.Insert(id)
		}
	case "--parallelism":
		v, err := ciPositive(arg, value)
		if err != nil {
			return err
		}
		opts.Parallelism = v
	case "--memory-mb":
		v2, err := ciPositive(arg, value)
		if err != nil {
			return err
		}
		opts.MemoryMb = new(v2)
	default:
		v3, err := ciPositive(arg, value)
		if err != nil {
			return err
		}
		opts.JobMemoryMb = v3
	}
	return nil
}

func ciOptions(args []string) (*CiOptions, error) {
	opts := CiOptions{Jobs: rt.Set[string]{}, Root: ".", Action: "run", Parallelism: math.MaxInt, JobMemoryMb: 512}
	var seen rt.Set[string]
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		if arg == "-h" || arg == "--help" {
			return nil, nil
		}
		action := arg == "run" || arg == "validate" || arg == "plan"
		var key string
		if action {
			key = "action"
		} else {
			key = arg
		}
		if !seen.Insert(key) {
			return nil, UsageError{Message: "duplicate option: " + arg}
		}
		switch arg {
		case "run", "validate", "plan":
			opts.Action = arg
		case "--cached":
			opts.Cached = true
		case "--allow-workflow-change":
			opts.AllowWorkflowChange = true
		case "--full":
			opts.Full = true
		case "--rerun":
			opts.Rerun = true
		case "--json":
			opts.JSON = true
		case "--root", "--build-worktree", "--jobs", "--parallelism", "--memory-mb", "--job-memory-mb":
			value, err := ciRequired(arg, args, i)
			if err != nil {
				return nil, err
			}
			i++
			if err := ciValueOption(arg, value, &opts); err != nil {
				return nil, err
			}
		default:
			return nil, UsageError{Message: "unknown CI argument: " + arg}
		}
	}
	if err := ciOptionCheck(opts); err != nil {
		return nil, err
	}
	return new(opts), nil
}
