package dmb

import (
	"math"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func rvBlockers(previous, binding jsonx.Value, findings, resolutions []jsonx.Value) ([]jsonx.Value, error) {
	open, err := rvOptional(previous, "open_blockers")
	if err != nil {
		return nil, err
	}
	for _, finding := range findings {
		if ciIn([]string{"P0", "P1"}, boardDisplay(finding, "severity", "")) {
			open = append(open, finding)
		}
	}
	var keys []string
	var blockers rt.Map[string, jsonx.Value]
	for _, item := range open {
		if !item.IsObject() {
			return nil, UsageError{Message: "invalid open blocker"}
		}
		id := reviewScoreDigest(item)
		if !blockers.Has(id) {
			keys = append(keys, id)
		}
		blockers.Insert(id, item)
	}
	for _, receipt := range resolutions {
		base, _ := receipt.Get("base")
		head, _ := receipt.Get("head")
		v, err := rvVerifiedStatus(receipt)
		if err != nil {
			return nil, err
		}
		ok5 := v != "fixed"
		if !ok5 {
			v4 := base.Encode()
			v2, _ := previous.Get("binding")
			v3, _ := v2.Get("head")
			ok5 = v4 != v3.Encode()
		}
		ok7 := ok5
		if !ok7 {
			v6 := head.Encode()
			v5, _ := binding.Get("head")
			ok7 = v6 != v5.Encode()
		}
		if ok7 || !rvHexID(base, []int32{40, 64}) || !rvHexID(head, []int32{40, 64}) {
			return nil, UsageError{Message: "resolution must prove a fixed blocker between the previous and current heads"}
		}
		if blockers.Remove(boardDisplay(receipt, "finding_sha256", "")) == nil {
			return nil, UsageError{Message: "resolution refers to an unknown blocker"}
		}
	}
	var result []jsonx.Value
	for _, id := range keys {
		v, v2 := blockers.Get(id)
		if result2 := rt.TryOK(v, v2, rt.NotFound{}); result2.Err == nil {
			result = append(result, result2.Value)
		}
	}
	return result, nil
}

func rvRound(input jsonx.Value, key string, fallback int, message string) (int, error) {
	value, ok := input.Get(key)
	if !ok {
		return fallback, nil
	}
	if !evalInteger(value) {
		return 0, UsageError{Message: message}
	}
	found := value.AsInt()
	if found == nil {
		return 0, UsageError{Message: message}
	}
	return *found, nil
}

func rvConvergence(packet jsonx.Value) (jsonx.Value, error) {
	previous, _ := packet.Get("previous")
	binding, _ := packet.Get("binding")
	v, _ := packet.Get("findings")
	findings, err := rvArray(v, "findings")
	if err != nil {
		return jsonx.Value{}, err
	}
	invalid := "invalid convergence inputs"
	if !previous.IsObject() || !binding.IsObject() {
		return jsonx.Value{}, UsageError{Message: invalid}
	}
	for _, item := range findings {
		if !item.IsObject() {
			return jsonx.Value{}, UsageError{Message: invalid}
		}
	}
	maxError := "max_rounds must be a positive integer"
	limit, err := rvRound(packet, "max_rounds", 3, maxError)
	if err != nil {
		return jsonx.Value{}, err
	}
	if limit == 0 {
		return jsonx.Value{}, UsageError{Message: maxError}
	}
	count, err := rvRound(previous, "round", 0, "invalid previous review round")
	if err != nil {
		return jsonx.Value{}, err
	}
	if count == math.MaxInt {
		return jsonx.Value{}, UsageError{Message: "invalid previous review round"}
	}
	round := count + 1
	var scope rt.Set[string]
	v2, _ := packet.Get("scope")
	v3, err := rvArray(v2, "scope")
	if err != nil {
		return jsonx.Value{}, err
	}
	for _, value := range v3 {
		v4, err := rvText(value, "scope path")
		if err != nil {
			return jsonx.Value{}, err
		}
		v5, err := rvPortable(v4)
		if err != nil {
			return jsonx.Value{}, err
		}
		scope.Insert(v5)
	}
	var creep []string
	v4, err := rvOptional(binding, "changed_paths")
	if err != nil {
		return jsonx.Value{}, err
	}
	for _, value2 := range v4 {
		v5, err := rvText(value2, "changed path")
		if err != nil {
			return jsonx.Value{}, err
		}
		path, err := rvPortable(v5)
		if err != nil {
			return jsonx.Value{}, err
		}
		if !scope.Has(path) {
			scope.Insert(path)
			creep = append(creep, path)
		}
	}
	rt.Sort(creep)
	v5, _ := packet.Get("resolutions")
	v6, err := rvArray(v5, "resolutions")
	if err != nil {
		return jsonx.Value{}, err
	}
	blockers, err := rvBlockers(previous, binding, findings, v6)
	if err != nil {
		return jsonx.Value{}, err
	}
	v7, ok6 := previous.Get("binding")
	if !ok6 {
		v7 = cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	review, err := rvIncrementalReview(v7, binding, []jsonx.Value{})
	if err != nil {
		return jsonx.Value{}, err
	}
	converged := len(creep) == 0 && len(blockers) == 0 && len(findings) == 0 && boardDisplay(review, "mode", "") == "reuse"
	var status string
	if !(len(creep) == 0) {
		status = "scope_creep"
	} else if converged {
		status = "converged"
	} else if round > limit {
		status = "exhausted"
	} else {
		status = "continue"
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "schema", B: cockpitNum(1)}, rt.Tuple2[string, jsonx.Value]{A: "binding", B: binding}, rt.Tuple2[string, jsonx.Value]{A: "round", B: cockpitNum(round)}, rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr(status)}, rt.Tuple2[string, jsonx.Value]{A: "converged", B: jsonx.Bool(converged)}, rt.Tuple2[string, jsonx.Value]{A: "open_blockers", B: tourRows(blockers)}, rt.Tuple2[string, jsonx.Value]{A: "scope_creep", B: modelList(creep)}, rt.Tuple2[string, jsonx.Value]{A: "review", B: review}}), nil
}

