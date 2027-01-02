package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type GhbRole struct {
	Agent string  `json:"agent,required"`
	Model *string `json:"model"`
}

type GhbReviewerConfig struct {
	Author          GhbRole   `json:"author,required"`
	Reviewer        GhbRole   `json:"reviewer,required"`
	Verifiers       []GhbRole `json:"verifiers,required"`
	AutonomousMerge bool      `json:"autonomousMerge,required"`
	MaxRounds       int       `json:"maxRounds,required"`
	Interval        int       `json:"interval,required"`
	Mention         string    `json:"mention,required"`
	ParallelRepos   int       `json:"parallelRepos,required"`
	AutoUpdate      bool      `json:"autoUpdate,required"`
	UpdateMinutes   int       `json:"updateMinutes,required"`
	LocalCopyPaths  []string  `json:"localCopyPaths,required"`
}

func ghbRoleModel(role GhbRole) (string, error) {
	if role.Agent != "omp" {
		return "", UsageError{Message: "sealed reviewer supports only omp; configured agent cannot enforce the OAuth/no-tools policy"}
	}
	model := rt.Or(role.Model, "")
	if model == "" {
		return "", UsageError{Message: "every reviewer and verifier requires an explicit PROVIDER/MODEL"}
	}
	return model, nil
}

func ghbPreflightReviewers(h *Host, path string) (jsonx.Value, error) {
	text, err := h.Fs.ReadText(path)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "cannot read bot.json; configure reviewer roles first"}
	}
	config, err := jsonx.Decode[GhbReviewerConfig](text)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "bot.json has invalid configuration"}
	}
	var reviewers rt.Map[string, jsonx.Value]
	roles := []GhbRole{config.Reviewer}
	for _, verifier := range config.Verifiers {
		roles = append(roles, verifier)
	}
	for _, role := range roles {
		model, err := ghbRoleModel(role)
		if err != nil {
			return jsonx.Value{}, err
		}
		if !reviewers.Has(model) {
			v, err := ghbPreflightModel(h, model)
			if err != nil {
				return jsonx.Value{}, err
			}
			reviewers.Insert(model, v)
		}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "ok", B: jsonx.Bool(true)}, rt.Tuple2[string, jsonx.Value]{A: "dispatch", B: jsonx.Bool(false)}, rt.Tuple2[string, jsonx.Value]{A: "reviewers", B: rulesObj(reviewers)}}), nil
}

func ghbCheckModel(model string) error {
	slash, ok := rt.Find(model, "/")
	if !ok {
		return UsageError{Message: "--model must be PROVIDER/MODEL"}
	}
	var invalid bool
	found := false
	for ch := range rt.Chars(model) {
		if rt.IsSpace(ch) || ch < 32 || ch >= 127 && ch <= 159 {
			invalid = true
			found = true
			break
		}
	}
	if !found {
		invalid = false
	}
	if invalid || slash == 0 || slash+1 == len(model) {
		return UsageError{Message: "--model must be a non-empty exact PROVIDER/MODEL identity"}
	}
	return nil
}

func ghbCatalogContains(text, model string) bool {
	slash, ok := rt.Find(model, "/")
	if !ok {
		return false
	}
	for _, line := range rt.Lines(text) {
		fields := rt.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if fields[0] == model || len(fields) > 1 && fields[0] == model[:slash] && fields[1] == model[slash+1:] {
			return true
		}
	}
	return false
}

func ghbCheckHelp(help string) error {
	fields := rt.Fields(rt.Replace(rt.Replace(rt.Replace(rt.Replace(help, ",", " "), "=", " "), "[", " "), "]", " "))
	required := slices.Clone(rvSealed)
	for _, flag := range []string{"--no-session", "--no-title", "--mode", "--model", "--config", "--system-prompt", "--max-cost", "--list-models"} {
		required = append(required, flag)
	}
	for _, flag2 := range required {
		if !slices.Contains(fields, flag2) {
			return UsageError{Message: "reviewer runtime lacks required capability " + flag2 + "; upgrade omp"}
		}
	}
	return nil
}

