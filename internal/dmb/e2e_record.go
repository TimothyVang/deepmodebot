package dmb

import (
	"encoding/hex"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type E2eCommandLog struct {
	Argv      []string `json:"argv,required"`
	ExitCode  *int32   `json:"exit_code"`
	TimedOut  bool     `json:"timed_out,required"`
	ElapsedMs int      `json:"elapsed_ms,required"`
	Stdout    string   `json:"stdout,required"`
	Stderr    string   `json:"stderr,required"`
}

type E2eCapture struct {
	Root     string
	Deadline int
	Limit    int
	Env      []string
	Version  string
	Logs     []E2eCommandLog
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *E2eCapture) SetDefaults() {
	v.Version = "unavailable"
}

func e2eEnvironment(h *Host, root string, opts E2eOptions) []string {
	var env []string
	omit := []string{"node_options", "node_path", "browserbase_project_id", "tmp", "temp", "tmpdir"}
	for _, pair := range routeEnvironment(h) {
		key := rt.AsciiLower(rt.Split(pair, "=")[0])
		if !strings.HasPrefix(key, "agent_browser_") && !slices.Contains(omit, key) {
			env = append(env, pair)
		}
	}
	tmp := nativeJoin(root, "tmp")
	for _, key := range []string{"TMP", "TEMP", "TMPDIR"} {
		env = append(env, key+"="+tmp)
	}
	if opts.Skills != nil {
		env = append(env, "AGENT_BROWSER_SKILLS_DIR="+wsReal(h, *opts.Skills))
	}
	env = append(env, "AGENT_BROWSER_DEFAULT_TIMEOUT="+strconv.Itoa(opts.CommandSeconds*1000))
	return env
}

func e2eProbe(h *Host, capture *E2eCapture, exe, flag string) (string, error) {
	start := h.Clock.Now()
	if start >= capture.Deadline {
		return "", DbError{Message: "capture wall-clock limit reached"}
	}
	span := min(capture.Deadline-start, capture.Limit*1000000000)
	prefixValue := "commands/000" + strconv.Itoa(len(capture.Logs)+1)
	cmd := sys.NewCommand(exe)
	cmd.Cwd = capture.Root
	cmd.Env = new(slices.Clone(capture.Env))
	cmd.Args = []string{flag}
	options := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		failure := err.(sys.IoError)
		return "", DbError{Message: "failed to spawn " + exe + ": " + gateMapError(failure.Kind)}
	}
	stdout := []byte(nil)
	stderr := []byte(nil)
	var code *int32
	read := rt.TryUnit(routePump(h, child, "", start+span, &stdout, &stderr, false, math.MaxInt))
	if read.Err != nil {
		errValue := read.Err.(sys.IoError)

		child.Abort()
		if errValue.Kind != sys.TimedOut {
			return "", DbError{Message: gateMapError(errValue.Kind)}
		}
	} else {
		exit := rt.Try(child.CloseExit())
		if exit.Err == nil && exit.Value.Exited() {
			code = new(int32(exit.Value.Number))
		}
	}
	elapsed := (h.Clock.Now() - start) / 1000000
	out := rt.Lossy(stdout)
	detail := rt.Lossy(stderr)
	if err := setupWrite(h, nativeJoin(capture.Root, prefixValue+".stdout.txt"), out); err != nil {
		return "", err
	}
	if err := setupWrite(h, nativeJoin(capture.Root, prefixValue+".stderr.txt"), detail); err != nil {
		return "", err
	}
	capture.Logs = append(capture.Logs, E2eCommandLog{
		Argv:      []string{exe, flag},
		ExitCode:  code,
		TimedOut:  read.Err != nil,
		ElapsedMs: elapsed,
		Stdout:    prefixValue + ".stdout.txt",
		Stderr:    prefixValue + ".stderr.txt",
	})
	if read.Err != nil {
		tenths := (span + 50000000) / 100000000
		return "", DbError{Message: "command timed out after " + strconv.Itoa(tenths/10) + "." + strconv.Itoa(tenths%10) + "s; see " + prefixValue}
	}
	if len(out) > 4194304 || len(detail) > 4194304 {
		return "", DbError{Message: "command output exceeds 4 MiB; retained at " + prefixValue}
	}
	if !rt.Equal(code, new(int32(0))) {
		var status string
		if code != nil {
			n := *code

			status = "Some(" + strconv.Itoa(int(n)) + ")"
		} else {
			status = "None"
		}
		var v string
		if detail == "" {
			v = out
		} else {
			v = detail
		}
		tail := f2pTail(v)
		return "", DbError{Message: "command exited " + status + ": " + tail + "; see " + prefixValue}
	}
	return out, nil
}

