package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const projectSetupUsage string = "usage: dmb init [--root <dir>] [--check] [--dependabot] [--install-hooks] [--verify-bootstrap-tests] [--json] [--help]"

type ProjectOptions struct {
	Root       string
	Check      bool
	Dependabot bool
	Hooks      bool
	Verify     bool
	JSON       bool
	Help       bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ProjectOptions) SetDefaults() {
	v.Root = "."
}

func projectInitArgs(args []string) []string {
	var root *string
	var pass []string
	i := 0
	for i < len(args) {
		token := args[i]
		i++
		if token == "--root" {
			if i < len(args) {
				root = new(args[i])
				i++
			}
		} else if strings.HasPrefix(token, "--root=") {
			root = new(token[7:len(token)])
		} else if !strings.HasPrefix(token, "-") && root == nil {
			root = new(token)
		} else {
			pass = append(pass, token)
		}
	}
	result := []string{"--root", rt.Or(root, ".")}
	for _, option := range pass {
		result = append(result, option)
	}
	return result
}

func projectOptions(args []string) (ProjectOptions, error) {
	options := ProjectOptions{Root: "."}
	i := 0
	for i < len(args) {
		token := args[i]
		i++
		switch token {
		case "help", "-h", "--help":
			options.Help = true
		case "--root":
			if i == len(args) {
				return ProjectOptions{}, UsageError{Message: "--root requires a directory path"}
			}
			options.Root = args[i]
			i++
		case "--check":
			options.Check = true
		case "--dependabot":
			options.Dependabot = true
		case "--install-hooks":
			options.Hooks = true
		case "--verify-bootstrap-tests":
			options.Verify = true
		case "--json":
			options.JSON = true
		default:
			if !strings.HasPrefix(token, "--root=") {
				return ProjectOptions{}, UsageError{Message: "unrecognized argument " + jsonx.Encode(token)}
			}
			options.Root = token[7:len(token)]
			if rt.Trim(options.Root) == "" {
				return ProjectOptions{}, UsageError{Message: "--root= requires a non-empty path"}
			}
		}
	}
	return options, nil
}

func projectMemory(h *Host, root string) (string, error) {
	v, err := memoryPath(h, root)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return "", DbError{Message: gateMapError(failure.Kind)}
		default:
			return "", err
		}
	}
	return v, nil
}

func projectNote(h *Host, root string) error {
	var opts rt.Map[string, string]
	opts.Insert("--key", "project:ci-gate")
	opts.Insert("--kind", "convention")
	opts.Insert("--content", "Enforce local CI (.deepmodebot/ci.yml) via dmb ci run --cached and keep all scratch/temp inside .scratch/.")
	opts.Insert("--priority", "0")
	opts.Insert("--tags", "ci,setup,policy")
	opts.Insert("--source", ".deepmodebot/ci.yml")
	if _, err := putNote(h, root, opts, float64(h.Clock.Wall().Ns)/1000000000.0); err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return DbError{Message: gateMapError(failure.Kind)}
		case RejectedNote:
			return DbError{Message: "memory note rejected: transmissible-hack content (" + strings.Join(failure.Categories, ", ") + ")"}
		default:
			return err
		}
	}
	return nil
}

func projectCheck(h *Host, root string, report RepoAudit) ([]string, error) {
	var missing []string
	for _, rel := range []string{".deepmodebot/ci.yml", ".deepmodebot/policy.xml"} {
		if !fileExists(h, nativeJoin(root, rel)) {
			missing = append(missing, rel)
		}
	}
	v, err := projectMemory(h, root)
	if err != nil {
		return nil, err
	}
	if !fileExists(h, v) {
		missing = append(missing, ".scratch/deepmode-memory.db")
	}
	if !fileExists(h, nativeJoin(root, ".deepmodebot/sim.json")) {
		missing = append(missing, ".deepmodebot/sim.json")
	}
	v2, err := setupPlanned(h, root, report)
	if err != nil {
		return nil, err
	}
	for _, item := range v2 {
		if item.Current != item.Wanted {
			missing = append(missing, item.Name)
		}
	}
	return missing, nil
}

