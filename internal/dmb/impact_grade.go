package dmb

import (
	"encoding/hex"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func impactBadComponent(name string) bool {
	return name == "" || name == "." || name == ".." || strings.Contains(name, "/") || strings.Contains(name, "\x00") || sys.Target() == sys.Windows && (strings.Contains(name, "\\") || strings.Contains(name, ":") || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " "))
}

func impactEvidenceDirectory(h *Host, root, relative string) (string, error) {
	var rel string
	if sys.Target() == sys.Windows {
		rel = rt.Replace(relative, "\\", "/")
	} else {
		rel = relative
	}
	var parts []string
	for _, part := range rt.Split(rel, "/") {
		if !(part == "") && part != "." {
			parts = append(parts, part)
		}
	}
	if !strings.HasPrefix(rel, ".scratch/") || len(parts) < 2 {
		return "", UsageError{Message: "expected a repository-relative scratch evidence directory"}
	}
	folder := root
	for _, name := range parts {
		if impactBadComponent(name) {
			return "", UsageError{Message: "invalid evidence path component"}
		}
		folder = nativeJoin(folder, name)
		info, err := h.Fs.Lstat(folder)
		if err != nil {
			failure := err.(sys.IoError)
			return "", UsageError{Message: "reading evidence directory: " + gateMapError(failure.Kind)}
		}
		if info.Kind != sys.KindDir {
			return "", UsageError{Message: "evidence directory must not redirect"}
		}
	}
	return folder, nil
}

func impactReadArtifact(h *Host, folder, name string) (*[]byte, error) {
	if impactBadComponent(name) {
		return nil, UsageError{Message: "invalid evidence path component"}
	}
	path := nativeJoin(folder, name)
	info, err := h.Fs.Lstat(path)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			return nil, nil
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return nil, UsageError{Message: "reading " + name + ": " + gateMapError(failure2.Kind)}
		}
	}
	if info.Kind != sys.KindFile {
		return nil, UsageError{Message: name + " must be a regular evidence file"}
	}
	data, err := h.Fs.Read(path)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: "reading " + name + ": " + gateMapError(failure.Kind)}
	}
	return new(data), nil
}

func impactReadObject(h *Host, folder, name string) (*jsonx.Value, error) {
	v, err := impactReadArtifact(h, folder, name)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, nil
	}
	raw, err := rt.Text(*v)
	if err != nil {
		return nil, UsageError{Message: "invalid UTF-8"}
	}
	obj, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return nil, UsageError{Message: guardJSONError(raw, bad)}
	}
	if !obj.IsObject() {
		return nil, UsageError{Message: "expected an object in " + name}
	}
	return new(obj), nil
}

func impactEffort(h *Host, folder, id string, row jsonx.Value) (*jsonx.Value, error) {
	v, err := impactReadObject(h, folder, "effort.json")
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, nil
	}
	manifest := hookString(*v, "manifest")
	if manifest == nil || !rt.Equal(manifest, hookString(row, "manifest")) || !rt.Equal(hookString(*v, "attempt"), new(id)) {
		return nil, UsageError{Message: "effort identity changed"}
	}
	fields := decisionFields(*v)
	fields.Remove("manifest")
	fields.Remove("attempt")
	return new(rulesObj(fields)), nil
}

func impactContains(row, expected jsonx.Value) bool {
	for _, key := range ompKeys(expected) {
		value, ok := row.Get(key)
		if !ok {
			return false
		}
		v, _ := expected.Get(key)
		if !evalJSONEqual(v, value) {
			return false
		}
	}
	return true
}

