package dmb

import (
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func outcomeJudgeAttempt(attempt jsonx.Value, context OutcomeJudgeContext) (jsonx.Value, error) {
	v, _ := attempt.Get("reply")
	found := v.AsString()
	if found == nil {
		return jsonx.Value{}, UsageError{Message: "missing judge reply"}
	}
	reply := *found
	if _, err := outcomeJudgeStrings(attempt, "hits"); err != nil {
		return jsonx.Value{}, err
	}
	if _, err := outcomeJudgeStrings(attempt, "models"); err != nil {
		return jsonx.Value{}, err
	}
	if attempt.Lookup("meta") == nil || attempt.Lookup("cost") == nil {
		return jsonx.Value{}, UsageError{Message: "missing judge metadata or cost"}
	}
	var scores jsonx.Value
	var errorValue jsonx.Value
	subject := rt.Try(outcomeJudgeParse(reply, context.Letters, context.Count))
	if subject.Err == nil {
		scores, errorValue = subject.Value, jsonx.Value{}
	} else {
		errValue := subject.Err.(UsageError)
		scores, errorValue = jsonx.Value{}, cockpitStr(errValue.Message)
	}
	parsed := tourPut(attempt, "scores", scores)
	v2, err := outcomeJudgeVerdict(tourPut(parsed, "error", errorValue))
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func outcomeJudgeMetrics(judges []rt.Tuple2[string, jsonx.Value], letters []string) (*[]rt.Tuple2[string, jsonx.Value], error) {
	pair := judges[0]
	_, first := pair.A, pair.B
	pair2 := judges[1]
	_, second := pair2.A, pair2.B
	if !mcpBool(first, "eligible") || !mcpBool(second, "eligible") {
		return nil, nil
	}
	v, _ := first.Get("scores")
	v2, _ := second.Get("scores")
	metrics, err := outcomeJudgeAgreement(v, v2, letters)
	if err != nil {
		return nil, err
	}
	var rows []rt.Tuple2[string, jsonx.Value]
	for _, name := range []string{"exact_cells", "mean_abs_total_diff", "spearman_totals", "within_one_cells"} {
		v3, _ := metrics.Get(name)
		rows = append(rows, rt.Tuple2[string, jsonx.Value]{A: name, B: v3})
	}
	return new(rows), nil
}

func outcomeJudgeSaved(report OutcomeJudgeReport, assigned, approved int) string {
	raw := "{\"letters\":" + jsonx.Encode(report.Letters) + ",\"judges\":" + outcomeJudgeObject(report.Judges)
	if report.Agreement != nil {
		raw += (",\"agreement\":" + outcomeJudgeObject(*report.Agreement))
	}
	raw += (",\"assigned\":" + strconv.Itoa(assigned) + ",\"execution_approved\":" + strconv.Itoa(approved) + "}")
	return prettyJSON(raw) + "\n"
}

func outcomeJudgeSave(h *Host, root string, task, prefixValue string, attemptsValue []rt.Tuple2[string, jsonx.Value]) (string, error) {
	if len(attemptsValue) != 2 {
		return "", UsageError{Message: "expected two judge attempts"}
	}
	context, err := outcomeJudgeContext(h, root, task, prefixValue)
	if err != nil {
		return "", err
	}
	pair := attemptsValue[0]
	a, _ := pair.A, pair.B
	pair2 := attemptsValue[1]
	b, _ := pair2.A, pair2.B
	if a == b {
		return "", UsageError{Message: "expected distinct judge verdicts"}
	}
	var judges []rt.Tuple2[string, jsonx.Value]
	for _, item := range attemptsValue {
		v, err := outcomeJudgeAttempt(item.B, context)
		if err != nil {
			return "", err
		}
		judges = append(judges, rt.Tuple2[string, jsonx.Value]{A: item.A, B: v})
	}
	agreement, err := outcomeJudgeMetrics(judges, context.Letters)
	if err != nil {
		return "", err
	}
	runs, err := workflowInside(h, root, ".scratch/"+prefixValue+"-runs")
	if err != nil {
		return "", err
	}
	measurements, err := outcomeJudgeRead(h, runs, "measurements.json")
	if err != nil {
		return "", err
	}
	key, err := outcomeJudgeRead(h, runs, "key.json")
	if err != nil {
		return "", err
	}
	assigned, approved, err := outcomeJudgeCounts(key, measurements)
	if err != nil {
		return "", err
	}
	if !measurements.IsObject() {
		return "", UsageError{Message: "expected measurements object"}
	}
	report := OutcomeJudgeReport{Measurements: measurements, Letters: slices.Clone(context.Letters), Judges: judges, Agreement: agreement}
	text := outcomeJudgeSaved(report, assigned, approved)
	output, err := outcomeJudgeRender(report)
	if err != nil {
		return "", err
	}
	dest, err := workflowInside(h, runs, "judges.json")
	if err != nil {
		return "", err
	}
	if err := h.Fs.WriteAtomic(dest, []byte(text)); err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: "judges.json: " + gateMapError(failure.Kind)}
	}
	return output, nil
}