func ghbReviewWorkspace(h *Host, cwd string) (string, error) {
	problem := UsageError{Message: "cannot create private review workspace; check directory permissions"}
	parent, err := workflowInside(h, cwd, ".scratch/tmp")
	if err != nil {
		return "", problem
	}
	if err := h.Fs.MakeDirAll(parent); err != nil {
		return "", problem
	}
	stamp := h.Clock.Now()
	for n := range 128 {
		folder := nativeJoin(parent, "review-"+strconv.Itoa(int(sys.PID()))+"-"+strconv.Itoa(stamp+n))
		if err := h.Fs.CreateDirMode(folder, 448); err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.Exists {
				continue
			}
			return "", problem
		}
		return folder, nil
	}
	return "", problem
}

type GhbPrepared struct {
	Executable  string
	Digest      string
	Workspace   string
	Env         rt.Map[string, string]
	Credentials []string
	Receipt     jsonx.Value
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *GhbPrepared) SetDefaults() {
	v.Receipt = jsonx.Value{}
}

func ghbBounded(h *Host, runtimeValue GhbPrepared, args []string, timeout int) (string, error) {
	cmd := sys.NewCommand(runtimeValue.Executable)
	cmd.Args = slices.Clone(args)
	cmd.Cwd = runtimeValue.Workspace
	var entries []string
	for _, key := range slices.Clone(runtimeValue.Env.Keys()) {
		v, _ := runtimeValue.Env.Get(key)
		entries = append(entries, key+"="+v)
	}
	cmd.Env = new(entries)
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Capture, Stderr: sys.Discard, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return "", UsageError{Message: "cannot launch reviewer executable; check executable permissions and runtime installation"}
	}
	bytesValue, err := boundedStdout(h, child, rvStreamLimit, h.Clock.Now()+timeout*1000000000, "omp")
	if err != nil {
		failure := err.(UsageError)
		child.Abort()
		if strings.Contains(failure.Message, "deadline") || strings.Contains(failure.Message, "limit") {
			return "", UsageError{Message: "reviewer timed out or exceeded 8 MiB output limit; process tree terminated"}
		}
		return "", UsageError{Message: "cannot observe reviewer process"}
	}
	status, err := child.CloseExit()
	if err != nil {
		return "", UsageError{Message: "cannot observe reviewer process"}
	}
	var code int32
	if status.Exited() {
		code = int32(status.Number)
	} else {
		code = -1
	}
	if code != 0 {
		return "", UsageError{Message: "reviewer command failed (exit " + strconv.Itoa(int(code)) + "); inspect local runtime/auth configuration"}
	}
	v, err := rt.Text(bytesValue)
	if err != nil {
		return "", UsageError{Message: "reviewer output is not UTF-8"}
	}
	return v, nil
}

