package dmb

import (
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const loopHoldoutHome string = "DEEPMODEBOT_HOLDOUT_HOME"

const loopHoldoutDir string = "DEEPMODEBOT_HOLDOUT_DIR"

const loopHoldoutResult string = "DEEPMODEBOT_HOLDOUT_RESULT"

const loopHoldoutInvalid string = "suite did not produce a valid result"

func loopHoldoutID(name string) string {
	return "s-" + hex.EncodeToString(rt.SHA256([]byte(name)))
}

func loopHoldoutPrivate(h *Host, path string) (bool, error) {
	message := "private holdout storage must be a real directory"
	meta, err := h.Fs.Lstat(path)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			return false, nil
		}
		if _, ok := err.(sys.IoError); ok {
			return false, DbError{Message: message}
		}
	}
	if meta.Kind != sys.KindDir {
		return false, DbError{Message: message}
	}
	return true, nil
}

func loopHoldoutOverlap(h *Host, a, b string) bool {
	return loopAtOrInside(h, a, b) || loopAtOrInside(h, b, a)
}

func loopHoldoutRegistry(h *Host, root string, register bool) (*rt.Tuple2[string, string], error) {
	custom := rt.Trim(rt.Or(h.Env.Var(loopHoldoutHome), ""))
	var home string
	if custom == "" {
		home = nativeJoin(homeDir(h), ".deepmodebot-holdout")
	} else {
		home = custom
	}
	exists, err := loopHoldoutPrivate(h, home)
	if err != nil {
		return nil, err
	}
	if !exists && !register {
		return nil, nil
	}
	var base string
	if exists {
		v, err := boardReal(h, home)
		if err != nil {
			return nil, err
		}
		base = v
	} else {
		base = wsAbsolute(h, home)
	}
	if loopHoldoutOverlap(h, base, root) {
		return nil, DbError{Message: "holdout storage and the checkout must be disjoint"}
	}
	var key string
	if found := wsRepo(h, root); found != nil {
		key = found.RepoKey
	} else {
		key = loopNormcaseKey(root)
	}
	registry := nativeJoin(base, hex.EncodeToString(rt.SHA256([]byte(key))))
	v, err := loopHoldoutPrivate(h, registry)
	if err != nil {
		return nil, err
	}
	if !v && !register {
		return nil, nil
	}
	return new(rt.Tuple2[string, string]{A: base, B: registry}), nil
}

func loopHoldoutRejectLinks(h *Host, root, base string) error {
	stack := []string{root}
	for {
		dir, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		v, _ := h.Fs.List(dir)
		for _, entry := range v {
			if entry.Name == ".git" {
				continue
			}
			path := nativeJoin(dir, entry.Name)
			meta, err := h.Fs.Lstat(path)
			if err != nil {
				continue
			}
			if meta.Kind == sys.KindSymlink {
				v2, err := boardReal(h, path)
				if err != nil {
					return err
				}
				if loopHoldoutOverlap(h, v2, base) {
					return DbError{Message: "checkout links into private holdout storage"}
				}
			} else if meta.Kind == sys.KindDir {
				stack = append(stack, path)
			}
		}
	}
	return nil
}

func loopHoldoutCwd(h *Host, root, rel string) (string, error) {
	if rel == "" || strings.Contains(rel, "\x00") || rt.IsAbsolute(rel) {
		return "", DbError{Message: "suite cwd must be relative to the checkout"}
	}
	cwd, err := boardReal(h, nativeJoin(root, rel))
	if err != nil {
		return "", err
	}
	if !loopAtOrInside(h, cwd, root) || !wsIsDir(h, cwd) {
		return "", DbError{Message: "suite cwd must be a directory inside the checkout"}
	}
	return cwd, nil
}

