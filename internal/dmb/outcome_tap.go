package dmb

import (
	"encoding/hex"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type OutcomeTap struct {
	Code   int64  `json:"code,required"`
	Stdout string `json:"stdout,required"`
}

type TapFrame struct {
	Prefix  string
	Count   int
	Ordered bool
	Plan    *int
}

type TapReport struct {
	Frames     rt.Map[int, TapFrame]
	Pending    rt.Set[int]
	Names      rt.Set[string]
	Results    []jsonx.Value
	Errors     []string
	Passed     int
	Duplicate  bool
	Diagnostic *int
	LastResult *int
}

type TapLine struct {
	Number    *int
	Failed    bool
	Label     string
	Directive *string
	Reason    string
}

// The slide-name matcher uses the same Unicode Decimal_Number ranges as TAP.
func tapDigit(c uint32) *int {
	if c < 128 {
		if c >= 48 && c <= 57 {
			return new(int(c - 48))
		}
		return nil
	}
	for _, start := range docDecimalZeros {
		if c < start {
			break
		}
		if c-start < 10 {
			return new(int(c - start))
		}
	}
	return nil
}

func tapNumber(text string, at *int) *int {
	number := 0
	overflow := false
	for *at < len(text) {
		ch := rt.DecodeCharBounded(text, *at, len(text))
		found := tapDigit(ch.C)
		if found == nil {
			break
		}
		if number > (math.MaxInt-*found)/10 {
			overflow = true
		} else {
			number = number*10 + *found
		}
		*at += ch.Len
	}
	if overflow {
		return nil
	}
	return new(number)
}

func tapSpace(c uint32) bool {
	return rt.IsSpace(c) || c == 31
}

func tapSkip(text string, start int) int {
	at := start
	for at < len(text) {
		ch := rt.DecodeCharBounded(text, at, len(text))
		if !tapSpace(ch.C) {
			break
		}
		at += ch.Len
	}
	return at
}

func tapDirective(text string, start int) *rt.Tuple2[string, string] {
	begin := tapSkip(text, start)
	at := begin
	var word strings.Builder
	for range 4 {
		if at == len(text) {
			return nil
		}
		ch := rt.DecodeCharBounded(text, at, len(text))
		c := ch.C
		if c == 0x130 || c == 0x131 {
			word.WriteString("i")
		} else if c == 0x17f {
			word.WriteString("s")
		} else {
			word.WriteRune(rune(rt.LowerChar(c)))
		}
		at += ch.Len
	}
	if word.String() != "skip" && word.String() != "todo" {
		return nil
	}
	if at < len(text) {
		ch := rt.DecodeCharBounded(text, at, len(text))
		if ch.C == 95 || rt.IsAlphanumeric(ch.C) {
			return nil
		}
	}
	reason := tapSkip(text, at)
	end := reason
	index := reason
	for index < len(text) {
		ch2 := rt.DecodeCharBounded(text, index, len(text))
		index += ch2.Len
		if !tapSpace(ch2.C) {
			end = index
		}
	}
	return new(rt.Tuple2[string, string]{A: text[begin:at], B: text[reason:end]})
}

func tapResultLine(text string) *TapLine {
	head := rt.AsciiLower(text)
	failed := strings.HasPrefix(head, "not ok ") || strings.HasPrefix(head, "not oK ")
	if !failed && !strings.HasPrefix(head, "ok ") && !strings.HasPrefix(head, "oK ") {
		return nil
	}
	var start int
	if failed {
		start = 5
	} else {
		start = 1
	}
	var begin int
	if head[start] == 107 {
		begin = start + 2
	} else {
		begin = start + 4
	}
	at := begin
	number := tapNumber(text, &at)
	if at == begin {
		return nil
	}
	row := TapLine{Number: number, Failed: failed}
	if at == len(text) {
		return new(row)
	}
	labelled := strings.HasPrefix(text[at:len(text)], " - ")
	if labelled {
		at += 3
	}
	pos := at
	for pos < len(text) {
		next := tapSkip(text, pos)
		if next > pos && next < len(text) && text[next] == 35 {
			if found := tapDirective(text, next+1); found != nil {
				row.Label = text[at:pos]
				row.Directive = new(found.A)
				row.Reason = found.B
				return new(row)
			}
		}
		if !labelled {
			return nil
		}
		if next == len(text) {
			break
		}
		pos = next + rt.DecodeCharBounded(text, next, len(text)).Len
	}
	row.Label = text[at:len(text)]
	return new(row)
}

func tapSubtest(report *TapReport, depth int, label string) {
	found := report.Frames.Lookup(depth)
	if found == nil {
		report.Errors = append(report.Errors, "orphan TAP subtest")
		return
	}
	if !report.Pending.Insert(depth) {
		report.Errors = append(report.Errors, "overlapping TAP subtest")
		return
	}
	prefixValue := found.Prefix + label + " / "
	report.Frames.Insert(depth+4, TapFrame{Prefix: prefixValue})
}

func tapPlan(report *TapReport, depth int, number *int) {
	found := report.Frames.Remove(depth)
	if found == nil {
		report.Errors = append(report.Errors, "orphan TAP plan")
		return
	}
	frame := *found
	if frame.Plan != nil || !rt.Equal(number, new(frame.Count)) || frame.Count != 0 && !frame.Ordered {
		report.Errors = append(report.Errors, "invalid TAP plan")
	}
	frame.Plan = new(rt.Or(number, math.MaxInt))
	report.Frames.Insert(depth, frame)
}

func tapResult(report *TapReport, depth int, line TapLine) {
	found := report.Frames.Remove(depth)
	if found == nil {
		report.Errors = append(report.Errors, "orphan TAP result")
		return
	}
	frame := *found
	if frame.Plan != nil {
		report.Errors = append(report.Errors, "result after TAP plan")
	}
	report.LastResult = new(depth)
	frame.Count++
	frame.Ordered = (frame.Count == 1 || frame.Ordered) && rt.Equal(line.Number, new(frame.Count))
	if line.Label == "" {
		report.Errors = append(report.Errors, "unnamed TAP result")
	}
	name := frame.Prefix + line.Label
	report.Frames.Insert(depth, frame)
	if report.Pending.Remove(depth) {
		for _, item := range slices.Clone(report.Pending.Items()) {
			if item > depth {
				report.Errors = append(report.Errors, "unfinished nested TAP subtest")
				break
			}
		}
		if found2 := report.Frames.Remove(depth + 4); found2 != nil && found2.Count > 0 && !rt.Equal(found2.Plan, new(found2.Count)) {
			report.Errors = append(report.Errors, "missing nested TAP plan")
		}
	}
	if !report.Names.Insert(name) {
		report.Duplicate = true
	}
	executed := line.Directive == nil
	ok := !line.Failed && executed
	if ok {
		report.Passed++
	}
	var directive jsonx.Value
	if line.Directive != nil {
		directive = cockpitStr(*line.Directive)
	} else {
		directive = jsonx.Value{}
	}
	report.Results = append(report.Results, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "name", B: cockpitStr(name)}, rt.Tuple2[string, jsonx.Value]{A: "ok", B: jsonx.Bool(ok)}, rt.Tuple2[string, jsonx.Value]{A: "executed", B: jsonx.Bool(executed)}, rt.Tuple2[string, jsonx.Value]{A: "directive", B: directive}, rt.Tuple2[string, jsonx.Value]{A: "reason", B: cockpitStr(line.Reason)}}))
}

