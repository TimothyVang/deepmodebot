package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ChartJudge struct {
	Distinct  int
	Initial   int
	Complete  bool
	Cut       bool
	Stopped   bool
	Unmatched bool
	Verdicts  []jsonx.Value
	Decided   rt.Set[string]
	Groups    [][]jsonx.Value
}

func chartJudgeNames(group []jsonx.Value, kind string) []string {
	var names []string
	for _, rule := range group {
		if boardDisplay(rule, "kind", "") == kind {
			names = append(names, boardDisplay(rule, "name", ""))
		}
	}
	return names
}

func chartBrokenRule(group []jsonx.Value, broke jsonx.Value) *jsonx.Value {
	kind := boardDisplay(broke, "kind", "")
	if kind == "" || kind == "temporal" {
		return nil
	}
	name := boardDisplay(broke, "name", "")
	for _, rule := range group {
		if boardDisplay(rule, "kind", "") == kind && (kind == "deadlock" || boardDisplay(rule, "name", "") == name) {
			return new(rule)
		}
	}
	// TLC may report a property that only checks a state as an invariant.
	if kind == "invariant" {
		for _, rule2 := range group {
			if boardDisplay(rule2, "kind", "") == "property" && boardDisplay(rule2, "name", "") == name {
				return new(rule2)
			}
		}
	}
	return nil
}

func chartJudgeNext(group []jsonx.Value, bounded bool) jsonx.Value {
	var extra []jsonx.Value
	invariants := chartJudgeNames(group, "invariant")
	properties := chartJudgeNames(group, "property")
	if !(len(invariants) == 0) {
		extra = append(extra, cockpitStr("INVARIANT "+strings.Join(invariants, " ")))
	}
	if !(len(properties) == 0) {
		extra = append(extra, cockpitStr("PROPERTY "+strings.Join(properties, " ")))
	}
	if bounded {
		extra = append(extra, cockpitStr("CONSTRAINT ChartBound"))
	}
	deadlock := !(len(chartJudgeNames(group, "deadlock")) == 0)
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "extra", B: tourRows(extra)}, rt.Tuple2[string, jsonx.Value]{A: "deadlock", B: jsonx.Bool(deadlock)}, rt.Tuple2[string, jsonx.Value]{A: "bounded", B: jsonx.Bool(bounded)}})
}

func chartDecide(judge *ChartJudge, rule jsonx.Value, outcome string, run int) {
	key := chartRuleKey(rule)
	if judge.Decided.Has(key) {
		return
	}
	judge.Decided.Insert(key)
	verdict := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "rule", B: rule}, rt.Tuple2[string, jsonx.Value]{A: "outcome", B: cockpitStr(outcome)}})
	if outcome == "broken" {
		verdict = tourPut(verdict, "run", cockpitNum(run))
	}
	judge.Verdicts = append(judge.Verdicts, verdict)
}

func chartJudgeProperties(judge *ChartJudge, group []jsonx.Value, temporal bool, run int) {
	var pending []jsonx.Value
	var rest []jsonx.Value
	if temporal {
		judge.Complete = true
	}
	for _, rule := range group {
		if boardDisplay(rule, "kind", "") == "property" {
			pending = append(pending, rule)
		} else if temporal {
			chartDecide(judge, rule, "holds", 0)
		} else {
			rest = append(rest, rule)
		}
	}
	if len(pending) == 1 {
		chartDecide(judge, pending[0], "broken", run)
		return
	}
	// The next group is the top of the stack. Retry non-properties first,
	// then check each property alone in its original configuration order.
	if _, ok := rt.Pop(&judge.Groups); !ok {
		return
	}
	slices.Reverse(pending)
	for _, rule2 := range pending {
		judge.Groups = append(judge.Groups, []jsonx.Value{rule2})
	}
	judge.Groups = append(judge.Groups, rest)
}

func chartJudgeRun(judge *ChartJudge, group []jsonx.Value, result jsonx.Value, index int, bounded bool) {
	v, _ := result.Get("distinct")
	distinct := rt.Or(v.AsInt(), 0)
	v2, _ := result.Get("initial")
	initial := rt.Or(v2.AsInt(), 0)
	judge.Distinct = max(judge.Distinct, distinct)
	judge.Initial = max(judge.Initial, initial)
	v3, _ := result.Get("status")
	status := rt.Or(v3.AsInt64(), -1)
	if status != 0 && status != 11 && status != 12 && status != 13 {
		judge.Stopped = true
		return
	}
	broke, _ := result.Get("broke")
	temporal := boardDisplay(broke, "kind", "") == "temporal"
	if found := chartBrokenRule(group, broke); found != nil {
		chartDecide(judge, *found, "broken", index)
	} else if bounded && distinct >= 100000 && (status == 0 || temporal) {
		judge.Cut = true
		for _, rule := range group {
			chartDecide(judge, rule, "not checked", 0)
		}
	} else if status == 0 {
		judge.Complete = true
		for _, rule := range group {
			chartDecide(judge, rule, "holds", 0)
		}
	} else if !broke.IsNull() && !(len(chartJudgeNames(group, "property")) == 0) {
		chartJudgeProperties(judge, group, temporal, index)
	} else {
		judge.Unmatched = true
	}
}

func chartJudgeOutput(judge ChartJudge, next jsonx.Value) jsonx.Value {
	states := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "distinct", B: cockpitNum(judge.Distinct)}, rt.Tuple2[string, jsonx.Value]{A: "initial", B: cockpitNum(judge.Initial)}, rt.Tuple2[string, jsonx.Value]{A: "complete", B: jsonx.Bool(judge.Complete)}, rt.Tuple2[string, jsonx.Value]{A: "cut", B: jsonx.Bool(judge.Cut)}})
	result := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "states", B: states}, rt.Tuple2[string, jsonx.Value]{A: "verdicts", B: tourRows(judge.Verdicts)}})
	if !next.IsNull() {
		return tourPut(result, "next", next)
	}
	if judge.Stopped {
		return tourPut(result, "stopped", jsonx.Bool(true))
	}
	if judge.Unmatched {
		return tourPut(result, "unmatched", jsonx.Bool(true))
	}
	return result
}

func chartJudge(input jsonx.Value) (jsonx.Value, error) {
	all := rulesRows(input, "all")
	runs := rulesRows(input, "runs")
	judge := ChartJudge{}
	judge.Groups = append(judge.Groups, slices.Clone(all))
	index := 0
	for !(len(judge.Groups) == 0) {
		var group []jsonx.Value
		for _, rule := range judge.Groups[len(judge.Groups)-1] {
			if !judge.Decided.Has(chartRuleKey(rule)) {
				group = append(group, rule)
			}
		}
		// The original config always gets one run, even without checks.
		if index > 0 && len(group) == 0 {
			if _, ok := rt.Pop(&judge.Groups); !ok {
				break
			}
			continue
		}
		bounded := index > 0 && !judge.Complete
		if index == len(runs) {
			return chartJudgeOutput(judge, chartJudgeNext(group, bounded)), nil
		}
		chartJudgeRun(&judge, group, runs[index], index, bounded)
		index++
		if judge.Stopped || judge.Unmatched {
			break
		}
	}
	if index != len(runs) {
		return jsonx.Value{}, UsageError{Message: "TLC history contains runs after the final verdict."}
	}
	for _, rule := range all {
		chartDecide(&judge, rule, "not checked", 0)
	}
	return chartJudgeOutput(judge, jsonx.Value{}), nil
}