func outcomeJudgeFinalize(h *Host, root string, args []string) (string, error) {
	task, prefixValue, err := outcomeJudgeArgs(args)
	if err != nil {
		return "", err
	}
	packet, err := controlPacket(h)
	if err != nil {
		return "", err
	}
	v, _ := packet.Get("judges")
	v2, err := outcomeJudgePairs(v, false)
	if err != nil {
		return "", err
	}
	v3, err := outcomeJudgeSave(h, root, task, prefixValue, v2)
	if err != nil {
		return "", err
	}
	return v3, nil
}

func outcomeJudgeObservations(h *Host, root string, task, prefixValue string, reparse bool) (string, error) {
	observations, err := outcomeLoadJudgeObservations(h, root, prefixValue, reparse)
	if err != nil {
		return "", err
	}
	var attemptsValue []rt.Tuple2[string, jsonx.Value]
	for _, item := range observations {
		pack := boardDisplay(item.B.Meta, "pack", "")
		hits := outcomeOutsidePaths(h, item.B.Calls, pack)
		v2 := rt.Tuple2[string, jsonx.Value]{A: "reply", B: cockpitStr(item.B.Reply)}
		v3 := rt.Tuple2[string, jsonx.Value]{A: "meta", B: item.B.Meta}
		v, err := jsonx.Parse(jsonx.Encode(hits))
		if err != nil {
			v = jsonx.Value{}
		}
		v5 := rt.Tuple2[string, jsonx.Value]{A: "hits", B: v}
		v6 := rt.Tuple2[string, jsonx.Value]{A: "cost", B: outcomeJudgeReal(item.B.Cost)}
		v4, err := jsonx.Parse(jsonx.Encode(item.B.Models))
		if err != nil {
			v4 = jsonx.Value{}
		}
		attempt := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v3, v5, v6, rt.Tuple2[string, jsonx.Value]{A: "models", B: v4}})
		attemptsValue = append(attemptsValue, rt.Tuple2[string, jsonx.Value]{A: item.A, B: attempt})
	}
	v, err := outcomeJudgeSave(h, root, task, prefixValue, attemptsValue)
	if err != nil {
		return "", err
	}
	return v, nil
}

func outcomeJudgeReparse(h *Host, root string, args []string) (string, error) {
	if len(args) == 1 && ciIn([]string{"-h", "--help"}, args[0]) {
		return "Usage: dmb verify-control outcome-judge-reparse [--task TASK] [--run-id ID]\n", nil
	}
	task, prefixValue, err := outcomeJudgeSelection(args, true)
	if err != nil {
		return "", err
	}
	v, err := outcomeJudgeObservations(h, root, task, prefixValue, true)
	if err != nil {
		return "", err
	}
	return v, nil
}

func outcomeJudgeScoreAttempts(h *Host, root string, args []string) (string, error) {
	task, prefixValue, err := outcomeJudgeArgs(args)
	if err != nil {
		return "", err
	}
	v, err := outcomeJudgeObservations(h, root, task, prefixValue, false)
	if err != nil {
		return "", err
	}
	return v, nil
}