func ghbPrepareReviewer(h *Host, model string, dir, executable string, expected *string) (_ GhbPrepared, err error) {
	if err := ghbCheckModel(model); err != nil {
		return GhbPrepared{}, err
	}
	cwd, err := realPath(h, ".")
	if err != nil {
		return GhbPrepared{}, UsageError{Message: "cannot resolve working directory"}
	}
	credentials, err := prVerifyOauthStore(h, dir, model, []string{cwd})
	if err != nil {
		return GhbPrepared{}, err
	}
	unavailable := UsageError{Message: "reviewer executable unavailable; pass --executable ABSOLUTE_PATH"}
	var path string
	if rt.IsAbsolute(executable) {
		path = executable
	} else {
		found := doctorTool(h, executable)
		if found == nil {
			return GhbPrepared{}, unavailable
		}
		path = *found
	}
	v, err := h.Fs.Resolve(path)
	if err != nil {
		return GhbPrepared{}, unavailable
	}
	exe := stripWinNamespace(v)
	lower := rt.AsciiLower(exe)
	if sys.Target() == sys.Windows && (strings.HasSuffix(lower, ".cmd") || strings.HasSuffix(lower, ".bat")) {
		return GhbPrepared{}, UsageError{Message: "batch wrappers cannot establish exact executable identity; select the native omp executable"}
	}
	digest, err := wfFileHash(h, exe)
	if err != nil {
		return GhbPrepared{}, UsageError{Message: "cannot hash reviewer executable"}
	}
	if expected != nil && *expected != digest {
		return GhbPrepared{}, UsageError{Message: "reviewer executable SHA-256 does not match --expected-sha256"}
	}
	workspace, err := ghbReviewWorkspace(h, cwd)
	if err != nil {
		return GhbPrepared{}, err
	}
	defer func() {
		if err != nil {
			f2pCleanup(h, workspace)
		}
	}()
	policy := nativeJoin(workspace, "no-discovery.yml")
	if err := workflowWriteNew(h, policy, []byte(rvOverlay())); err != nil {
		return GhbPrepared{}, UsageError{Message: "cannot write reviewer policy"}
	}
	env := prScrubbedEnv(h, false)
	home, err := h.Fs.Resolve(dir)
	if err != nil {
		return GhbPrepared{}, UsageError{Message: "cannot resolve agent directory"}
	}
	env.Insert("OMP_AGENT_DIR", home)
	for _, key := range []string{"TMP", "TEMP", "TMPDIR"} {
		env.Insert(key, workspace)
	}
	runtimeValue := GhbPrepared{Executable: exe, Digest: digest, Workspace: workspace, Env: env, Credentials: credentials, Receipt: jsonx.Value{}}
	v2, err := ghbBounded(h, runtimeValue, []string{"--help"}, 10)
	if err != nil {
		return GhbPrepared{}, err
	}
	if err := ghbCheckHelp(v2); err != nil {
		return GhbPrepared{}, err
	}
	args := []string{"--list-models", "--config", policy}
	for _, flag := range rvSealed {
		args = append(args, flag)
	}
	catalog, err := ghbBounded(h, runtimeValue, args, 10)
	if err != nil {
		return GhbPrepared{}, err
	}
	current, err := wfFileHash(h, exe)
	if err != nil {
		return GhbPrepared{}, UsageError{Message: "cannot recheck reviewer executable"}
	}
	if current != digest {
		return GhbPrepared{}, UsageError{Message: "reviewer executable changed during preflight"}
	}
	if !ghbCatalogContains(catalog, model) {
		return GhbPrepared{}, UsageError{Message: "configured model is unavailable in the sealed runtime catalog"}
	}
	// Match the native canonical path in the signed-off preflight receipt.
	identity := exe
	if sys.Target() == sys.Windows {
		if strings.HasPrefix(exe, "\\\\") {
			identity = `\\?\UNC\` + exe[2:len(exe)]
		} else {
			identity = `\\?\` + exe
		}
	}
	runtimeValue.Receipt = cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "ok", B: jsonx.Bool(true)}, rt.Tuple2[string, jsonx.Value]{A: "dispatch", B: jsonx.Bool(false)}, rt.Tuple2[string, jsonx.Value]{A: "model", B: cockpitStr(model)}, rt.Tuple2[string, jsonx.Value]{A: "executable", B: cockpitStr(identity)}, rt.Tuple2[string, jsonx.Value]{A: "sha256", B: cockpitStr(digest)}, rt.Tuple2[string, jsonx.Value]{A: "auth", B: cockpitStr("oauth-only")}, rt.Tuple2[string, jsonx.Value]{A: "permissions", B: cockpitStr("no-tools")}, rt.Tuple2[string, jsonx.Value]{A: "runtime", B: cockpitStr("capabilities-and-model-verified")}})
	return runtimeValue, nil
}

func ghbPreflightModel(h *Host, model string) (jsonx.Value, error) {
	v, err := rvAgentDir(h)
	if err != nil {
		return jsonx.Value{}, err
	}
	runtimeValue, err := ghbPrepareReviewer(h, model, v, "omp", nil)
	if err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		f2pCleanup(h, runtimeValue.Workspace)
	}()
	return runtimeValue.Receipt, nil
}
