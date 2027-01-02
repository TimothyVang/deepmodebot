package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type EvalOptions struct {
	Task    string
	RunID   *string
	MaxCost float64
	MaxTime string
	Models  []string
	Preview bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *EvalOptions) SetDefaults() {
	v.Task = "billsplit"
	v.MaxCost = 3.0
	v.MaxTime = "45m"
}

func evalPrefix(opts EvalOptions) string {
	if opts.RunID != nil {
		return opts.Task + "-" + *opts.RunID
	}
	return opts.Task
}

func evalSetOption(opts *EvalOptions, flag, value string, judge bool) error {
	if flag == "--task" {
		opts.Task = value
	} else if flag == "--run-id" {
		opts.RunID = new(value)
	} else if flag == "--max-time" && !(value == "") && !strings.HasPrefix(value, "-") {
		opts.MaxTime = value
	} else if flag == "--max-cost" {
		cost, _ := rt.ParseFloat(value)
		if !rt.IsFinite(cost) || cost <= 0.0 {
			return UsageError{Message: "--max-cost must be a positive finite number"}
		}
		opts.MaxCost = cost
	} else if flag == "--judge-model" && judge {
		opts.Models = append(opts.Models, value)
	} else if flag == "--model" && !judge {
		opts.Models = []string{value}
	} else {
		return UsageError{Message: "unexpected option: " + flag}
	}
	return nil
}

func evalOptions(args []string, judge bool) (EvalOptions, error) {
	opts := EvalOptions{Task: "billsplit", MaxCost: 3.0, MaxTime: "45m"}
	i := 0
	for i < len(args) {
		flag := args[i]
		i++
		if judge && flag == "--dry-run" {
			opts.Preview = true
			continue
		}
		value := ""
		pos, ok := rt.Find(flag, "=")
		if !ok {
			pos = len(flag)
		}
		if pos < len(flag) {
			value = flag[pos+1:]
			flag = flag[:pos]
		} else {
			if i >= len(args) || strings.HasPrefix(args[i], "--") {
				return EvalOptions{}, UsageError{Message: "missing value for " + flag}
			}
			value = args[i]
			i++
		}
		if err := evalSetOption(&opts, flag, value, judge); err != nil {
			return EvalOptions{}, err
		}
	}
	if !outcomeSlug(opts.Task) || !outcomeSlug(rt.Or(opts.RunID, "default")) {
		return EvalOptions{}, UsageError{Message: "task and run-id must be lowercase project slugs"}
	}
	if judge && !opts.Preview && (len(opts.Models) != 2 || opts.Models[0] == opts.Models[1]) {
		return EvalOptions{}, UsageError{Message: "choose two distinct --judge-model IDs; no default model or billing route is assumed"}
	}
	if !judge && len(opts.Models) == 0 {
		return EvalOptions{}, UsageError{Message: "--model is required"}
	}
	return opts, nil
}

type EvalRuntime struct {
	Executable  string
	Env         rt.Map[string, string]
	Credentials rt.Map[string, []string]
}

type EvalPaths struct {
	Name      string
	Directory string
	Workspace string
}

type EvalAttempt struct {
	Name      string
	Directory string
	Workspace string
	Argv      []string
}

func evalModelID(model string) bool {
	split, ok := rt.Find(model, "/")
	if !ok {
		return false
	}
	if split == 0 || split+1 == len(model) || strings.HasPrefix(model, "-") {
		return false
	}
	for c := range rt.Chars(model) {
		if rt.IsSpace(c) || c < 32 || c >= 127 && c <= 159 {
			return false
		}
	}
	return true
}

func evalRuntime(h *Host, models, workspaces []string) (EvalRuntime, error) {
	dir := nativeJoin(homeDir(h), ".omp/agent")
	for _, name := range []string{"OMP_AGENT_DIR", "PI_CODING_AGENT_DIR"} {
		value := rt.Or(h.Env.Var(name), "")
		if !(value == "") {
			dir = value
			break
		}
	}
	dir = wsReal(h, dir)
	var credentials rt.Map[string, []string]
	for _, model := range models {
		if !evalModelID(model) {
			return EvalRuntime{}, UsageError{Message: "model must be an explicit PROVIDER/MODEL identity"}
		}
		v, err := prVerifyOauthStore(h, dir, model, workspaces)
		if err != nil {
			return EvalRuntime{}, err
		}
		credentials.Insert(model, v)
	}
	found := doctorTool(h, "omp")
	if found == nil {
		return EvalRuntime{}, UsageError{Message: "omp is not on PATH"}
	}
	executable := *found
	lower := rt.AsciiLower(executable)
	if sys.Target() == sys.Windows && (strings.HasSuffix(lower, ".cmd") || strings.HasSuffix(lower, ".bat")) {
		return EvalRuntime{}, UsageError{Message: "omp must resolve to an executable, not a Windows batch wrapper"}
	}
	env := prScrubbedEnv(h, false)
	env.Insert("OMP_AGENT_DIR", dir)
	return EvalRuntime{Executable: executable, Env: env, Credentials: credentials}, nil
}

