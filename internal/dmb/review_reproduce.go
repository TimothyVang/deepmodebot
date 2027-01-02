package dmb

import (
	"encoding/hex"
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const rvReproHelp string = "Usage: dmb verify-control review-reproduce RUN --repo DIR --plan FILE --approve-sha256 HASH [--timeout SECONDS] [--verifier FILE --verifier-approve-sha256 HASH] [--out FILE]\n"

const rvReproMax int = 16777216

const rvReproStream int = 65536

const rvReproTimeout string = "reproduction deadline exceeded"

type RvReproInput struct {
	Repo     string
	Receipt  jsonx.Value
	Verifier *[]byte
	Timeout  int
	Output   *string
}

func rvReproOptions(args []string) (string, rt.Map[string, string], error) {
	var flags rt.Map[string, string]
	var run *string
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		if !strings.HasPrefix(arg, "--") {
			if run != nil {
				return "", rt.Map[string, string]{}, UsageError{Message: "unrecognized arguments: " + arg}
			}
			run = new(arg)
			continue
		}
		mark, ok := rt.Find(arg, "=")
		if !ok {
			mark = len(arg)
		}
		flag := arg[:mark]
		if !ciIn([]string{"--repo", "--plan", "--approve-sha256", "--timeout", "--verifier", "--verifier-approve-sha256", "--out"}, flag) {
			return "", rt.Map[string, string]{}, UsageError{Message: "unrecognized arguments: " + flag}
		}
		if mark < len(arg) {
			flags.Insert(flag, arg[mark+1:])
			continue
		}
		if i == len(args) || strings.HasPrefix(args[i], "--") {
			return "", rt.Map[string, string]{}, UsageError{Message: flag + ": expected an argument"}
		}
		flags.Insert(flag, args[i])
		i++
	}
	if run == nil {
		return "", rt.Map[string, string]{}, UsageError{Message: "expected a review run file"}
	}
	return *run, flags, nil
}

func rvApprovedPlan(plan jsonx.Value, approval string, record jsonx.Value) (rt.Map[string, jsonx.Value], error) {
	if reviewScoreDigest(plan) != approval {
		return rt.Map[string, jsonx.Value]{}, UsageError{Message: "operator approval must equal the canonical plan SHA-256"}
	}
	commands := rulesRows(plan, "commands")
	for _, command := range commands {
		switch boardDisplay(command, "type", "") {
		case "blood_compiles", "python_compiles":
			return rt.Map[string, jsonx.Value]{}, UsageError{Message: "use go_compiles with a standalone Go source"}
		}
	}
	ok2 := !e2eFields(plan, []string{"schema", "case_id", "finding_sha256", "base", "head", "commands"})
	if !ok2 {
		v, _ := plan.Get("schema")
		ok2 = v.Encode() != "1"
	}
	if ok2 || len(commands) == 0 || len(commands) > 100 {
		return rt.Map[string, jsonx.Value]{}, UsageError{Message: "invalid typed reproduction plan"}
	}
	id := boardDisplay(plan, "case_id", "")
	if rt.Trim(id) == "" {
		return rt.Map[string, jsonx.Value]{}, UsageError{Message: "invalid case identity"}
	}
	digest := boardDisplay(plan, "finding_sha256", "")
	count := 0
	for _, row := range rulesRows(record, "results") {
		if boardDisplay(row, "status", "") != "valid" || boardDisplay(row, "case_id", "") != id {
			continue
		}
		for _, finding := range rulesRows(row, "findings") {
			if reviewScoreDigest(finding) == digest {
				count++
			}
		}
	}
	if count != 1 {
		return rt.Map[string, jsonx.Value]{}, UsageError{Message: "plan must bind exactly one valid existing review finding"}
	}
	if err := rvReliabilityReceiptBinding(record, plan, id); err != nil {
		return rt.Map[string, jsonx.Value]{}, err
	}
	fields := decisionFields(plan)
	fields.Insert("plan_sha256", cockpitStr(approval))
	fields.Insert("base_outcomes", tourRows([]jsonx.Value{}))
	fields.Insert("head_outcomes", tourRows([]jsonx.Value{}))
	fields.Insert("status", cockpitStr("blocked"))
	fields.Insert("actionable", jsonx.Bool(false))
	fields.Insert("blocker", jsonx.Value{})
	return fields, nil
}