func rvRereview(h *Host, root string, args []string) (jsonx.Value, error) {
	if len(args) == 1 && args[0] == "--stdin" {
		v, err := rvStdin(h)
		if err != nil {
			return jsonx.Value{}, err
		}
		v2, err := rvParseIncremental(v)
		if err != nil {
			return jsonx.Value{}, err
		}
		v3, err := rvConvergence(v2)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v3, nil
	}
	var flags rt.Map[string, string]
	var scope []string
	var receipts []string
	for i := range len(args) / 2 {
		flag := args[i*2]
		value := args[i*2+1]
		if flag == "--scope" {
			scope = append(scope, value)
		} else if flag == "--resolution" {
			receipts = append(receipts, value)
		} else if ciIn([]string{"--previous", "--binding", "--findings", "--max-rounds", "--out"}, flag) {
			if flags.Has(flag) {
				return jsonx.Value{}, UsageError{Message: "repeated argument: " + flag}
			}
			flags.Insert(flag, value)
		} else {
			return jsonx.Value{}, UsageError{Message: "unexpected argument: " + flag}
		}
	}
	if len(args)%2 != 0 || len(scope) == 0 {
		return jsonx.Value{}, UsageError{Message: "expected option-value pairs and at least one --scope PATH"}
	}
	v, ok := flags.Get("--max-rounds")
	if !ok {
		v = "3"
	}
	limit, err := rt.ParseCount(v)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "max_rounds must be a positive integer"}
	}
	var resolutions []jsonx.Value
	for _, path := range receipts {
		v2, err := wfRead(h, nativeJoin(root, path))
		if err != nil {
			return jsonx.Value{}, err
		}
		v3, err := rvParseIncremental(v2)
		if err != nil {
			return jsonx.Value{}, err
		}
		resolutions = append(resolutions, v3)
	}
	packet := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "scope", B: modelList(scope)}, rt.Tuple2[string, jsonx.Value]{A: "resolutions", B: tourRows(resolutions)}, rt.Tuple2[string, jsonx.Value]{A: "max_rounds", B: cockpitNum(limit)}})
	for _, key := range []string{"previous", "binding", "findings"} {
		path2, ok2 := flags.Get("--" + key)
		if !ok2 {
			return jsonx.Value{}, UsageError{Message: "--" + key + " FILE is required"}
		}
		v2, err := wfRead(h, nativeJoin(root, path2))
		if err != nil {
			return jsonx.Value{}, err
		}
		v3, err := rvParseIncremental(v2)
		if err != nil {
			return jsonx.Value{}, err
		}
		packet = tourPut(packet, key, v3)
	}
	result, err := rvConvergence(packet)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, v3 := flags.Get("--out")
	if result2 := rt.TryOK(v2, v3, rt.NotFound{}); result2.Err == nil {
		if err := rvEvidence(h, root, result2.Value, result); err != nil {
			return jsonx.Value{}, err
		}
	}
	return result, nil
}