func loopHoldoutSettings(data jsonx.Value) error {
	name := boardDisplay(data, "name", "")
	cmd := boardDisplay(data, "cmd", "")
	cwd := boardDisplay(data, "cwd", "")
	v, _ := data.Get("timeout")
	seconds := rt.Or(v.AsFloat(), 0.0)
	if !e2eFields(data, []string{"cmd", "cwd", "name", "timeout"}) || len(name) > 64 || findRule(compileRule("^[A-Za-z0-9][A-Za-z0-9_.-]*$"), name, 0) == nil || rt.Trim(cmd) == "" || strings.Contains(cmd, "\x00") || strings.Contains(cwd, "\x00") || !(seconds > 0.0 && seconds <= 86400.0) {
		return DbError{Message: "invalid holdout suite settings"}
	}
	return nil
}

func loopHoldoutTemp(h *Host, registry string, prefixValue, label string) (string, error) {
	v, err := f2pTemp(h, registry, prefixValue)
	if err != nil {
		failure := err.(UsageError)
		return "", DbError{Message: "create " + label + " failed: " + failure.Message}
	}
	return v, nil
}

func loopHoldoutCopy(h *Host, source, dest string) error {
	stack := []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: source, B: dest}}
	for {
		pair, ok := rt.Pop(&stack)
		src, dst := pair.A, pair.B
		if !ok {
			break
		}
		if err := h.Fs.CreateDir(dst); err != nil {
			failure := err.(sys.IoError)
			return DbError{Message: "mkdir failed: " + gateMapError(failure.Kind)}
		}
		entries, err := h.Fs.List(src)
		if err != nil {
			failure := err.(sys.IoError)
			return DbError{Message: "read_dir failed: " + gateMapError(failure.Kind)}
		}
		for _, entry := range entries {
			path := nativeJoin(src, entry.Name)
			target := nativeJoin(dst, entry.Name)
			meta, err := h.Fs.Lstat(path)
			if err != nil {
				failure := err.(sys.IoError)
				return DbError{Message: "stat failed: " + gateMapError(failure.Kind)}
			}
			if meta.Kind == sys.KindSymlink {
				return DbError{Message: "suite files must not contain links"}
			}
			if meta.Kind == sys.KindDir {
				stack = append(stack, rt.Tuple2[string, string]{A: path, B: target})
				continue
			}
			if meta.Kind != sys.KindFile {
				return DbError{Message: "suite files must be regular files or directories"}
			}
			if _, err := h.Fs.CopyFile(path, target); err != nil {
				failure := err.(sys.IoError)
				return DbError{Message: "copy failed: " + gateMapError(failure.Kind)}
			}
		}
	}
	return nil
}