func rvAuthorizedScript(h *Host, repo string, verifier jsonx.Value) (*[]byte, error) {
	if verifier.IsNull() {
		return nil, nil
	}
	found := hookString(verifier, "script")
	if found == nil {
		return nil, UsageError{Message: "missing authorized script"}
	}
	path := *found
	outside := UsageError{Message: "operator verifier must reside outside the reviewed repository"}
	if !rt.IsAbsolute(path) {
		return nil, outside
	}
	resolved, err := h.Fs.Resolve(path)
	if err != nil {
		return nil, outside
	}
	v, err := inside(h, resolved, repo)
	if err != nil {
		v = true
	}
	if v {
		return nil, outside
	}
	data, err := rvReproRead(h, resolved, rvReproMax)
	if err != nil {
		return nil, err
	}
	if boardDisplay(verifier, "script_sha256", "") != hex.EncodeToString(rt.SHA256(data)) {
		return nil, UsageError{Message: "operator verifier bytes differ from authorized digest"}
	}
	return new(data), nil
}

func rvReproLoad(h *Host, root, file string) (jsonx.Value, error) {
	data, err := wfRead(h, nativeJoin(root, file))
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := rvParseIncremental(data)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func rvAuthorize(h *Host, root string, args []string) (RvReproInput, error) {
	run, flags, err := rvReproOptions(args)
	if err != nil {
		return RvReproInput{}, err
	}
	v, ok := flags.Get("--timeout")
	if !ok {
		v = "30"
	}
	seconds, _ := rt.ParseFloat(v)
	if !rt.IsFinite(seconds) || seconds <= 0.0 {
		return RvReproInput{}, UsageError{Message: "timeout must be positive and finite"}
	}
	if seconds >= 18446744073.0 {
		return RvReproInput{}, UsageError{Message: "timeout exceeds the supported deadline"}
	}
	timeout := int(math.Round(seconds * 1000000000.0))
	path, ok2 := flags.Get("--repo")
	if !ok2 {
		return RvReproInput{}, UsageError{Message: "--repo is required"}
	}
	repo, err := realPath(h, nativeJoin(root, path))
	if err != nil {
		return RvReproInput{}, UsageError{Message: "invalid review repository"}
	}
	v2, ok3 := flags.Get("--plan")
	if !ok3 {
		return RvReproInput{}, UsageError{Message: "--plan is required"}
	}
	plan, err := rvReproLoad(h, root, v2)
	if err != nil {
		return RvReproInput{}, err
	}
	approval, ok4 := flags.Get("--approve-sha256")
	if !ok4 {
		return RvReproInput{}, UsageError{Message: "--approve-sha256 is required"}
	}
	raw, err := wfRead(h, nativeJoin(root, run))
	if err != nil {
		return RvReproInput{}, err
	}
	v3, err := rvParseIncremental(raw)
	if err != nil {
		return RvReproInput{}, err
	}
	fields, err := rvApprovedPlan(plan, approval, v3)
	if err != nil {
		return RvReproInput{}, err
	}
	var verifier jsonx.Value = jsonx.Value{}
	v4, v5 := flags.Get("--verifier")
	if result := rt.TryOK(v4, v5, rt.NotFound{}); result.Err == nil {
		v6, err := rvReproLoad(h, root, result.Value)
		if err != nil {
			return RvReproInput{}, err
		}
		verifier = v6
	}
	fields.Insert("verifier", verifier)
	var v7 jsonx.Value
	v8, v9 := flags.Get("--verifier-approve-sha256")
	if result2 := rt.TryOK(v8, v9, rt.NotFound{}); result2.Err == nil {
		v7 = cockpitStr(result2.Value)
	} else {
		v7 = jsonx.Value{}
	}
	fields.Insert("verifier_approval_sha256", v7)
	fields.Insert("run_sha256", cockpitStr(hex.EncodeToString(rt.SHA256(raw))))
	receipt := rulesObj(fields)
	v10, err := rvReceiptTestIds(rulesRows(plan, "commands"))
	if err != nil {
		return RvReproInput{}, err
	}
	if err := rvValidateConsumerBinding(receipt, v10); err != nil {
		return RvReproInput{}, err
	}
	authorized, err := rvAuthorizedScript(h, repo, verifier)
	if err != nil {
		return RvReproInput{}, err
	}
	var output *string
	v11, v12 := flags.Get("--out")
	if result3 := rt.TryOK(v11, v12, rt.NotFound{}); result3.Err == nil {
		output = new(result3.Value)
	} else {
		output = nil
	}
	return RvReproInput{Repo: repo, Receipt: receipt, Verifier: authorized, Timeout: timeout, Output: output}, nil
}

func rvReproduction(h *Host, root string, args []string) (jsonx.Value, error) {
	base, err := h.Fs.Resolve(root)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid review root"}
	}
	input, err := rvAuthorize(h, base, args)
	if err != nil {
		return jsonx.Value{}, err
	}
	start := h.Clock.Now()
	if input.Timeout > math.MaxInt-start {
		return jsonx.Value{}, UsageError{Message: "timeout exceeds the supported deadline"}
	}
	parent, err := rvReproWork(h, base)
	if err != nil {
		return jsonx.Value{}, err
	}
	fields := decisionFields(input.Receipt)
	result := rt.TryUnit(rvRunTrials(h, parent, input, start+input.Timeout, &fields))
	if result.Err != nil {
		errValue := result.Err.(UsageError)

		var kind string
		if errValue.Message == rvReproTimeout {
			kind = "timeout"
		} else {
			kind = "input_unavailable"
		}
		fields.Insert("blocker", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "kind", B: cockpitStr(kind)}, rt.Tuple2[string, jsonx.Value]{A: "message", B: cockpitStr(errValue.Message)}, rt.Tuple2[string, jsonx.Value]{A: "action", B: cockpitStr("supply pinned readable inputs or increase the explicit deadline")}}))
	} else {
		commands := rulesRows(input.Receipt, "commands")
		v2 := rulesObj(fields)
		v3 := len(commands)
		v, err := rvReceiptTestIds(commands)
		if err != nil {
			return jsonx.Value{}, err
		}
		status, err := rvReproductionStatus(v2, v3, v)
		if err != nil {
			return jsonx.Value{}, err
		}
		fields.Insert("actionable", jsonx.Bool(status == "reproduced"))
		fields.Insert("status", cockpitStr(status))
	}
	seal := reviewScoreDigest(rulesObj(fields))
	fields.Insert("receipt_sha256", cockpitStr(seal))
	receipt := rulesObj(fields)
	if input.Output != nil {
		if err := rvEvidence(h, base, *input.Output, receipt); err != nil {
			return jsonx.Value{}, err
		}
	}
	return receipt, nil
}

func rvReproduce(h *Host, root string, args []string) (int32, string, string) {
	if slices.Contains(args, "--help") || slices.Contains(args, "-h") {
		return 0, rvReproHelp, ""
	}
	receipt, err := rvReproduction(h, root, args)
	if err != nil {
		failure := err.(UsageError)
		return 2, "", "error: " + failure.Message + "\n"
	}
	status := boardDisplay(receipt, "status", "")
	var code int32
	if status == "blocked" || status == "inconclusive" {
		code = 1
	} else {
		code = 0
	}
	return code, prettyJSON(orderedJSON(receipt)) + "\n", ""
}
