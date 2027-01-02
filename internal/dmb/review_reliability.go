package dmb

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func rvCanonicalPointer(pointer string) bool {
	if !(pointer == "") && !strings.HasPrefix(pointer, "/") {
		return false
	}
	for i := range len(pointer) {
		if pointer[i] == 126 && (i+1 == len(pointer) || pointer[i+1] != 48 && pointer[i+1] != 49) {
			return false
		}
	}
	return true
}

func rvReceiptTestIds(commands []jsonx.Value) ([]rt.Tuple2[int, string], error) {
	var tests []rt.Tuple2[int, string]
	for i := range len(commands) {
		var command jsonx.Value = commands[i]
		kind := boardDisplay(command, "type", "")
		var fields []string
		switch kind {
		case "consumer_verifier":
			fields = []string{"type", "test_id"}
		case "text_contains":
			fields = []string{"type", "path", "text"}
		case "json_equals":
			fields = []string{"type", "path", "pointer", "expected"}
		// Historical receipt validation also accepts the old diagnostics.
		case "go_compiles", "blood_compiles", "python_compiles":
			fields = []string{"type", "path"}
		default:
			return nil, UsageError{Message: "unsupported reproduction command"}
		}
		if !e2eFields(command, fields) {
			return nil, UsageError{Message: "unknown or missing reproduction command fields"}
		}
		if kind == "consumer_verifier" {
			v, _ := command.Get("test_id")
			id, err := rvText(v, "test identity")
			if err != nil {
				return nil, err
			}
			if rt.Trim(id) == "" {
				return nil, UsageError{Message: "consumer verifier requires a test identity"}
			}
			tests = append(tests, rt.Tuple2[int, string]{A: i, B: id})
			continue
		}
		v2, _ := command.Get("path")
		v3, err := rvText(v2, "probe path")
		if err != nil {
			return nil, err
		}
		if _, err := rvPortable(v3); err != nil {
			return nil, err
		}
		if kind == "text_contains" {
			v4, _ := command.Get("text")
			if _, err := rvText(v4, "probe text"); err != nil {
				return nil, err
			}
		}
		if kind == "json_equals" {
			found := hookString(command, "pointer")
			if found == nil {
				return nil, UsageError{Message: "missing JSON pointer"}
			}
			pointer := *found
			if !rvCanonicalPointer(pointer) {
				return nil, UsageError{Message: "json_equals requires a canonical JSON pointer"}
			}
		}
	}
	return tests, nil
}

func rvConsumerApproved(receipt, verifier jsonx.Value, tests []rt.Tuple2[int, string]) bool {
	ok2 := !e2eFields(verifier, []string{"schema", "script", "script_sha256", "test_id", "finding_sha256", "base", "head"})
	if !ok2 {
		v, _ := verifier.Get("schema")
		ok2 = v.Encode() != "1"
	}
	ok4 := ok2 || rt.Trim(boardDisplay(verifier, "script", "")) == ""
	if !ok4 {
		v2, _ := verifier.Get("script_sha256")
		ok4 = !rvHexID(v2, []int32{64})
	}
	if ok4 || boardDisplay(receipt, "verifier_approval_sha256", "") != reviewScoreDigest(verifier) {
		return false
	}
	for _, key := range []string{"finding_sha256", "base", "head"} {
		v3, _ := verifier.Get(key)
		v4, _ := receipt.Get(key)
		if !evalJSONEqual(v3, v4) {
			return false
		}
	}
	for _, item := range tests {
		if boardDisplay(verifier, "test_id", "") != item.B {
			return false
		}
	}
	return true
}

func rvValidateConsumerBinding(receipt jsonx.Value, tests []rt.Tuple2[int, string]) error {
	verifier, _ := receipt.Get("verifier")
	if len(tests) == 0 {
		if verifier.IsNull() {
			v, _ := receipt.Get("verifier_approval_sha256")
			if v.IsNull() {
				return nil
			}
		}
		return UsageError{Message: "verifier authorization supplied without a consumer command"}
	}
	if !rvConsumerApproved(receipt, verifier, tests) {
		return UsageError{Message: "consumer execution requires matching independent verifier approval"}
	}
	return nil
}