func loopAddHoldoutSuite(h *Host, root, name string, suiteDir *string, cmd, cwd string, timeout float64) (jsonx.Value, error) {
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("cmd", cockpitStr(cmd))
	fields.Insert("cwd", cockpitStr(cwd))
	fields.Insert("name", cockpitStr(name))
	v, err := jsonx.Parse(rt.ShowFloat(timeout))
	if err != nil {
		v = jsonx.Value{}
	}
	fields.Insert("timeout", v)
	settings := rulesObj(fields)
	if err := loopHoldoutSettings(settings); err != nil {
		return jsonx.Value{}, err
	}
	safe, err := boardReal(h, root)
	if err != nil {
		return jsonx.Value{}, err
	}
	if _, err := loopHoldoutCwd(h, safe, cwd); err != nil {
		return jsonx.Value{}, err
	}
	v2, err := loopHoldoutRegistry(h, safe, true)
	if err != nil {
		return jsonx.Value{}, err
	}
	if v2 == nil {
		return jsonx.Value{}, DbError{Message: "could not resolve holdout registry"}
	}
	base, registry := (*v2).A, (*v2).B
	if err := loopHoldoutRejectLinks(h, safe, base); err != nil {
		return jsonx.Value{}, err
	}
	var source *string
	if suiteDir != nil {
		orig := wsAbsolute(h, *suiteDir)
		src, err := boardReal(h, orig)
		if err != nil {
			return jsonx.Value{}, err
		}
		ok := loopAtOrInside(h, orig, safe) || loopHoldoutOverlap(h, src, safe) || loopAtOrInside(h, registry, src)
		if !ok {
			v3, err := loopHoldoutPrivate(h, orig)
			if err != nil {
				return jsonx.Value{}, err
			}
			ok = !v3
		}
		if ok {
			return jsonx.Value{}, DbError{Message: "suite directory must be outside the checkout and separate from holdout storage"}
		}
		source = new(src)
	}
	if err := h.Fs.MakeDirAll(registry); err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, DbError{Message: "create registry failed: " + gateMapError(failure.Kind)}
	}
	id := loopHoldoutID(name)
	target := nativeJoin(registry, id)
	if rt.Try(h.Fs.Lstat(target)).Err == nil {
		return jsonx.Value{}, DbError{Message: "suite name is already registered"}
	}
	stage, err := loopHoldoutTemp(h, registry, ".register-", "stage")
	if err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		f2pCleanup(h, stage)
	}()
	suite := nativeJoin(stage, "suite")
	files := nativeJoin(suite, "files")
	if err := h.Fs.CreateDir(suite); err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, DbError{Message: "create stage failed: " + gateMapError(failure.Kind)}
	}
	if source != nil {
		if err := loopHoldoutCopy(h, *source, files); err != nil {
			return jsonx.Value{}, err
		}
	} else if err := h.Fs.CreateDir(files); err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, DbError{Message: "create files dir failed: " + gateMapError(failure.Kind)}
	}
	encoded := orderedJSON(settings)
	if len(encoded) > 65536 {
		return jsonx.Value{}, DbError{Message: "holdout suite settings exceed the size limit"}
	}
	if err := h.Fs.WriteText(nativeJoin(suite, "manifest.json"), encoded); err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, DbError{Message: "write manifest failed: " + gateMapError(failure.Kind)}
	}
	if err := h.Fs.Rename(suite, target); err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, DbError{Message: "commit suite failed: " + gateMapError(failure.Kind)}
	}
	var result rt.Map[string, jsonx.Value]
	result.Insert("ok", jsonx.Bool(true))
	result.Insert("id", cockpitStr(id[2:18]))
	result.Insert("name", cockpitStr(name))
	result.Insert("registry", cockpitStr(registry))
	return rulesObj(result), nil
}

func loopHoldoutDetail(id, symptom string) (jsonx.Value, error) {
	var description string
	switch symptom {
	case "mismatch":
		description = "observed output did not match the contract"
	case "invalid_output":
		description = "output was missing or invalid"
	case "unexpected_exit":
		description = "candidate exited unexpectedly"
	case "timeout":
		description = "candidate timed out"
	case "unexpected_state":
		description = "candidate left incorrect state"
	case "assertion":
		description = "contract assertion failed"
	default:
		return jsonx.Value{}, DbError{Message: loopHoldoutInvalid}
	}
	if id == "" {
		return jsonx.Value{}, DbError{Message: loopHoldoutInvalid}
	}
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("case", cockpitStr(id))
	fields.Insert("symptom", cockpitStr(symptom))
	fields.Insert("summary", cockpitStr(description))
	return rulesObj(fields), nil
}

// Only export the case and a controlled symptom description. The private
// suite's raw output and any other diagnostic fields stay out of the report.
func loopParseHoldoutResult(data jsonx.Value) (int, int, []jsonx.Value, error) {
	if !e2eFields(data, []string{"passed", "failed", "failures"}) {
		return 0, 0, nil, DbError{Message: loopHoldoutInvalid}
	}
	v, _ := data.Get("passed")
	found := v.AsInt()
	if found == nil {
		return 0, 0, nil, DbError{Message: loopHoldoutInvalid}
	}
	passed := *found
	v2, _ := data.Get("failed")
	found2 := v2.AsInt()
	if found2 == nil {
		return 0, 0, nil, DbError{Message: loopHoldoutInvalid}
	}
	failed := *found2
	v3, _ := data.Get("failures")
	if !v3.IsList() {
		return 0, 0, nil, DbError{Message: loopHoldoutInvalid}
	}
	items := v3.Items()
	if failed == 0 != (len(items) == 0) {
		return 0, 0, nil, DbError{Message: loopHoldoutInvalid}
	}
	var details []jsonx.Value
	for i := range min(len(items), 10) {
		v4, err := loopHoldoutDetail(loopTrim(items[i], "case"), loopTrim(items[i], "symptom"))
		if err != nil {
			return 0, 0, nil, err
		}
		details = append(details, v4)
	}
	return passed, failed, details, nil
}