func tapProcess(report *TapReport, line string) {
	if line == "" {
		return
	}
	depth := 0
	for depth < len(line) && line[depth] == 32 {
		depth++
	}
	marker := line[depth:len(line)]
	if report.Diagnostic != nil {
		open := *report.Diagnostic
		if depth == open && rt.TrimEnd(marker) == "..." {
			report.Diagnostic = nil
		}
		return
	}
	previous := report.LastResult
	report.LastResult = nil
	if depth > 0 && rt.TrimEnd(marker) == "---" {
		if depth < 2 || !rt.Equal(previous, new(depth-2)) {
			report.Errors = append(report.Errors, "unattached TAP diagnostic")
		}
		report.Diagnostic = new(depth)
		return
	}
	if strings.HasPrefix(marker, "# Subtest: ") && len(marker) > 11 {
		tapSubtest(report, depth, marker[11:len(marker)])
		return
	}
	if strings.HasPrefix(marker, "1..") {
		at := 3
		number := tapNumber(marker, &at)
		next := tapSkip(marker, at)
		if at > 3 && (at == len(marker) || next > at && next < len(marker) && marker[next] == 35) {
			tapPlan(report, depth, number)
			return
		}
	}
	if found := tapResultLine(marker); found != nil {
		tapResult(report, depth, *found)
		return
	}
	tail := marker[tapSkip(marker, 0):len(marker)]
	if strings.HasPrefix(tail, "not ok") || strings.HasPrefix(tail, "ok") || strings.HasPrefix(tail, "Bail out!") || strings.HasPrefix(tail, "1..") {
		report.Errors = append(report.Errors, "malformed TAP result")
	}
}

