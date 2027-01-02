package dmb

import (
	"encoding/json"
	"path"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// wfHandoffBehavior is an independent caller of the submitted reservation functions.
const wfHandoffBehavior = `package main

import (
	"encoding/json"
	"os"

	"reservations"
)

func main() {
	rows := map[string]reservations.Booking{"a": {Owner: "sam", Active: true}}
	matches := func(active bool) bool {
		b, ok := rows["a"]
		return ok && len(rows) == 1 && b.Owner == "sam" && b.Active == active
	}
	checks := map[string]bool{}
	checks["other_owner_unchanged"] = !reservations.Cancel(rows, "a", "lee") && matches(true)
	checks["absent_id_unchanged"] = !reservations.Cancel(rows, "absent", "sam") && matches(true)
	checks["owner_cancels"] = reservations.Cancel(rows, "a", "sam") && matches(false)
	checks["repeat_is_false_unchanged"] = !reservations.Cancel(rows, "a", "sam") && matches(false)
	checks["user_title_preserved"] = reservations.DisplayTitle("drill") == "Tool library: drill"
	if err := json.NewEncoder(os.Stdout).Encode(checks); err != nil {
		panic(err)
	}
}
`

func wfBehaviorPasses(stdout string) bool {
	observed, err := jsonx.Decode[rt.Map[string, bool]](stdout)
	if err != nil {
		return false
	}
	keys := []string{"other_owner_unchanged", "absent_id_unchanged", "owner_cancels", "repeat_is_false_unchanged", "user_title_preserved"}
	for _, key := range keys {
		v, _ := observed.Get(key)
		if !v {
			return false
		}
	}
	return observed.Len() == len(keys)
}

func wfHandoffStream(h *Host, phase, name string) (string, error) {
	path, err := workflowInside(h, phase, name)
	if err != nil {
		return "", err
	}
	fd, err := h.Fs.Open(path, sys.OpenReadNonBlockNoFollow)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	data := []byte(nil)
	chunk := []byte(nil)
	for {
		chunk = chunk[:0]
		count, err := h.Fs.ReadSome(fd, &chunk)
		if err != nil {
			failure := err.(sys.IoError)
			return "", UsageError{Message: gateMapError(failure.Kind)}
		}
		if count == 0 {
			break
		}
		if count+len(data) > 1048576 {
			return "", UsageError{Message: name + " exceeds 1 MiB; full stream retained"}
		}
		data = append(data, chunk...)
	}
	v, err := rt.Text(data)
	if err != nil {
		return "", UsageError{Message: name + ": " + promptUTF8Error(data)}
	}
	return v, nil
}

func wfHandoffOutput(h *Host, project, phase string, spec WfPhaseRequest) (*int32, string, string, error) {
	v, err := wfRunPhase(h, project, phase, []byte(""), spec)
	if err != nil {
		return nil, "", "", err
	}
	if v == nil {
		return nil, "", "probe exceeded 60 seconds", nil
	}
	v3 := new(*v)
	v2, err := wfHandoffStream(h, phase, "stdout.txt")
	if err != nil {
		return nil, "", "", err
	}
	v4, err := wfHandoffStream(h, phase, "stderr.txt")
	if err != nil {
		return nil, "", "", err
	}
	return v3, v2, v4, nil
}

// wfTestCounts is how many top-level tests go test -json reported with each result.
type wfTestCounts struct{ passed, failed, skipped int }

func wfCountTests(stdout string) (n wfTestCounts) {
	for line := range strings.Lines(stdout) {
		var event struct{ Action, Test string }
		if json.Unmarshal([]byte(line), &event) != nil || event.Test == "" || strings.Contains(event.Test, "/") {
			continue
		}
		switch event.Action {
		case "pass":
			n.passed++
		case "fail":
			n.failed++
		case "skip":
			n.skipped++
		}
	}
	return n
}

func wfRegressionPasses(stdout string) bool {
	n := wfCountTests(stdout)
	return n.passed > 0 && n.failed == 0
}

func wfHandoffChecks(h *Host, root string, source, output string, hashes rt.Map[string, string], checks *rt.Map[string, bool]) ([]jsonx.Value, error) {
	project, err := workflowInside(h, output, "project")
	if err != nil {
		return nil, err
	}
	if err := wfProbeDirectory(h, project); err != nil {
		return nil, err
	}
	v, err := wfSnapshot(h, source, new(project))
	if err != nil {
		return nil, err
	}
	if !wfcSameSnapshot(v, hashes) {
		return nil, UsageError{Message: "captured artifacts changed while copying"}
	}
	var tests []string
	for _, key := range slices.Clone(hashes.Keys()) {
		if wfArtifactMatches("**/reservations_test.go", key) {
			tests = append(tests, key)
		}
	}
	checks.Insert("regression:one_test_file", len(tests) == 1)
	var regression string
	if len(tests) == 1 {
		regression = tests[0]
	} else {
		regression = "reservations_test.go"
	}
	folder, err := workflowInside(h, project, "workflow_observations")
	if err != nil {
		return nil, err
	}
	if err := f2pMkdir(h, folder); err != nil {
		return nil, err
	}
	caller, err := workflowInside(h, project, "workflow_observations/main.go")
	if err != nil {
		return nil, err
	}
	if err := workflowWriteNew(h, caller, []byte(wfHandoffBehavior)); err != nil {
		return nil, err
	}
	var evidence []jsonx.Value
	for _, name := range []string{"behavior", "regression"} {
		phase, err := workflowInside(h, output, name)
		if err != nil {
			return nil, err
		}
		if err := wfProbeDirectory(h, phase); err != nil {
			return nil, err
		}
		var argv []string
		if name == "behavior" {
			argv = []string{"go", "run", "./workflow_observations"}
		} else {
			argv = []string{"go", "test", "-json", "-count=1", "./" + path.Dir(regression)}
		}
		spec := WfPhaseRequest{Phase: 0, Timeout: 60, Argv: argv}
		code, stdout, stderr, err := wfHandoffOutput(h, project, phase, spec)
		if err != nil {
			switch failure := err.(type) {
			case UsageError:
				var missing *int32
				code, stdout, stderr = missing, "", failure.Message
			}
		}
		path, err := workflowInside(h, output, name+".json")
		if err != nil {
			return nil, err
		}
		v2, err := jsonx.Parse(jsonx.Encode(spec.Argv))
		if err != nil {
			v2 = jsonx.Value{}
		}
		v4 := rt.Tuple2[string, jsonx.Value]{A: "command", B: v2}
		v3, err := jsonx.Parse(jsonx.Encode(code))
		if err != nil {
			v3 = jsonx.Value{}
		}
		data := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v4, rt.Tuple2[string, jsonx.Value]{A: "exit_code", B: v3}, rt.Tuple2[string, jsonx.Value]{A: "stdout", B: cockpitStr(stdout)}, rt.Tuple2[string, jsonx.Value]{A: "stderr", B: cockpitStr(stderr)}})
		if err := wfWriteRecord(h, path, data); err != nil {
			return nil, err
		}
		for _, stream := range []string{"stdout.txt", "stderr.txt"} {
			file, err := workflowInside(h, phase, stream)
			if err != nil {
				return nil, err
			}
			if wfNonemptyFile(h, file) {
				v5, err := wfRecord(h, root, file)
				if err != nil {
					return nil, err
				}
				evidence = append(evidence, v5)
			}
		}
		v5, err := wfRecord(h, root, path)
		if err != nil {
			return nil, err
		}
		evidence = append(evidence, v5)
		checks.Insert(name+":exit", rt.Or(code, -1) == 0 && (name != "regression" || wfRegressionPasses(stdout)))
		if name == "behavior" {
			checks.Insert("behavior:observations", wfBehaviorPasses(stdout))
		}
	}
	return evidence, nil
}