func evalVersion(h *Host, runtimeValue EvalRuntime, root string) (string, error) {
	cmd := sys.NewCommand(runtimeValue.Executable)
	cmd.Cwd = root
	cmd.Args = []string{"--version"}
	var env []string
	for _, key := range runtimeValue.Env.Keys() {
		value, ok := runtimeValue.Env.Get(key)
		if !ok {
			continue
		}
		env = append(env, key+"="+value)
	}
	cmd.Env = new(env)
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: "omp --version: " + gateMapError(failure.Kind)}
	}
	out, _, err := boardPipes(h, child, h.Clock.Now()+10000000000, false)
	if err != nil {
		failure := err.(sys.IoError)
		child.Abort()
		if failure.Kind == sys.TimedOut {
			return "", UsageError{Message: "omp --version timed out"}
		}
		return "", UsageError{Message: "omp --version: " + gateMapError(failure.Kind)}
	}
	status, err := child.CloseExit()
	if err != nil {
		return "", UsageError{Message: "omp --version failed"}
	}
	if status.Exited() {
		if status.Number == 0 {
			return rt.Trim(out), nil
		}
		return "", UsageError{Message: "omp --version exited exit code: " + strconv.Itoa(int(status.Number))}
	}
	return "", UsageError{Message: "omp --version terminated"}
}

func evalAttempt(h *Host, runtimeValue EvalRuntime, opts EvalOptions, paths EvalPaths, model string, skills []string, prompt string, separate bool) (EvalAttempt, error) {
	sessions, err := workflowInside(h, paths.Directory, "sessions")
	if err != nil {
		return EvalAttempt{}, err
	}
	config, err := workflowInside(h, paths.Directory, "runtime.yml")
	if err != nil {
		return EvalAttempt{}, err
	}
	argv := []string{runtimeValue.Executable, "-p", "--no-title", "--mode", "json", "--max-cost", pythonJSONFloat(opts.MaxCost), "--max-time", opts.MaxTime, "--session-dir", sessions, "--no-rules", "--no-context-files", "--no-extensions", "--no-prewalk", "--wait-async", "--config", config}
	if separate || len(skills) == 0 {
		argv = append(argv, "--no-skills")
		for _, path := range skills {
			argv = append(argv, "--skill="+path)
		}
	} else {
		argv = append(argv, "--skills")
		argv = append(argv, strings.Join(skills, ","))
	}
	argv = append(argv, "--model")
	argv = append(argv, model)
	argv = append(argv, prompt)
	return EvalAttempt{Name: paths.Name, Directory: paths.Directory, Workspace: paths.Workspace, Argv: argv}, nil
}

func evalCommand(h *Host, root, sub string, args []string) (int32, string, string) {
	judge := sub == "outcome-judge"
	if ciIn(args, "--help") || ciIn(args, "-h") {
		var selection string
		if judge {
			selection = "[--judge-model MODEL --judge-model MODEL | --dry-run]"
		} else {
			selection = "--model MODEL"
		}
		return 0, "Usage: dmb verify-control " + sub + " [--root DIR] [--task TASK] [--run-id ID] " + selection + " [--max-cost USD] [--max-time DURATION]\n", ""
	}
	output := ""
	result := rt.TryUnit(func() error {
		if judge && ciIn(args, "--reparse") {
			v, err := outcomeJudgeReparse(h, root, args)
			if err != nil {
				return err
			}
			output += v
		} else {
			opts, err := evalOptions(args, judge)
			if err != nil {
				return err
			}
			if judge {
				if err := evalJudges(h, root, opts, &output); err != nil {
					return err
				}
			} else if err := evalCandidates(h, root, opts, &output); err != nil {
				return err
			}
		}
		return nil
	}())
	if result.Err != nil {
		errValue := result.Err.(UsageError)
		return 2, output, "error: " + errValue.Message + "\n"
	}
	return 0, output, ""
}