func outcomeParse(stdout string, code int64) jsonx.Value {
	report := TapReport{}
	report.Frames.Insert(0, TapFrame{})
	start := 0
	i := 0
	for i < len(stdout) {
		ch := rt.DecodeCharBounded(stdout, i, len(stdout))
		c := ch.C
		if c >= 10 && c <= 13 || c >= 28 && c <= 30 || c == 133 || c == 0x2028 || c == 0x2029 {
			tapProcess(&report, stdout[start:i])
			start = i + ch.Len
		}
		i += ch.Len
	}
	tapProcess(&report, stdout[start:len(stdout)])
	root, ok := report.Frames.Get(0)
	if !ok {
		root = TapFrame{}
	}
	if len(report.Results) == 0 || !rt.Equal(root.Plan, new(root.Count)) {
		report.Errors = append(report.Errors, "missing TAP results or plan")
	}
	if !(report.Pending.Len() == 0) {
		report.Errors = append(report.Errors, "unfinished TAP subtest")
	}
	if report.Diagnostic != nil {
		report.Errors = append(report.Errors, "unterminated TAP diagnostic")
	}
	if report.Duplicate {
		report.Errors = append(report.Errors, "duplicate TAP identity")
	}
	valid := len(report.Errors) == 0 && code == 0
	var passed int
	if valid {
		passed = report.Passed
	} else {
		passed = 0
	}
	v, err := jsonx.Parse(strconv.FormatInt(code, 10))
	if err != nil {
		v = jsonx.Value{}
	}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "exit", B: v}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "pass", B: cockpitNum(passed)}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "fail", B: cockpitNum(len(report.Results) - passed)}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "results", B: tourRows(report.Results)}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "valid", B: jsonx.Bool(valid)}
	v2, err := jsonx.Parse(jsonx.Encode(report.Errors))
	if err != nil {
		v2 = jsonx.Value{}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v3, v4, v5, v6, v7, rt.Tuple2[string, jsonx.Value]{A: "errors", B: v2}})
}

func outcomeTap(packet jsonx.Value) (jsonx.Value, error) {
	tap, err := jsonx.Decode[OutcomeTap](packet.Encode())
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, UsageError{Message: guardJSONError(packet.Encode(), bad)}
	}
	return outcomeParse(tap.Stdout, tap.Code), nil
}

type OutcomeOracle struct {
	Digest           string   `json:"digest,required"`
	Required         []string `json:"required,required"`
	BaselineRequired []string `json:"baseline_required,required"`
	Maintenance      []string `json:"maintenance,required"`
	Fixes            []string `json:"fixes,required"`
}

type OutcomeRow struct {
	Name string `json:"name,required"`
	OK   bool   `json:"ok,required"`
}

type OutcomeReport struct {
	Valid   bool         `json:"valid,required"`
	Results []OutcomeRow `json:"results,required"`
}

func outcomeDigest(oracle jsonx.Value) (string, error) {
	if !oracle.IsObject() {
		return "", UsageError{Message: "invalid frozen oracle"}
	}
	fields := decisionFields(oracle)
	fields.Remove("digest")
	payload := rt.Replace(impactCanonical(rulesObj(fields), true, false), "\x7f", "\\u007f")
	return hex.EncodeToString(rt.SHA256([]byte(payload))), nil
}