func rvConsumerTrials(outcomes jsonx.Value, count int, tests []rt.Tuple2[int, string]) (bool, bool, error) {
	rows, err := rvArray(outcomes, "reproduction trials")
	if err != nil {
		return false, false, err
	}
	if len(rows) != 2 {
		return false, false, UsageError{Message: "incomplete reproduction trials"}
	}
	var trials [][]bool
	for _, row := range rows {
		columns, err := rvArray(row, "reproduction trial")
		if err != nil {
			return false, false, err
		}
		if len(columns) != count {
			return false, false, UsageError{Message: "incomplete reproduction trials"}
		}
		var observations []bool
		for _, value := range columns {
			found := value.AsBool()
			if found == nil {
				return false, false, UsageError{Message: "incomplete reproduction trials"}
			}
			observations = append(observations, *found)
		}
		trials = append(trials, observations)
	}
	stable := true
	passed := true
	for _, item := range tests {
		if item.A >= count {
			return false, false, UsageError{Message: "incomplete reproduction trials"}
		}
		if trials[0][item.A] != trials[1][item.A] {
			stable = false
		}
		if !trials[0][item.A] {
			passed = false
		}
	}
	return stable, passed, nil
}

func rvReproductionStatus(receipt jsonx.Value, count int, tests []rt.Tuple2[int, string]) (string, error) {
	v, _ := receipt.Get("base_outcomes")
	baseStable, basePass, err := rvConsumerTrials(v, count, tests)
	if err != nil {
		return "", err
	}
	v2, _ := receipt.Get("head_outcomes")
	headStable, headPass, err := rvConsumerTrials(v2, count, tests)
	if err != nil {
		return "", err
	}
	if !(len(tests) == 0) && baseStable && headStable && basePass != headPass {
		if basePass {
			return "reproduced", nil
		}
		return "fixed", nil
	}
	return "inconclusive", nil
}

func rvVerifiedStatus(receipt jsonx.Value) (string, error) {
	if !receipt.IsObject() {
		return "", UsageError{Message: "reproduction receipt must be an object"}
	}
	unsigned := decisionFields(receipt)
	unsigned.Remove("receipt_sha256")
	if boardDisplay(receipt, "receipt_sha256", "") != reviewScoreDigest(rulesObj(unsigned)) {
		return "", UsageError{Message: "reproduction receipt digest mismatch"}
	}
	var plan rt.Map[string, jsonx.Value]
	for _, key := range []string{"schema", "case_id", "finding_sha256", "base", "head", "commands"} {
		field, ok := receipt.Get(key)
		if !ok {
			return "", UsageError{Message: "missing plan field"}
		}
		plan.Insert(key, field)
	}
	if boardDisplay(receipt, "plan_sha256", "") != reviewScoreDigest(rulesObj(plan)) {
		return "", UsageError{Message: "operator approval must equal the canonical plan SHA-256"}
	}
	v, _ := receipt.Get("commands")
	commands, err := rvArray(v, "reproduction commands")
	if err != nil {
		return "", err
	}
	v2, _ := receipt.Get("schema")
	ok4 := v2.Encode() != "1" || rt.Trim(boardDisplay(receipt, "case_id", "")) == ""
	if !ok4 {
		v3, _ := receipt.Get("finding_sha256")
		ok4 = !rvHexID(v3, []int32{64})
	}
	if ok4 || len(commands) == 0 || len(commands) > 100 {
		return "", UsageError{Message: "invalid typed reproduction plan"}
	}
	tests, err := rvReceiptTestIds(commands)
	if err != nil {
		return "", err
	}
	if err := rvValidateConsumerBinding(receipt, tests); err != nil {
		return "", err
	}
	v4, _ := receipt.Get("status")
	status, err := rvText(v4, "reproduction status")
	if err != nil {
		return "", err
	}
	v5, _ := receipt.Get("actionable")
	if !rt.Equal(v5.AsBool(), new(status == "reproduced")) {
		return "", UsageError{Message: "reproduction actionability contradicts its status"}
	}
	if status != "blocked" {
		v6, err := rvReproductionStatus(receipt, len(commands), tests)
		if err != nil {
			return "", err
		}
		if status != v6 {
			return "", UsageError{Message: "reproduction status contradicts trial outcomes"}
		}
	}
	return status, nil
}

