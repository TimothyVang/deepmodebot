package dmb

import (
	"math"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// The verifier receives only two bounded JSON values. It never opens the
// failure store, reads command strings or loads a project-supplied program.
func regressionCLI(h *Host, args []string) (int32, string, string) {
	if !(len(args) == 0) {
		return 2, "", "expected [oracle,artifact] on stdin\n"
	}
	v, v2, err := func() (bool, string, error) {
		data, err := h.Stdio.ReadAll(2097156)
		if err != nil {
			return false, "", UsageError{Message: "invalid packet"}
		}
		text, err := rt.Text(data)
		if err != nil {
			return false, "", UsageError{Message: "invalid encoding"}
		}
		packet, err := jsonx.Parse(text)
		if err != nil {
			return false, "", UsageError{Message: "invalid JSON"}
		}
		pair, err := impactSummaryArray(packet, "invalid verification packet")
		if err != nil {
			return false, "", err
		}
		if len(pair) != 2 || len(regressionJSON(pair[1])) > 1048576 {
			return false, "", UsageError{Message: "invalid artifact"}
		}
		checks, err := regressionAssertions(regressionJSON(pair[0]))
		if err != nil {
			return false, "", err
		}
		missed := regressionFailed(pair[1], checks)
		out := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "tests", B: cockpitNum(len(checks))}, rt.Tuple2[string, jsonx.Value]{A: "failed", B: outcomeModelList(missed)}, rt.Tuple2[string, jsonx.Value]{A: "errors", B: tourRows([]jsonx.Value{})}})
		return len(missed) == 0, regressionJSON(out), nil
	}()
	if err != nil {
		return 2, "", "invalid regression packet\n"
	}
	result := rt.Tuple2[bool, string]{A: v, B: v2}
	var v3 int32
	if result.A {
		v3 = 0
	} else {
		v3 = 1
	}
	return v3, result.B + "\n", ""
}

func regressionChild(h *Host, oracle, artifact string) (jsonx.Value, error) {
	exe, err := h.Process.SelfPath()
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "OSError"}
	}
	cmd := sys.NewCommand(exe)
	cmd.Args = []string{"verify-control", "impact-regression"}
	cmd.Env = new(routeEnvironment(h))
	options := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "OSError"}
	}
	stdout := []byte(nil)
	stderr := []byte(nil)
	input := "[" + oracle + "," + artifact + "]"
	if rt.TryUnit(routePump(h, child, input, h.Clock.Now()+10000000000, &stdout, &stderr, true, math.MaxInt)).Err != nil {
		child.Abort()
		return jsonx.Value{}, UsageError{Message: "OSError"}
	}
	result := rt.Try(child.CloseExit())
	if result.Err != nil {
		return jsonx.Value{}, UsageError{Message: "OSError"}
	}
	if !result.Value.Exited() {
		return jsonx.Value{}, UsageError{Message: "OSError"}
	}
	v, _ := rt.Text(stdout)
	result2, err := regressionParse(v)
	if err != nil {
		return jsonx.Value{}, err
	}
	failed, err := outcomeJudgeStrings(result2, "failed")
	if err != nil {
		return jsonx.Value{}, err
	}
	var v2 byte
	if len(failed) == 0 {
		v2 = 0
	} else {
		v2 = 1
	}
	ok := result.Value.Number != v2
	if !ok {
		v3, err := outcomeJudgeStrings(result2, "errors")
		if err != nil {
			return jsonx.Value{}, err
		}
		ok = !(len(v3) == 0)
	}
	if ok {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	return result2, nil
}

func regressionChecked(h *Host, row RegressionRecord, artifact string) (jsonx.Value, error) {
	checks, err := regressionAssertions(row.Oracle)
	if err != nil {
		return jsonx.Value{}, err
	}
	receipt, err := regressionReceipt(row, checks, artifact)
	if err != nil {
		return jsonx.Value{}, err
	}
	result, err := regressionChild(h, row.Oracle, artifact)
	if err != nil {
		return jsonx.Value{}, err
	}
	for _, key := range []string{"tests", "failed"} {
		v, _ := receipt.Get(key)
		v2, _ := result.Get(key)
		if !evalJSONEqual(v, v2) {
			return jsonx.Value{}, UsageError{Message: "ValueError"}
		}
	}
	return receipt, nil
}

func failureLoad(db int, id string) (RegressionRecord, string, error) {
	stmt, err := prepareBound(db, "SELECT e.project,e.artifact,t.oracle,t.baseline,t.producer,t.red,t.green,t.verifier_sha,e.fingerprint\n        FROM tasks t JOIN events e ON e.id=t.id WHERE t.id=?", []Param{ParamText{id}})
	if err != nil {
		return RegressionRecord{}, "", err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return RegressionRecord{}, "", err
	}
	if !v {
		return RegressionRecord{}, "", UsageError{Message: "ValueError"}
	}
	row := RegressionRecord{
		ID:       id,
		Project:  columnText(stmt, 0),
		Original: columnText(stmt, 1),
		Oracle:   columnText(stmt, 2),
		Baseline: columnText(stmt, 3),
		Producer: columnText(stmt, 4),
		Red:      columnText(stmt, 5),
		Green:    columnText(stmt, 6),
	}
	if !(row.Red == "") && columnText(stmt, 7) != regressionV1 {
		return RegressionRecord{}, "", UsageError{Message: "ValueError"}
	}
	return row, columnText(stmt, 8), nil
}