func impactReadAttempt(h *Host, root, relative string, oracles rt.Map[string, string]) (jsonx.Value, *jsonx.Value, error) {
	folder, err := impactEvidenceDirectory(h, root, relative)
	if err != nil {
		return jsonx.Value{}, nil, err
	}
	id, err := rt.FileNameIn(rt.HostFlavor(), folder)
	if err != nil {
		return jsonx.Value{}, nil, UsageError{Message: "invalid attempt directory"}
	}
	v, err := impactReadObject(h, folder, "started.json")
	if err != nil {
		return jsonx.Value{}, nil, err
	}
	if v == nil {
		return jsonx.Value{}, nil, UsageError{Message: "missing started.json"}
	}
	if !rt.Equal(hookString(*v, "attempt"), new(id)) {
		return jsonx.Value{}, nil, UsageError{Message: "attempt directory changed"}
	}
	v2, err := impactReadObject(h, folder, "result.json")
	if err != nil {
		return jsonx.Value{}, nil, err
	}
	if v2 == nil {
		effort, err := impactEffort(h, folder, id, *v)
		if err != nil {
			return jsonx.Value{}, nil, err
		}
		return tourPut(*v, "status", cockpitStr("abandoned")), effort, nil
	}
	if !impactContains(*v2, *v) {
		return jsonx.Value{}, nil, UsageError{Message: "attempt identity changed"}
	}
	subject := boardDisplay(*v2, "status", "")
	switch subject {
	case "passed", "failed":
		found := hookString(*v2, "task")
		if found == nil {
			return jsonx.Value{}, nil, UsageError{Message: "missing attempt oracle"}
		}
		oracle, ok := oracles.Get(*found)
		if !ok {
			return jsonx.Value{}, nil, UsageError{Message: "missing attempt oracle"}
		}
		v3, _ := v2.Get("verifier_exit")
		found2 := v3.AsInt64()
		if found2 == nil {
			return jsonx.Value{}, nil, UsageError{Message: "invalid verifier exit"}
		}
		v4, err := impactReadArtifact(h, folder, "verification.tap")
		if err != nil {
			return jsonx.Value{}, nil, err
		}
		if v4 == nil {
			return jsonx.Value{}, nil, UsageError{Message: "missing verification.tap"}
		}
		stdout, err := rt.Text(*v4)
		if err != nil {
			return jsonx.Value{}, nil, UsageError{Message: "invalid UTF-8"}
		}
		if !impactContains(*v2, impactVerify(oracle, OutcomeTap{Code: *found2, Stdout: stdout})) {
			return jsonx.Value{}, nil, UsageError{Message: "altered verifier output"}
		}
	case "blocked", "error", "contaminated", "model_drift":
	default:
		return jsonx.Value{}, nil, UsageError{Message: "invalid stored attempt status"}
	}
	effort2, err := impactEffort(h, folder, id, *v2)
	if err != nil {
		return jsonx.Value{}, nil, err
	}
	return *v2, effort2, nil
}

func impactSkipSpace(text string, start int) int {
	pos := start
	for pos < len(text) {
		ch := rt.DecodeCharBounded(text, pos, len(text))
		if !rt.IsSpace(ch.C) && (ch.C < 28 || ch.C > 31) {
			break
		}
		pos += ch.Len
	}
	return pos
}

func impactExpected(oracle string) []string {
	var names []string
	offset := 0
	for _, line := range rt.Split(oracle, "\n") {
		start := offset + impactSkipSpace(line, 0)
		offset += len(line) + 1
		if !strings.HasPrefix(oracle[start:len(oracle)], "test(") || start >= offset-1 {
			continue
		}
		quote := impactSkipSpace(oracle, start+5)
		if quote == len(oracle) || oracle[quote] != 39 && oracle[quote] != 34 {
			continue
		}
		pos := quote + 1
		for pos < len(oracle) && oracle[pos] != 39 && oracle[pos] != 34 && oracle[pos] != 10 {
			pos++
		}
		if pos == quote+1 || pos == len(oracle) || oracle[pos] == 10 {
			continue
		}
		comma := impactSkipSpace(oracle, pos+1)
		if comma < len(oracle) && oracle[comma] == 44 {
			names = append(names, oracle[quote+1:pos])
		}
	}
	rt.Sort(names)
	return names
}

func impactNames(report jsonx.Value) []string {
	var names []string
	for _, row := range rulesRows(report, "results") {
		names = append(names, boardDisplay(row, "name", ""))
	}
	rt.Sort(names)
	return names
}

func impactVerify(oracle string, tap OutcomeTap) jsonx.Value {
	report := outcomeParse(tap.Stdout, tap.Code)
	expected := impactExpected(oracle)
	names := impactNames(report)
	ok2 := mcpBool(report, "valid") && len(expected) >= 2 && rt.Equal(names, expected)
	if ok2 {
		v, _ := report.Get("pass")
		ok2 = rt.Equal(v.AsInt(), new(len(expected)))
	}
	accepted := ok2
	digest := hex.EncodeToString(rt.SHA256([]byte(jsonx.Encode(tap.Stdout))))
	var v2 string
	if accepted {
		v2 = "passed"
	} else {
		v2 = "failed"
	}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr(v2)}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "oracle_passed", B: jsonx.Bool(accepted)}
	v3, err := jsonx.Parse(jsonx.Encode(names))
	if err != nil {
		v3 = jsonx.Value{}
	}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "observed", B: v3}
	v6, _ := report.Get("exit")
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v4, v5, v7, rt.Tuple2[string, jsonx.Value]{A: "verifier_exit", B: v6}, rt.Tuple2[string, jsonx.Value]{A: "tap_sha256", B: cockpitStr(digest)}})
}

func impactCheckedControl(tap OutcomeTap, expected []string) (rt.Map[string, bool], error) {
	report := outcomeParse(tap.Stdout, 0)
	var byName rt.Map[string, bool]
	passed := true
	executed := true
	for _, row := range rulesRows(report, "results") {
		ok := mcpBool(row, "ok")
		passed = passed && ok
		executed = executed && mcpBool(row, "executed")
		byName.Insert(boardDisplay(row, "name", ""), ok)
	}
	if !mcpBool(report, "valid") || tap.Code != 0 && tap.Code != 1 || !rt.Equal(impactNames(report), expected) || !executed || tap.Code == 0 != passed {
		return rt.Map[string, bool]{}, UsageError{Message: "incomplete, malformed or inconsistent control"}
	}
	return byName, nil
}

