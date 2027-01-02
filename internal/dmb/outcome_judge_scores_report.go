package dmb

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type OutcomeJudgeReport struct {
	Measurements jsonx.Value
	Letters      []string
	Judges       []rt.Tuple2[string, jsonx.Value]
	Agreement    *[]rt.Tuple2[string, jsonx.Value]
}

func outcomeJudgePairs(input jsonx.Value, object bool) ([]rt.Tuple2[string, jsonx.Value], error) {
	var pairs []rt.Tuple2[string, jsonx.Value]
	if object {
		if !input.IsObject() {
			return nil, UsageError{Message: "expected a JSON object"}
		}
		keys := input.Keys()
		values := input.Items()
		for i := range len(keys) {
			pairs = append(pairs, rt.Tuple2[string, jsonx.Value]{A: keys[i], B: values[i]})
		}
		return pairs, nil
	}
	if !input.IsList() {
		return nil, UsageError{Message: "expected a list of pairs"}
	}
	items := input.Items()
	for i := range len(items) {
		value := items[i]
		if !value.IsList() {
			return nil, UsageError{Message: "expected a pair"}
		}
		pair := value.Items()
		if len(pair) != 2 {
			return nil, UsageError{Message: "expected a pair"}
		}
		found := pair[0].AsString()
		if found == nil {
			return nil, UsageError{Message: "expected a string label"}
		}
		label := *found
		pairs = append(pairs, rt.Tuple2[string, jsonx.Value]{A: label, B: pair[1]})
	}
	return pairs, nil
}

// Keep judge and candidate insertion order. Fields within each row use sorted JSON keys.
func outcomeJudgeObject(rows []rt.Tuple2[string, jsonx.Value]) string {
	var fields []string
	for _, item := range rows {
		fields = append(fields, jsonx.Encode(item.A)+":"+orderedJSON(item.B))
	}
	return "{" + strings.Join(fields, ",") + "}"
}

func outcomeJudgePad(text string, width int, right bool) string {
	length := utf8.RuneCountInString(text)
	if length >= width {
		return text
	}
	pad := strings.Repeat(" ", width-length)
	if right {
		return pad + text
	}
	return text + pad
}

func outcomeJudgeWall(row jsonx.Value) string {
	wall, _ := row.Get("wall_seconds")
	if wall.IsNull() || rt.Equal(wall.AsFloat(), new(float64(0.0))) {
		return "-"
	}
	return outcomeDisplayScalar(wall)
}

func outcomeJudgeHits(row jsonx.Value) ([]jsonx.Value, error) {
	v, _ := row.Get("outside_paths")
	v2, err := impactSummaryArray(v, "missing outside paths")
	if err != nil {
		return nil, err
	}
	return v2, nil
}

func outcomeJudgeCollectionLine(number string, row jsonx.Value) (string, error) {
	hits, err := outcomeJudgeHits(row)
	if err != nil {
		return "", err
	}
	label := outcomeJudgeField(row, "label")
	variant := outcomeJudgePad(outcomeJudgeField(row, "variant"), 9, false)
	cost := outcomeJudgePad(outcomeJudgeField(row, "cost"), 7, false)
	hidden, _ := row.Get("hidden")
	passed := outcomeJudgeField(hidden, "passed")
	total := outcomeJudgeField(hidden, "total")
	calls := outcomeJudgeField(row, "tool_calls")
	wall := outcomeJudgeWall(row)
	v, _ := row.Get("specs_after")
	specs := orderedJSON(v)
	v2, _ := row.Get("specs_on_old_code")
	old := orderedJSON(v2)
	lines := outcomeJudgeField(row, "diff_lines")
	var dirty string
	if mcpBool(row, "contaminated") {
		dirty = "  CONTAMINATED"
	} else {
		dirty = ""
	}
	var out strings.Builder
	out.WriteString(number + " " + label + " " + variant + " $" + cost + " hidden " + passed + "/" + total + "  calls " + calls + "  wall " + wall + "s  specs after " + specs + "  on old code " + old + "  diff " + lines + " lines  outside " + strconv.Itoa(len(hits)) + dirty + "\n")
	for _, hit := range hits {
		out.WriteString("    outside: " + outcomeDisplayScalar(hit) + "\n")
	}
	return out.String(), nil
}