func rvReliabilityReceiptBinding(run, receipt jsonx.Value, id string) error {
	v, _ := run.Get("context_bindings")
	binding, _ := v.Get(id)
	for _, side := range []string{"base", "head"} {
		revision, _ := binding.Get(side)
		ok5 := !rvHexID(revision, []int32{40, 64})
		if !ok5 {
			v2, _ := receipt.Get(side)
			ok5 = !evalJSONEqual(revision, v2)
		}
		if ok5 {
			return UsageError{Message: "reproduction must match the pinned review context binding"}
		}
	}
	return nil
}

func rvReliabilityKey(id, hash string) string {
	return strconv.Itoa(len(id)) + ":" + id + hash
}

func rvReliabilityFindings(adjudication jsonx.Value) (rt.Map[string, bool], error) {
	var known rt.Map[string, bool]
	v, _ := adjudication.Get("cases")
	v2, err := rvArray(v, "adjudication cases")
	if err != nil {
		return rt.Map[string, bool]{}, err
	}
	for _, item := range v2 {
		v3, _ := item.Get("case_id")
		id, err := rvText(v3, "case id")
		if err != nil {
			return rt.Map[string, bool]{}, err
		}
		var mapped rt.Set[string]
		v4, _ := item.Get("findings")
		v5, err := rvArray(v4, "adjudication findings")
		if err != nil {
			return rt.Map[string, bool]{}, err
		}
		for _, row := range v5 {
			v6, _ := row.Get("finding_sha256")
			hash, err := rvText(v6, "finding digest")
			if err != nil {
				return rt.Map[string, bool]{}, err
			}
			key := rvReliabilityKey(id, hash)
			positive, _ := known.Get(key)
			if boardDisplay(row, "adjudication", "") == "true_positive" {
				v7, _ := row.Get("maps_to")
				bug, err := rvText(v7, "expected bug")
				if err != nil {
					return rt.Map[string, bool]{}, err
				}
				if !mapped.Has(bug) {
					positive = true
					mapped.Insert(bug)
				}
			}
			known.Insert(key, positive)
		}
	}
	return known, nil
}