type FailureInput struct {
	Artifact  string
	LiveStore string
}

func failureObservation(h *Host, row RegressionRecord, input FailureInput) (string, error) {
	path := input.Artifact
	if !(input.LiveStore == "") {
		if !(path == "") {
			return "", UsageError{Message: "ValueError"}
		}
		v, err := producerObserve(h, row, input.LiveStore)
		if err != nil {
			return "", err
		}
		return v, nil
	}
	if !(row.Producer == "") {
		return "", UsageError{Message: "ValueError"}
	}
	if path == "" {
		if row.Baseline == "" {
			return row.Original, nil
		}
		return row.Baseline, nil
	}
	v, err := transferFile(h, path, 1048576)
	if err != nil {
		return "", err
	}
	return regressionJSON(v), nil
}

func failureConfirm(h *Host, db int, id, oracle string, input FailureInput) (jsonx.Value, error) {
	row, fingerprint, err := failureLoad(db, id)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !(row.Red == "") {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	v, err := transferFile(h, oracle, 1048576)
	if err != nil {
		return jsonx.Value{}, err
	}
	row.Oracle = regressionJSON(v)
	baseline, err := failureObservation(h, row, input)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := failureObservation(h, row, input)
	if err != nil {
		return jsonx.Value{}, err
	}
	if baseline != v2 {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	red, err := regressionChecked(h, row, baseline)
	if err != nil {
		return jsonx.Value{}, err
	}
	v3, err := outcomeJudgeStrings(red, "failed")
	if err != nil {
		return jsonx.Value{}, err
	}
	ok := len(v3) == 0
	if !ok {
		v4, err := regressionChecked(h, row, baseline)
		if err != nil {
			return jsonx.Value{}, err
		}
		ok = !rt.Equal(red, v4)
	}
	if ok {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	if err := executeBound(db, "UPDATE tasks SET oracle=?,verifier_sha=?,baseline=?,red=? WHERE id=? AND red IS NULL", []Param{ParamText{row.Oracle}, ParamText{regressionV1}, ParamText{baseline}, ParamText{regressionJSON(red)}, ParamText{id}}); err != nil {
		return jsonx.Value{}, err
	}
	if err := executeBound(db, "INSERT INTO counterexamples VALUES (?,?,?,?)", []Param{ParamText{id}, ParamText{fingerprint}, ParamText{regressionHash(baseline)}, ParamText{regressionHash(row.Oracle)}}); err != nil {
		return jsonx.Value{}, err
	}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "task", B: cockpitStr(id)}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "red", B: red}
	var v5 string
	if input.LiveStore == "" {
		v5 = "artifact-contract"
	} else {
		v5 = "live-artifact-contract"
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v6, v7, rt.Tuple2[string, jsonx.Value]{A: "coverage", B: cockpitStr(v5)}}), nil
}

func failureReplay(h *Host, db int, id string, input FailureInput) (jsonx.Value, error) {
	row, _, err := failureLoad(db, id)
	if err != nil {
		return jsonx.Value{}, err
	}
	if row.Red == "" {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	red, err := regressionChecked(h, row, row.Baseline)
	if err != nil {
		return jsonx.Value{}, err
	}
	if regressionJSON(red) != row.Red {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	artifact, err := failureObservation(h, row, input)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := failureObservation(h, row, input)
	if err != nil {
		return jsonx.Value{}, err
	}
	if artifact != v {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	current, err := regressionChecked(h, row, artifact)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := regressionChecked(h, row, artifact)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !rt.Equal(current, v2) {
		return jsonx.Value{}, UsageError{Message: "ValueError"}
	}
	v3, err := outcomeJudgeStrings(current, "failed")
	if err != nil {
		return jsonx.Value{}, err
	}
	passed := len(v3) == 0
	if passed {
		if err := executeBound(db, "UPDATE tasks SET green=? WHERE id=?", []Param{ParamText{regressionJSON(current)}, ParamText{id}}); err != nil {
			return jsonx.Value{}, err
		}
	}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "task", B: cockpitStr(id)}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "passed", B: jsonx.Bool(passed)}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "red", B: red}
	v8 := rt.Tuple2[string, jsonx.Value]{A: "current", B: current}
	var v4 string
	if input.LiveStore == "" {
		v4 = "artifact-contract"
	} else {
		v4 = "live-artifact-contract"
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v5, v6, v7, v8, rt.Tuple2[string, jsonx.Value]{A: "coverage", B: cockpitStr(v4)}}), nil
}