func e2eRecent(ver string) bool {
	var rules rt.Map[string, Pattern]
	rules.Insert("semver", compileRule(`\b(\d+)\.(\d+)\.(\d+)\b`))
	hit, ok := rt.AtClone(captures(rules, "semver", ver), 0)
	if !ok {
		return false
	}
	v, _ := rt.ParseUint(hit.Groups[1], uint32(math.MaxUint32))
	ok2 := v > 0
	if !ok2 {
		v2, _ := rt.ParseUint(hit.Groups[2], uint32(math.MaxUint32))
		ok2 = v2 >= 43
	}
	return ok2
}

func e2ePreflight(h *Host, capture *E2eCapture, browser string) (string, error) {
	var found *string
	if strings.Contains(browser, "/") || strings.Contains(browser, "\\") {
		if fileExists(h, browser) {
			found = new(wsReal(h, browser))
		}
	} else if sys.Target() == sys.Windows {
		found = proofPathProgram(h, browser)
	} else {
		found = routeExecutable(h, browser)
	}
	if found == nil {
		return "missing executable: " + browser + "; install explicitly, never automatically", nil
	}
	exe := *found
	low := rt.AsciiLower(exe)
	if strings.HasSuffix(low, ".bat") || strings.HasSuffix(low, ".cmd") {
		return "select a native agent-browser executable with --browser; shell launchers are not accepted", nil
	}
	v, err := e2eProbe(h, capture, exe, "--version")
	if err != nil {
		return "", err
	}
	version := rt.Trim(v)
	capture.Version = version
	if !e2eRecent(version) {
		return version + ": recording containment verified only from 0.43.0", nil
	}
	help, err := e2eProbe(h, capture, exe, "--help")
	if err != nil {
		return "", err
	}
	for _, flag := range []string{"record", "--allowed-domains", "--config", "--session", "--action-policy", "--pin-tab"} {
		if !strings.Contains(help, flag) {
			return "browser lacks required capability " + flag, nil
		}
	}
	return "native browser step execution not implemented: browser preflight passed, but recording scenario steps requires an external capture harness", nil
}

func e2eArtifacts(h *Host, root string) (jsonx.Value, error) {
	dirs := []string{""}
	var paths []string
	for !(len(dirs) == 0) {
		rel, ok := rt.Pop(&dirs)
		if !ok {
			break
		}
		v, _ := h.Fs.List(nativeJoin(root, rel))
		for _, entry := range v {
			var path string
			if rel == "" {
				path = entry.Name
			} else {
				path = rel + "/" + entry.Name
			}
			if entry.Kind == sys.KindDir && entry.Name != "tmp" {
				dirs = append(dirs, path)
			} else if entry.Kind == sys.KindFile && path != "manifest.json" && path != "manifest.sha256" {
				paths = append(paths, path)
			}
		}
	}
	slices.SortStableFunc(paths, gatePathOrder)
	var entries []jsonx.Value
	for _, path := range paths {
		v, err := e2eDescriptor(h, root, path)
		if err != nil {
			return jsonx.Value{}, err
		}
		entries = append(entries, v)
	}
	v, err := jsonx.Parse(jsonx.Encode(entries))
	if err != nil {
		v = jsonx.Value{}
	}
	return v, nil
}