func loopHoldoutRead(h *Host, path string, manifest bool) (jsonx.Value, error) {
	var invalid string
	if manifest {
		invalid = "holdout data must be a regular file"
	} else {
		invalid = loopHoldoutInvalid
	}
	meta, err := h.Fs.Lstat(path)
	if err != nil {
		return jsonx.Value{}, DbError{Message: invalid}
	}
	if meta.Kind != sys.KindFile {
		return jsonx.Value{}, DbError{Message: invalid}
	}
	bytesValue := []byte(nil)
	fd, err := h.Fs.Open(path, sys.OpenRead)
	if err != nil {
		failure := err.(sys.IoError)
		if !manifest {
			return jsonx.Value{}, DbError{Message: "suite wrote invalid JSON"}
		}
		return jsonx.Value{}, DbError{Message: "read manifest failed: " + gateMapError(failure.Kind)}
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	for {
		read, err := h.Fs.ReadSomeMax(fd, &bytesValue, 65537-len(bytesValue))
		if err != nil {
			failure := err.(sys.IoError)
			if !manifest {
				return jsonx.Value{}, DbError{Message: "suite wrote invalid JSON"}
			}
			return jsonx.Value{}, DbError{Message: "read manifest failed: " + gateMapError(failure.Kind)}
		}
		if len(bytesValue) > 65536 {
			if manifest {
				return jsonx.Value{}, DbError{Message: "holdout data exceeds the size limit"}
			}
			return jsonx.Value{}, DbError{Message: "suite result exceeded 64KiB"}
		}
		if read == 0 {
			break
		}
	}
	raw, _ := rt.Text(bytesValue)
	v, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		if !manifest {
			return jsonx.Value{}, DbError{Message: "suite wrote invalid JSON"}
		}
		return jsonx.Value{}, DbError{Message: "invalid holdout manifest JSON: " + guardJSONError(raw, bad)}
	}
	return v, nil
}

func loopHoldoutError(id string, code *int32, message, symptom string) (jsonx.Value, error) {
	var failures []jsonx.Value
	if !(symptom == "") {
		v, err := loopHoldoutDetail("suite", symptom)
		if err != nil {
			return jsonx.Value{}, err
		}
		failures = append(failures, v)
	}
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("id", cockpitStr(id))
	fields.Insert("ok", jsonx.Bool(false))
	fields.Insert("passed", cockpitNum(0))
	fields.Insert("failed", cockpitNum(1))
	fields.Insert("error", cockpitStr(message))
	fields.Insert("failures", tourRows(failures))
	if code != nil {
		v, err := jsonx.Parse(strconv.Itoa(int(*code)))
		if err != nil {
			v = jsonx.Value{}
		}
		fields.Insert("exit", v)
	}
	return rulesObj(fields), nil
}