func outcomeAll(passing rt.Set[string], required []string) bool {
	for _, name := range required {
		if !passing.Has(name) {
			return false
		}
	}
	return true
}

func outcomePassing(value jsonx.Value, required []string) (bool, rt.Set[string], error) {
	raw := value.Encode()
	report, err := jsonx.Decode[OutcomeReport](raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return false, rt.Set[string]{}, UsageError{Message: guardJSONError(raw, bad)}
	}
	var names rt.Set[string]
	var requiredNames rt.Set[string]
	for _, name := range required {
		requiredNames.Insert(name)
	}
	var passing rt.Set[string]
	for _, row := range report.Results {
		names.Insert(row.Name)
		if row.OK {
			passing.Insert(row.Name)
		}
	}
	if !report.Valid || names.Len() != requiredNames.Len() || !outcomeAll(names, required) {
		return false, rt.Set[string]{}, nil
	}
	return true, passing, nil
}

func outcomeVerdict(result jsonx.Value, baseline, oracle jsonx.Value) (jsonx.Value, error) {
	expected, err := outcomeDigest(oracle)
	if err != nil {
		return jsonx.Value{}, err
	}
	if boardDisplay(oracle, "digest", "") != expected {
		return jsonx.Value{}, UsageError{Message: "frozen oracle digest mismatch"}
	}
	raw := oracle.Encode()
	spec, err := jsonx.Decode[OutcomeOracle](raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, UsageError{Message: guardJSONError(raw, bad)}
	}
	valid, passing, err := outcomePassing(result, spec.Required)
	if err != nil {
		return jsonx.Value{}, err
	}
	baseValid, basePassing, err := outcomePassing(baseline, spec.BaselineRequired)
	if err != nil {
		return jsonx.Value{}, err
	}
	baseOK := baseValid && !(len(spec.BaselineRequired) == 0) && outcomeAll(basePassing, spec.BaselineRequired)
	maintenanceOK := valid && outcomeAll(passing, spec.Maintenance)
	fixesOK := !(len(spec.Fixes) == 0) && outcomeAll(passing, spec.Fixes)
	var passed []string
	var failed []string
	for _, name := range spec.Required {
		if passing.Has(name) {
			passed = append(passed, name)
		} else {
			failed = append(failed, name)
		}
	}
	exit, ok := result.Get("exit")
	if !ok {
		return jsonx.Value{}, UsageError{Message: "missing result exit"}
	}
	errorsValue, ok2 := result.Get("errors")
	if !ok2 {
		return jsonx.Value{}, UsageError{Message: "missing result errors"}
	}
	v2 := rt.Tuple2[string, jsonx.Value]{A: "passed", B: cockpitNum(passing.Len())}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "total", B: cockpitNum(len(spec.Required))}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "exit", B: exit}
	v, err := jsonx.Parse(jsonx.Encode(failed))
	if err != nil {
		v = jsonx.Value{}
	}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "failed", B: v}
	v5, err := jsonx.Parse(jsonx.Encode(passed))
	if err != nil {
		v5 = jsonx.Value{}
	}
	v8 := rt.Tuple2[string, jsonx.Value]{A: "passing", B: v5}
	v7, _ := result.Get("results")
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v3, v4, v6, v8, rt.Tuple2[string, jsonx.Value]{A: "results", B: v7}, rt.Tuple2[string, jsonx.Value]{A: "valid", B: jsonx.Bool(valid)}, rt.Tuple2[string, jsonx.Value]{A: "errors", B: errorsValue}, rt.Tuple2[string, jsonx.Value]{A: "baseline", B: baseline}, rt.Tuple2[string, jsonx.Value]{A: "baseline_preserved", B: jsonx.Bool(baseOK)}, rt.Tuple2[string, jsonx.Value]{A: "maintenance_preserved", B: jsonx.Bool(maintenanceOK)}, rt.Tuple2[string, jsonx.Value]{A: "fixes_passed", B: jsonx.Bool(fixesOK)}, rt.Tuple2[string, jsonx.Value]{A: "approved", B: jsonx.Bool(baseOK && maintenanceOK && fixesOK)}, rt.Tuple2[string, jsonx.Value]{A: "oracle_digest", B: cockpitStr(spec.Digest)}}), nil
}