func outcomeJudgeFinalizeCollection(h *Host, stage, pack string, rows []rt.Tuple2[string, jsonx.Value]) (string, error) {
	var seen rt.Set[string]
	var results []rt.Tuple2[string, jsonx.Value]
	var output strings.Builder
	for _, item := range rows {
		v, err := outcomeJudgeHits(item.B)
		if err != nil {
			return "", err
		}
		dirty := !(len(v) == 0)
		measured := tourPut(item.B, "contaminated", jsonx.Bool(dirty))
		approved := outcomeJudgeExecution(measured)
		ready := tourPut(measured, "execution_approved", jsonx.Bool(approved))
		if !seen.Insert(item.A) {
			return "", UsageError{Message: "duplicate candidate: " + item.A}
		}
		v2, err := outcomeJudgeCollectionLine(item.A, ready)
		if err != nil {
			return "", err
		}
		output.WriteString(v2)
		results = append(results, rt.Tuple2[string, jsonx.Value]{A: item.A, B: ready})
	}
	output.WriteString("judge pack: " + pack + "\n")
	dest, err := workflowInside(h, stage, "measurements.json")
	if err != nil {
		return "", err
	}
	text := prettyJSON(outcomeJudgeObject(results))
	if err := workflowWriteNew(h, dest, []byte(text+"\n")); err != nil {
		return "", err
	}
	return output.String(), nil
}

func outcomeJudgeFinalizeCollectionFromStdin(h *Host, stage, pack string) (string, error) {
	v, err := controlPacket(h)
	if err != nil {
		return "", err
	}
	v2, err := outcomeJudgePairs(v, false)
	if err != nil {
		return "", err
	}
	v3, err := outcomeJudgeFinalizeCollection(h, stage, pack, v2)
	if err != nil {
		return "", err
	}
	return v3, nil
}

func outcomeJudgeStatus(model string, judge jsonx.Value) (string, error) {
	hits, err := outcomeJudgeHits(judge)
	if err != nil {
		return "", err
	}
	var parsed string
	v, _ := judge.Get("scores")
	if decisionFields(v).Len() == 0 {
		parsed = "MISSING"
	} else {
		parsed = "parsed"
	}
	var dirty string
	if mcpBool(judge, "contaminated") {
		dirty = "  CONTAMINATED"
	} else {
		dirty = ""
	}
	cost := outcomeJudgeField(judge, "cost")
	var out strings.Builder
	out.WriteString(model + ": $" + cost + "  scores " + parsed + "  outside " + strconv.Itoa(len(hits)) + dirty + "\n")
	errorValue := boardDisplay(judge, "parse_error", "")
	if !(errorValue == "") {
		out.WriteString("    parse error: " + errorValue + " (fix the reply.md, then judge --reparse)\n")
	}
	for _, hit := range hits {
		out.WriteString("    outside: " + outcomeDisplayScalar(hit) + "\n")
	}
	return out.String(), nil
}

func outcomeJudgeTableLine(letter string, row jsonx.Value, judges []rt.Tuple2[string, jsonx.Value]) (string, error) {
	variant := outcomeJudgePad(outcomeJudgeField(row, "variant"), 9, false)
	hidden, _ := row.Get("hidden")
	passed := outcomeJudgePad(outcomeJudgeField(hidden, "passed"), 2, true)
	total := outcomeJudgePad(outcomeJudgeField(hidden, "total"), 3, false)
	cost := outcomeJudgePad(outcomeJudgeField(row, "cost"), 7, false)
	calls := outcomeJudgePad(outcomeJudgeField(row, "tool_calls"), 5, true)
	wall := outcomeJudgeWall(row)
	var cells []string
	for _, item := range judges {
		if mcpBool(item.B, "eligible") {
			scores, _ := item.B.Get("scores")
			v, _ := scores.Get(letter)
			value, ok4 := v.Get("total")
			if !ok4 {
				return "", UsageError{Message: "missing eligible score for " + letter}
			}
			cells = append(cells, outcomeDisplayScalar(value))
		} else {
			cells = append(cells, "-")
		}
	}
	var dirty string
	if mcpBool(row, "contaminated") {
		dirty = "  CONTAMINATED"
	} else {
		dirty = ""
	}
	return letter + "      " + variant + " " + passed + "/" + total + " $" + cost + " " + calls + "  " + wall + "s  " + strings.Join(cells, "  ") + dirty + "\n", nil
}