type E2ePreflight struct {
	SchemaVersion    int           `json:"schema_version"`
	Intent           jsonx.Value   `json:"intent,required"`
	Scenario         jsonx.Value   `json:"scenario,required"`
	CaptureTool      jsonx.Value   `json:"capture_tool,required"`
	State            string        `json:"state"`
	Session          string        `json:"session,required"`
	ReplayOf         *string       `json:"replay_of"`
	RecordedTargetID jsonx.Value   `json:"recorded_target_id"`
	Steps            []jsonx.Value `json:"steps"`
	Video            jsonx.Value   `json:"video"`
	Frames           []jsonx.Value `json:"frames"`
	Sampling         jsonx.Value   `json:"sampling,required"`
	Limitations      []string      `json:"limitations,required"`
	Artifacts        jsonx.Value   `json:"artifacts,required"`
	FailureReason    string        `json:"failure_reason,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *E2ePreflight) SetDefaults() {
	v.SchemaVersion = 1
	v.State = "unavailable"
	v.RecordedTargetID = jsonx.Value{}
	v.Video = jsonx.Value{}
}

func e2eSession(h *Host) (string, error) {
	data, err := h.Random.Bytes(16)
	if err != nil {
		return "", DbError{Message: "unable to allocate a recording session id"}
	}
	data[6] = data[6]&15 | 64
	data[8] = data[8]&63 | 128
	return "deepmode-e2e-" + hex.EncodeToString(data), nil
}

func e2eManifest(h *Host, capture E2eCapture, scenario jsonx.Value, replay *string, reason string, maxFrames int) (jsonx.Value, error) {
	tool := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "sha256", B: cockpitStr(hex.EncodeToString(rt.SHA256([]byte("dmb-orchestrate-e2e-recorder-v1"))))}, rt.Tuple2[string, jsonx.Value]{A: "browser_version", B: cockpitStr("unavailable: CLI does not expose actual Chrome version")}, rt.Tuple2[string, jsonx.Value]{A: "agent_browser_version", B: cockpitStr(capture.Version)}})
	sampling, err := jsonx.Parse(`{"method":"uniform","interval_ms":1000,"duration_ms":0,"max_frames":` + strconv.Itoa(maxFrames) + `,"coverage":"incomplete"}`)
	if err != nil {
		sampling = jsonx.Value{}
	}
	v, _ := scenario.Get("intent")
	v2, err := e2eDescriptor(h, capture.Root, "scenario.json")
	if err != nil {
		return jsonx.Value{}, err
	}
	v3, err := e2eSession(h)
	if err != nil {
		return jsonx.Value{}, err
	}
	v5 := []string{"Automated recording verifies explicit step assertions and sampled timeline frames, not continuous semantic video review.", "Capture failure: " + reason}
	v4, err := e2eArtifacts(h, capture.Root)
	if err != nil {
		return jsonx.Value{}, err
	}
	manifest := E2ePreflight{
		Intent:           v,
		Scenario:         v2,
		CaptureTool:      tool,
		Session:          v3,
		ReplayOf:         replay,
		Sampling:         sampling,
		Limitations:      v5,
		Artifacts:        v4,
		FailureReason:    reason,
		SchemaVersion:    1,
		State:            "unavailable",
		RecordedTargetID: jsonx.Value{},
		Video:            jsonx.Value{},
	}
	v6, err := jsonx.Parse(jsonx.Encode(manifest))
	if err != nil {
		return jsonx.Value{}, DbError{Message: "cannot encode preflight evidence"}
	}
	return v6, nil
}

func e2ePrepare(h *Host, output string, bytesValue []byte) (string, error) {
	v, _ := h.Fs.Exists(output)
	if v {
		return "", DbError{Message: "output directory already exists; never reused"}
	}
	parent, err := rt.ParentPathIn(rt.HostFlavor(), wsAbsolute(h, output))
	if err != nil {
		parent = "."
	}
	if err := h.Fs.MakeDirAll(parent); err != nil {
		return "", DbError{Message: "cannot create " + parent}
	}
	if err := h.Fs.CreateDir(output); err != nil {
		return "", DbError{Message: "cannot create " + output}
	}
	root := wsReal(h, output)
	for _, sub := range []string{"steps", "frames", "tmp"} {
		if err := h.Fs.CreateDir(nativeJoin(root, sub)); err != nil {
			return "", DbError{Message: "cannot create " + sub}
		}
	}
	if err := h.Fs.Write(nativeJoin(root, "scenario.json"), bytesValue); err != nil {
		return "", DbError{Message: "cannot write scenario.json"}
	}
	if err := setupWrite(h, nativeJoin(root, "browser-config.json"), "{}\n"); err != nil {
		return "", err
	}
	if err := setupWrite(h, nativeJoin(root, "action-policy.json"), `{"default":"allow","deny":["eval","download","upload","state"]}`); err != nil {
		return "", err
	}
	return root, nil
}

func e2eRecord(h *Host, opts E2eOptions, replay bool) (string, error) {
	source := rt.Or(opts.Source, "")
	output := rt.Or(opts.Output, "")
	path := source
	var digest *string
	expected := ""
	if replay {
		v, err := inside(h, output, source)
		if err != nil {
			v = true
		}
		if v {
			return "", DbError{Message: "replay output must be disjoint from the source bundle"}
		}
		manifest, hash, err := e2eLoad(h, source, false)
		if err != nil {
			return "", err
		}
		sc, _ := manifest.Get("scenario")
		v2, _ := sc.Get("path")
		found := v2.AsString()
		if found == nil {
			return "", DbError{Message: "missing scenario path"}
		}
		rel := *found
		v3, err := e2ePath(h, source, rel)
		if err != nil {
			return "", err
		}
		path = v3
		expected = boardDisplay(sc, "sha256", "")
		digest = new(hash)
	}
	bytesValue, err := devBytes(h, path)
	if err != nil {
		failure := err.(DbError)
		return "", DbError{Message: rt.Replace(failure.Message, path+": ", "")}
	}
	scenario, err := e2eParse(bytesValue)
	if err != nil {
		return "", err
	}
	if err := e2eValidate(scenario); err != nil {
		return "", err
	}
	if replay && hex.EncodeToString(rt.SHA256(bytesValue)) != expected {
		return "", DbError{Message: "scenario changed during replay admission"}
	}
	if opts.Seconds < 10 || opts.Seconds > 1800 || opts.CommandSeconds < 1 || opts.CommandSeconds > 120 || opts.MaxFrames < 1 || opts.MaxFrames > 60 {
		return "", DbError{Message: "caps: seconds 10..1800, command-seconds 1..120, max-frames 1..60"}
	}
	root, err := e2ePrepare(h, output, bytesValue)
	if err != nil {
		return "", err
	}
	capture := E2eCapture{
		Root:     root,
		Deadline: h.Clock.Now() + opts.Seconds*1000000000,
		Limit:    opts.CommandSeconds,
		Env:      e2eEnvironment(h, root, opts),
		Version:  "unavailable",
	}
	reason, err := e2ePreflight(h, &capture, opts.Browser)
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			reason = failure.Message
		}
	}
	logs, err := jsonx.Parse(jsonx.Encode(capture.Logs))
	if err != nil {
		logs = jsonx.Value{}
	}
	if err := setupWrite(h, nativeJoin(root, "commands.json"), orderedJSON(logs)+"\n"); err != nil {
		return "", err
	}
	manifest, err := e2eManifest(h, capture, scenario, digest, reason, opts.MaxFrames)
	if err != nil {
		return "", err
	}
	hash, err := e2eSeal(h, root, manifest)
	if err != nil {
		return "", err
	}
	return reason + " (preflight bundle sealed at " + root + " sha256=" + hash + ")", nil
}