func projectDirectory(h *Host, root, rel string) error {
	path := nativeJoin(root, rel)
	if cqSymlink(h, path) {
		return DbError{Message: "refusing symlinked directory: " + path}
	}
	if err := h.Fs.MakeDirAll(path); err != nil {
		failure := err.(sys.IoError)
		return DbError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func projectMissing(h *Host, root, rel string) (bool, error) {
	path := nativeJoin(root, rel)
	if cqSymlink(h, path) {
		return false, DbError{Message: "refusing symlinked file: " + path}
	}
	return !fileExists(h, path), nil
}

type ProjectResult struct {
	Actions []string `json:"actions"`
	DB      string   `json:"db,required"`
	OK      bool     `json:"ok"`
	Root    string   `json:"root,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ProjectResult) SetDefaults() {
	v.OK = true
}

type ProjectCheck struct {
	Initialized bool     `json:"initialized,required"`
	Missing     []string `json:"missing,required"`
	Root        string   `json:"root,required"`
}

func projectBootstrap(h *Host, root string, report RepoAudit, options ProjectOptions) (ProjectResult, error) {
	if err := projectDirectory(h, root, ".deepmodebot"); err != nil {
		return ProjectResult{}, err
	}
	var actions []string
	approval := rulesEnabled(h, root)
	repo, err := rt.FileNameIn(rt.HostFlavor(), root)
	if err != nil {
		repo = "repo"
	}
	v, err := projectMissing(h, root, ".deepmodebot/ci.yml")
	if err != nil {
		return ProjectResult{}, err
	}
	if v {
		if err := setupWrite(h, nativeJoin(root, ".deepmodebot/ci.yml"), setupCi(repo, report, setupFrontend(h, root))); err != nil {
			return ProjectResult{}, err
		}
		actions = append(actions, "created .deepmodebot/ci.yml")
	}
	v2, err := projectMissing(h, root, ".deepmodebot/policy.xml")
	if err != nil {
		return ProjectResult{}, err
	}
	if v2 {
		note, err := setupRuleWrite(h, root, approval, ".deepmodebot/policy.xml", setupPolicy(repo))
		if err != nil {
			return ProjectResult{}, err
		}
		var v3 string
		if note == "" {
			v3 = "created .deepmodebot/policy.xml"
		} else {
			v3 = note
		}
		actions = append(actions, v3)
	}
	v4, err := setupSim(h, root)
	if err != nil {
		return ProjectResult{}, err
	}
	if v4 {
		actions = append(actions, "created .deepmodebot/sim.json")
	}
	db, err := projectMemory(h, root)
	if err != nil {
		return ProjectResult{}, err
	}
	newDB := !fileExists(h, db)
	if err := projectNote(h, root); err != nil {
		return ProjectResult{}, err
	}
	if newDB {
		actions = append(actions, "initialized .scratch/deepmode-memory.db")
	}
	if options.Dependabot {
		if err := projectDirectory(h, root, ".github"); err != nil {
			return ProjectResult{}, err
		}
		v5, err := projectMissing(h, root, ".github/dependabot.yml")
		if err != nil {
			return ProjectResult{}, err
		}
		if v5 {
			if err := setupWrite(h, nativeJoin(root, ".github/dependabot.yml"), setupDependabot(h, root)); err != nil {
				return ProjectResult{}, err
			}
			actions = append(actions, "created .github/dependabot.yml")
		}
	}
	if options.Hooks {
		v6, err := setupInstallHooks(h, root)
		if err != nil {
			return ProjectResult{}, err
		}
		if v6 != nil {
			actions = append(actions, *v6)
		}
	}
	v7, err := setupPlanned(h, root, report)
	if err != nil {
		return ProjectResult{}, err
	}
	for _, item := range v7 {
		if item.Wanted == item.Current {
			continue
		}
		note2, err := setupRuleWrite(h, root, approval, item.Name, item.Wanted)
		if err != nil {
			return ProjectResult{}, err
		}
		var verb string
		if item.Current == "" {
			verb = "created"
		} else {
			verb = "updated"
		}
		var v8 string
		if note2 == "" {
			v8 = verb + " " + item.Name
		} else {
			v8 = note2
		}
		actions = append(actions, v8)
	}
	return ProjectResult{Root: root, Actions: actions, DB: db, OK: true}, nil
}

func projectRun(h *Host, options ProjectOptions) (string, byte, error) {
	root := rulesRoot(h, options.Root)
	report := setupAudit(h, root)
	if options.Check {
		missing, err := projectCheck(h, root, report)
		if err != nil {
			return "", 0, err
		}
		initialized := len(missing) == 0
		var code byte
		if initialized {
			code = 0
		} else {
			code = 1
		}
		if options.JSON {
			return prettyJSON(jsonx.Encode(ProjectCheck{Initialized: initialized, Missing: missing, Root: root})), code, nil
		}
		if initialized {
			return "ok", code, nil
		}
		return "missing: " + strings.Join(missing, ", "), code, nil
	}
	result, err := projectBootstrap(h, root, report, options)
	if err != nil {
		return "", 0, err
	}
	if options.JSON {
		return prettyJSON(jsonx.Encode(result)), 0, nil
	}
	var summary string
	if len(result.Actions) == 0 {
		summary = "already up to date"
	} else {
		summary = strings.Join(result.Actions, ", ")
	}
	return "deepmodebot init (" + root + "): " + summary, 0, nil
}

func projectSetupCLI(h *Host, args []string, init bool) (byte, error) {
	if init {
		ok2 := slices.Contains(args, "-h") || slices.Contains(args, "--help")
		if !ok2 {
			v, _ := rt.At(args, 0)
			ok2 = v == "help"
		}
		if ok2 {
			if err := h.Stdio.Write([]byte("Usage: dmb init [DIR] [--root DIR|--root=DIR] [--check] [--force] [--json]\n\nBootstrap a project with .deepmodebot/ci.yml, policy.xml, memory DB, AGENTS.md, and CLAUDE.md.\n")); err != nil {
				return 0, err
			}
			return 0, nil
		}
	}
	var v2 []string
	if init {
		v2 = projectInitArgs(args)
	} else {
		v2 = slices.Clone(args)
	}
	options, err := projectOptions(v2)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("setup: " + failure.Message + "\n" + projectSetupUsage)
		return 2, nil
	}
	if options.Help {
		if err := h.Stdio.Write([]byte(projectSetupUsage + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if options.Verify {
		v3, err := realPath(h, options.Root)
		if err != nil {
			v3 = options.Root
		}
		return setupVerifyTests(h, v3), nil
	}
	output, code, err := projectRun(h, options)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("setup: " + failure.Message)
		return 1, nil
	}
	if err := h.Stdio.Write([]byte(output + "\n")); err != nil {
		return 0, err
	}
	if init && !options.Check && code == 0 {
		actions, err := structureSeedRequired(h, options.Root)
		if err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln("folder structure: " + failure.Message)
			return 1, nil
		}
		if !(len(actions) == 0) {
			h.Stdio.Eprintln("folder structure: " + strings.Join(actions, ", ") + ". Replace each {one job} in AGENTS.md; `dmb gate structure` shows what is left.")
		}
	}
	return code, nil
}