func impactControl(oracle string, original, reference OutcomeTap) (jsonx.Value, error) {
	expected := impactExpected(oracle)
	var maintenance []string
	var repair []string
	var unique rt.Set[string]
	for _, name := range expected {
		unique.Insert(name)
		if strings.HasSuffix(name, " preserves existing behavior") {
			maintenance = append(maintenance, name)
		}
		if strings.HasSuffix(name, " meets requested behavior") {
			repair = append(repair, name)
		}
	}
	if len(maintenance) == 0 || len(repair) == 0 || unique.Len() != len(expected) {
		return jsonx.Value{}, UsageError{Message: "oracle requires unique named maintenance and repair tests"}
	}
	before, err := impactCheckedControl(original, expected)
	if err != nil {
		return jsonx.Value{}, err
	}
	after, err := impactCheckedControl(reference, expected)
	if err != nil {
		return jsonx.Value{}, err
	}
	repairFailed := false
	maintenanceOK := true
	for _, name2 := range repair {
		v, _ := before.Get(name2)
		if !v {
			repairFailed = true
		}
	}
	for _, name3 := range maintenance {
		v, _ := before.Get(name3)
		if !v {
			maintenanceOK = false
		}
	}
	if !maintenanceOK || !repairFailed {
		return jsonx.Value{}, UsageError{Message: "original must pass maintenance and fail repair"}
	}
	for _, name4 := range expected {
		v, _ := after.Get(name4)
		if !v {
			return jsonx.Value{}, UsageError{Message: "reference must pass all checks"}
		}
	}
	v, err := jsonx.Parse(jsonx.Encode(maintenance))
	if err != nil {
		v = jsonx.Value{}
	}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "maintenance", B: v}
	v2, err := jsonx.Parse(jsonx.Encode(repair))
	if err != nil {
		v2 = jsonx.Value{}
	}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "repair", B: v2}
	v4, err := jsonx.Parse(jsonx.Encode(before))
	if err != nil {
		v4 = jsonx.Value{}
	}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "original", B: v4}
	v6, err := jsonx.Parse(jsonx.Encode(after))
	if err != nil {
		v6 = jsonx.Value{}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v3, v5, v7, rt.Tuple2[string, jsonx.Value]{A: "reference", B: v6}}), nil
}

type ImpactFolders struct {
	Folders []string               `json:"folders,required"`
	Oracles rt.Map[string, string] `json:"oracles,required"`
}

func impactTap(packet jsonx.Value, key string) (OutcomeTap, error) {
	v, ok := packet.Get(key)
	if !ok {
		return OutcomeTap{}, UsageError{Message: "missing field " + key}
	}
	raw := v.Encode()
	v2, err := jsonx.Decode[OutcomeTap](raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return OutcomeTap{}, UsageError{Message: guardJSONError(raw, bad)}
	}
	return v2, nil
}

func impactGrade(h *Host, root string, packet jsonx.Value) (jsonx.Value, error) {
	action := boardDisplay(packet, "action", "")
	if action == "read_attempts" {
		raw := packet.Encode()
		request, err := jsonx.Decode[ImpactFolders](raw)
		if err != nil {
			bad := err.(jsonx.Bad)
			return jsonx.Value{}, UsageError{Message: guardJSONError(raw, bad)}
		}
		base := wsReal(h, root)
		var pairs []jsonx.Value
		for _, folder := range request.Folders {
			row, effort, err := impactReadAttempt(h, base, folder, request.Oracles)
			if err != nil {
				return jsonx.Value{}, err
			}
			found := effort
			if found == nil {
				found = new(jsonx.Value{})
			}
			pairs = append(pairs, tourRows([]jsonx.Value{row, *found}))
		}
		return tourRows(pairs), nil
	}
	if action != "grade" && action != "control" {
		return jsonx.Value{}, UsageError{Message: "invalid impact action"}
	}
	found := hookString(packet, "oracle")
	if found == nil {
		return jsonx.Value{}, UsageError{Message: "missing oracle"}
	}
	if action == "grade" {
		v, err := impactTap(packet, "tap")
		if err != nil {
			return jsonx.Value{}, err
		}
		return impactVerify(*found, v), nil
	}
	v2, err := impactTap(packet, "original")
	if err != nil {
		return jsonx.Value{}, err
	}
	v3, err := impactTap(packet, "reference")
	if err != nil {
		return jsonx.Value{}, err
	}
	v4, err := impactControl(*found, v2, v3)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v4, nil
}
