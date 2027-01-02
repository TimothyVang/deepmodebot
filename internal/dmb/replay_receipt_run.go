package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func replayDeliver(h *Host, root string, args []string, binding, oracle jsonx.Value) (jsonx.Value, string, error) {
	if len(args) != 6 {
		return jsonx.Value{}, "", UsageError{Message: replayBindingArgs}
	}
	timeout, err := rt.ParseCount(args[5])
	if err != nil {
		return jsonx.Value{}, "", UsageError{Message: "invalid replay timeout"}
	}
	v2 := args[1]
	v3 := args[0] + "/hidden"
	v4 := args[4]
	var v *jsonx.Value
	if oracle.IsNull() {
		v = nil
	} else {
		v = new(oracle)
	}
	v5, err := replayText(binding, "candidate")
	if err != nil {
		return jsonx.Value{}, "", err
	}
	v7 := new(v5)
	v6, err := replayText(binding, "oracle")
	if err != nil {
		return jsonx.Value{}, "", err
	}
	attempt := ReplayAttempt{Candidate: v2, Oracle: v3, Image: v4, Timeout: timeout, Frozen: v, CandidateDigest: v7, OracleDigest: new(v6)}
	result, err := replayRunAttempt(h, root, attempt, false)
	if err != nil {
		return jsonx.Value{}, "", err
	}
	v8, _ := result.Get("timed_out")
	if rt.Equal(v8.AsBool(), new(true)) {
		return jsonx.Value{}, "", UsageError{Message: "isolated execution timed out"}
	}
	errorValue := UsageError{Message: "invalid replay attempt result"}
	if !result.IsList() {
		return jsonx.Value{}, "", errorValue
	}
	items := result.Items()
	if len(items) != 2 {
		return jsonx.Value{}, "", errorValue
	}
	found := items[1].AsString()
	if found == nil {
		return jsonx.Value{}, "", errorValue
	}
	stdout := *found
	return items[0], stdout, nil
}

func replaySeal(h *Host, root string, args []string) (jsonx.Value, error) {
	if len(args) != 7 {
		return jsonx.Value{}, UsageError{Message: replayBindingArgs + " RECEIPT"}
	}
	path, err := workflowInside(h, root, args[6])
	if err != nil {
		return jsonx.Value{}, err
	}
	v, _ := h.Fs.Exists(path)
	if v {
		return jsonx.Value{}, UsageError{Message: "receipt already exists: " + path}
	}
	v2, err := outcomeLocalImage(h, root, []string{args[4]})
	if err != nil {
		return jsonx.Value{}, err
	}
	image := rt.Trim(v2)
	inputs := []string{args[0], args[1], args[2], args[3], image, args[5]}
	binding, oracle, measurement, err := replayBindingData(h, root, inputs)
	if err != nil {
		return jsonx.Value{}, err
	}
	expected, err := replaySavedVerdict(measurement, !oracle.IsNull())
	if err != nil {
		return jsonx.Value{}, err
	}
	actual, stdout, err := replayDeliver(h, root, inputs, binding, oracle)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !evalJSONEqual(expected, actual) {
		return jsonx.Value{}, UsageError{Message: "saved verdict mismatch: saved=" + orderedJSON(expected) + ", executed=" + orderedJSON(actual)}
	}
	after, _, _, err := replayBindingData(h, root, inputs)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !evalJSONEqual(binding, after) {
		return jsonx.Value{}, UsageError{Message: "inputs changed during sealing"}
	}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "schema", B: cockpitNum(1)}
	v3, err := workflowInside(h, root, args[0])
	if err != nil {
		return jsonx.Value{}, err
	}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "task", B: cockpitStr(v3)}
	v5, err := workflowInside(h, root, args[1])
	if err != nil {
		return jsonx.Value{}, err
	}
	v8 := rt.Tuple2[string, jsonx.Value]{A: "candidate", B: cockpitStr(v5)}
	v7, err := workflowInside(h, root, args[2])
	if err != nil {
		return jsonx.Value{}, err
	}
	record := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v4, v6, v8, rt.Tuple2[string, jsonx.Value]{A: "measurements", B: cockpitStr(v7)}, rt.Tuple2[string, jsonx.Value]{A: "attempt", B: cockpitStr(args[3])}, rt.Tuple2[string, jsonx.Value]{A: "binding", B: binding}, rt.Tuple2[string, jsonx.Value]{A: "verdict", B: actual}, rt.Tuple2[string, jsonx.Value]{A: "stdout", B: cockpitStr(stdout)}})
	if err := replayWriteReceipt(h, path, record); err != nil {
		return jsonx.Value{}, err
	}
	return actual, nil
}

func replayInputs(h *Host, root string, record, binding jsonx.Value) ([]string, error) {
	var inputs []string
	for _, key := range []string{"task", "candidate", "measurements"} {
		v, err := replayText(record, key)
		if err != nil {
			return nil, err
		}
		v2, err := replayRelative(h, root, v)
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, v2)
	}
	v, err := replayText(record, "attempt")
	if err != nil {
		return nil, err
	}
	inputs = append(inputs, v)
	v2, err := replayText(binding, "image")
	if err != nil {
		return nil, err
	}
	inputs = append(inputs, v2)
	v3, _ := binding.Get("timeout")
	found := v3.AsInt()
	if found == nil {
		return nil, UsageError{Message: "missing replay timeout"}
	}
	timeout := *found
	inputs = append(inputs, strconv.Itoa(timeout))
	return inputs, nil
}

func replayCommand(h *Host, root string, args []string) (jsonx.Value, error) {
	if len(args) != 1 {
		return jsonx.Value{}, UsageError{Message: "expected RECEIPT"}
	}
	v, err := workflowInside(h, root, args[0])
	if err != nil {
		return jsonx.Value{}, err
	}
	record, err := replayReadReceipt(h, v)
	if err != nil {
		return jsonx.Value{}, err
	}
	binding, _ := record.Get("binding")
	inputs, err := replayInputs(h, root, record, binding)
	if err != nil {
		return jsonx.Value{}, err
	}
	captured, oracle, _, err := replayBindingData(h, root, inputs)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !evalJSONEqual(binding, captured) {
		return jsonx.Value{}, UsageError{Message: "replay inputs changed"}
	}
	actual, stdout, err := replayDeliver(h, root, inputs, binding, oracle)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, _ := record.Get("verdict")
	if !evalJSONEqual(actual, v2) || !rt.Equal(hookString(record, "output"), new(replayHashOutput(stdout))) {
		return jsonx.Value{}, UsageError{Message: "reexecuted verdict or output mismatch"}
	}
	after, _, _, err := replayBindingData(h, root, inputs)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !evalJSONEqual(binding, after) {
		return jsonx.Value{}, UsageError{Message: "inputs changed during replay"}
	}
	return actual, nil
}