func rvReliabilityRatio(count, positives int) jsonx.Value {
	if positives == 0 {
		return jsonx.Value{}
	}
	v, err := jsonx.Parse(pythonJSONFloat(float64(count) / float64(positives)))
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func rvReliabilityMetrics(metrics jsonx.Value, run, adjudication jsonx.Value, digest string, receipts jsonx.Value) (jsonx.Value, error) {
	known, err := rvReliabilityFindings(adjudication)
	if err != nil {
		return jsonx.Value{}, err
	}
	positives := 0
	for _, key := range slices.Clone(known.Keys()) {
		v, _ := known.Get(key)
		if v {
			positives++
		}
	}
	var seen rt.Set[string]
	var statuses rt.Map[string, int]
	for _, key2 := range []string{"reproduced", "fixed", "inconclusive", "blocked"} {
		statuses.Insert(key2, 0)
	}
	covered := 0
	reproduced := 0
	v, err := rvArray(receipts, "reproductions")
	if err != nil {
		return jsonx.Value{}, err
	}
	for _, receipt := range v {
		status, err := rvVerifiedStatus(receipt)
		if err != nil {
			return jsonx.Value{}, err
		}
		v2, _ := receipt.Get("case_id")
		id, err := rvText(v2, "case id")
		if err != nil {
			return jsonx.Value{}, err
		}
		v3, _ := receipt.Get("finding_sha256")
		hash, err := rvText(v3, "finding digest")
		if err != nil {
			return jsonx.Value{}, err
		}
		if err := rvReliabilityReceiptBinding(run, receipt, id); err != nil {
			return jsonx.Value{}, err
		}
		key3 := rvReliabilityKey(id, hash)
		if !known.Has(key3) || boardDisplay(receipt, "run_sha256", "") != digest || seen.Has(key3) {
			return jsonx.Value{}, UsageError{Message: "reproduction is stale, duplicated, or not bound to this adjudicated run"}
		}
		seen.Insert(key3)
		count, ok3 := statuses.Get(status)
		if !ok3 {
			return jsonx.Value{}, UsageError{Message: "invalid reproduction status"}
		}
		statuses.Insert(status, count+1)
		v4, _ := known.Get(key3)
		if v4 {
			covered++
			if status == "reproduced" {
				reproduced++
			}
		}
	}
	result := decisionFields(metrics)
	v2, err := jsonx.Parse(jsonx.Encode(statuses))
	if err != nil {
		v2 = jsonx.Value{}
	}
	result.Insert("reproduction_statuses", v2)
	result.Insert("verified_positive_findings", cockpitNum(positives))
	result.Insert("reproduced_positive_findings", cockpitNum(reproduced))
	result.Insert("reproducibility", rvReliabilityRatio(reproduced, positives))
	result.Insert("reproduction_coverage", rvReliabilityRatio(covered, positives))
	return rulesObj(result), nil
}

func rvReliabilityPacket(packet jsonx.Value) (jsonx.Value, error) {
	run, _ := packet.Get("run")
	adjudication, _ := packet.Get("adjudication")
	v, _ := packet.Get("run_digest")
	digest, err := rvText(v, "run digest")
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, _ := packet.Get("corpus")
	metrics, err := rvScore(run, adjudication, v2, digest)
	if err != nil {
		return jsonx.Value{}, err
	}
	v3, _ := packet.Get("reproductions")
	v4, err := rvReliabilityMetrics(metrics, run, adjudication, digest, v3)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v4, nil
}

func rvReliabilityLoad(h *Host, root, file string) (jsonx.Value, error) {
	v, err := wfRead(h, nativeJoin(root, file))
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := rvParseIncremental(v)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func rvReliability(h *Host, root string, args []string) (jsonx.Value, error) {
	if len(args) == 1 && args[0] == "--stdin" {
		v, err := rvStdin(h)
		if err != nil {
			return jsonx.Value{}, err
		}
		v2, err := rvParseIncremental(v)
		if err != nil {
			return jsonx.Value{}, err
		}
		v3, err := rvReliabilityPacket(v2)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v3, nil
	}
	if len(args) < 2 {
		return jsonx.Value{}, UsageError{Message: "expected RUN ADJUDICATION [--reproduction FILE] [--out FILE]"}
	}
	bytesValue, err := wfRead(h, nativeJoin(root, args[0]))
	if err != nil {
		return jsonx.Value{}, err
	}
	run, err := rvParseIncremental(bytesValue)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, _ := run.Get("corpus_path")
	v2, err := rvText(v, "corpus path")
	if err != nil {
		return jsonx.Value{}, err
	}
	corpus, err := rvReliabilityLoad(h, root, v2)
	if err != nil {
		return jsonx.Value{}, err
	}
	var receipts []jsonx.Value
	var output *string
	i := 2
	for i+1 < len(args) {
		flag := args[i]
		if flag == "--reproduction" {
			v3, err := rvReliabilityLoad(h, root, args[i+1])
			if err != nil {
				return jsonx.Value{}, err
			}
			receipts = append(receipts, v3)
		} else if flag == "--out" && output == nil {
			output = new(args[i+1])
		} else {
			return jsonx.Value{}, UsageError{Message: "unexpected or repeated argument: " + flag}
		}
		i += 2
	}
	if i != len(args) {
		return jsonx.Value{}, UsageError{Message: "expected option-value pairs"}
	}
	adjudication, err := rvReliabilityLoad(h, root, args[1])
	if err != nil {
		return jsonx.Value{}, err
	}
	digest := hex.EncodeToString(rt.SHA256(bytesValue))
	result, err := rvReliabilityPacket(cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "run", B: run}, rt.Tuple2[string, jsonx.Value]{A: "adjudication", B: adjudication}, rt.Tuple2[string, jsonx.Value]{A: "corpus", B: corpus}, rt.Tuple2[string, jsonx.Value]{A: "run_digest", B: cockpitStr(digest)}, rt.Tuple2[string, jsonx.Value]{A: "reproductions", B: tourRows(receipts)}}))
	if err != nil {
		return jsonx.Value{}, err
	}
	if output != nil {
		if err := rvEvidence(h, root, *output, result); err != nil {
			return jsonx.Value{}, err
		}
	}
	return result, nil
}