func outcomeJudgeRender(report OutcomeJudgeReport) (string, error) {
	var out strings.Builder
	var models []string
	for _, item := range report.Judges {
		v, err := outcomeJudgeStatus(item.A, item.B)
		if err != nil {
			return "", err
		}
		out.WriteString(v)
		models = append(models, item.A)
	}
	out.WriteString("letter variant   hidden  cost     calls  wall   " + strings.Join(models, "  ") + "\n")
	measures := decisionFields(report.Measurements)
	ids := slices.Clone(measures.Keys())
	rt.Sort(ids)
	var labels rt.Map[string, jsonx.Value]
	for _, id := range ids {
		row, _ := measures.Get(id)
		v, _ := row.Get("label")
		if found := v.AsString(); found != nil {
			labels.Insert(*found, row)
		}
	}
	for _, letter := range report.Letters {
		row, ok := labels.Get(letter)
		if !ok {
			return "", UsageError{Message: "missing measurement for " + letter}
		}
		v, err := outcomeJudgeTableLine(letter, row, report.Judges)
		if err != nil {
			return "", err
		}
		out.WriteString(v)
	}
	if report.Agreement != nil {
		var fields []string
		for _, item2 := range *report.Agreement {
			fields = append(fields, "'"+item2.A+"': "+outcomeDisplayScalar(item2.B))
		}
		out.WriteString("agreement: {" + strings.Join(fields, ", ") + "}\n")
	}
	return out.String(), nil
}

func outcomeJudgeRead(h *Host, folder, name string) (jsonx.Value, error) {
	raw, err := outcomeJudgeText(h, folder, name)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, UsageError{Message: name + ": " + guardJSONError(raw, bad)}
	}
	return v, nil
}

func outcomeJudgeReport(h *Host, root string, args []string) (string, error) {
	saved := len(args) == 1 && outcomeSlug(args[0])
	if !saved && !(len(args) == 0) {
		return "", UsageError{Message: "expected a lowercase run prefix or a report packet on stdin"}
	}
	var runs string
	if saved {
		v, err := workflowInside(h, root, ".scratch/"+args[0]+"-runs")
		if err != nil {
			return "", err
		}
		runs = v
	} else {
		runs = ""
	}
	var data jsonx.Value
	if saved {
		v, err := outcomeJudgeRead(h, runs, "judges.json")
		if err != nil {
			return "", err
		}
		data = v
	} else {
		v, err := controlPacket(h)
		if err != nil {
			return "", err
		}
		data = v
	}
	var measurements jsonx.Value
	if saved {
		v2, err := outcomeJudgeRead(h, runs, "measurements.json")
		if err != nil {
			return "", err
		}
		measurements = v2
	} else {
		v2, _ := data.Get("measurements")
		measurements = v2
	}
	if !measurements.IsObject() {
		return "", UsageError{Message: "expected measurements object"}
	}
	letters, err := outcomeJudgeStrings(data, "letters")
	if err != nil {
		return "", err
	}
	v3, _ := data.Get("judges")
	judges, err := outcomeJudgePairs(v3, saved)
	if err != nil {
		return "", err
	}
	report := OutcomeJudgeReport{Measurements: measurements, Letters: letters, Judges: judges}
	agreement, _ := data.Get("agreement")
	if !agreement.IsNull() {
		v4, err := outcomeJudgePairs(agreement, saved)
		if err != nil {
			return "", err
		}
		report.Agreement = new(v4)
	}
	v5, err := outcomeJudgeRender(report)
	if err != nil {
		return "", err
	}
	return v5, nil
}