func loopHoldoutReport(h *Host, id string, code *int32, file string) (jsonx.Value, error) {
	if code == nil {
		v, err := loopHoldoutError(id, nil, "holdout suite timed out", "timeout")
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	data, err := loopHoldoutRead(h, file, false)
	if err != nil {
		failure := err.(DbError)
		var symptom string
		if failure.Message == "suite result exceeded 64KiB" {
			symptom = ""
		} else {
			symptom = "invalid_output"
		}
		v, err := loopHoldoutError(id, code, failure.Message, symptom)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	passed, failed, details, err := loopParseHoldoutResult(data)
	if err != nil {
		failure := err.(DbError)
		v, err := loopHoldoutError(id, code, failure.Message, "invalid_output")
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("id", cockpitStr(id))
	fields.Insert("ok", jsonx.Bool(*code == 0 && failed == 0))
	v, err := jsonx.Parse(strconv.Itoa(int(*code)))
	if err != nil {
		v = jsonx.Value{}
	}
	fields.Insert("exit", v)
	fields.Insert("passed", cockpitNum(passed))
	fields.Insert("failed", cockpitNum(failed))
	fields.Insert("failures", tourRows(details))
	return rulesObj(fields), nil
}

type LoopHoldoutPaths struct {
	Files  string
	Result string
}

func loopHoldoutCommand(h *Host, command, cwd string, paths LoopHoldoutPaths) sys.Command {
	cmd := boardShell(h, cwd, command)
	if sys.Target() == sys.Windows {
		if found := proofSh(h); found != nil {
			cmd.Program = *found
			cmd.RawWinArgs = nil
			cmd.Args = []string{"-c", command}
		}
	}
	env := []string{loopHoldoutDir + "=" + paths.Files, loopHoldoutResult + "=" + paths.Result}
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if childKey(key) == childKey(loopHoldoutDir) || childKey(key) == childKey(loopHoldoutResult) {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env = append(env, key+"="+value)
	}
	cmd.Env = new(env)
	return cmd
}

func loopHoldoutRunOne(h *Host, root string, registry, id string) (jsonx.Value, error) {
	if len(id) != 66 || !strings.HasPrefix(id, "s-") || findRule(compileRule("^s-[a-f0-9]+$"), id, 0) == nil {
		return jsonx.Value{}, DbError{Message: "invalid holdout registry entry"}
	}
	suite := nativeJoin(registry, id)
	v, err := loopHoldoutPrivate(h, suite)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !v {
		return jsonx.Value{}, DbError{Message: "missing holdout suite"}
	}
	settings, err := loopHoldoutRead(h, nativeJoin(suite, "manifest.json"), true)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := loopHoldoutSettings(settings); err != nil {
		return jsonx.Value{}, err
	}
	if id != loopHoldoutID(boardDisplay(settings, "name", "")) {
		return jsonx.Value{}, DbError{Message: "holdout suite identity does not match its registration"}
	}
	cwd, err := loopHoldoutCwd(h, root, boardDisplay(settings, "cwd", "."))
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, _ := settings.Get("timeout")
	seconds := rt.Or(v2.AsFloat(), 60.0)
	temp, err := loopHoldoutTemp(h, registry, ".result-", "result dir")
	if err != nil {
		return jsonx.Value{}, err
	}
	defer func() {
		f2pCleanup(h, temp)
	}()
	file := nativeJoin(temp, "result.json")
	cmd := loopHoldoutCommand(h, boardDisplay(settings, "cmd", ""), cwd, LoopHoldoutPaths{Files: nativeJoin(suite, "files"), Result: file})
	code, _ := loopLimited(h, cmd, seconds)
	v3, err := loopHoldoutReport(h, id[2:18], code, file)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v3, nil
}

func loopHoldoutTotals(suites []jsonx.Value) jsonx.Value {
	passed := 0
	failed := 0
	for _, row := range suites {
		v, _ := row.Get("passed")
		passed += rt.Or(v.AsInt(), 0)
		if !mcpBool(row, "ok") {
			v2, _ := row.Get("failed")
			failed += max(1, rt.Or(v2.AsInt(), 0))
		}
	}
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("ok", jsonx.Bool(failed == 0))
	fields.Insert("suites", tourRows(suites))
	fields.Insert("passed", cockpitNum(passed))
	fields.Insert("failed", cockpitNum(failed))
	return rulesObj(fields)
}

func loopRunHoldouts(h *Host, root string) (jsonx.Value, error) {
	safe, err := boardReal(h, root)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := loopHoldoutRegistry(h, safe, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	if v == nil {
		return loopHoldoutTotals([]jsonx.Value{}), nil
	}
	if err := loopHoldoutRejectLinks(h, safe, v.A); err != nil {
		return jsonx.Value{}, err
	}
	entries, err := h.Fs.List(v.B)
	if err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, DbError{Message: "read registry failed: " + gateMapError(failure.Kind)}
	}
	var names []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name, ".register-") || strings.HasPrefix(entry.Name, ".result-") {
			continue
		}
		names = append(names, entry.Name)
	}
	rt.Sort(names)
	var suites []jsonx.Value
	for _, id := range names {
		v2, err := loopHoldoutRunOne(h, safe, v.B, id)
		if err != nil {
			return jsonx.Value{}, err
		}
		suites = append(suites, v2)
	}
	return loopHoldoutTotals(suites), nil
}
