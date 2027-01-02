package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func chartPathOrder(a, b jsonx.Value) int {
	left := chartReportSize(a, "path")
	right := chartReportSize(b, "path")
	if left < right {
		return -1
	}
	if left > right {
		return 1
	}
	return 0
}

func chartFindBugs(result jsonx.Value, graph, walked jsonx.Value) []jsonx.Value {
	var found []jsonx.Value
	if result.Lookup("paths") != nil {
		found = rulesRows(result, "paths")
	} else {
		found = chartBugs(graph, walked)
	}
	slices.SortStableFunc(found, chartPathOrder)
	for _, property := range rulesRows(result, "properties") {
		bug, _ := property.Get("bug")
		if !bug.IsNull() {
			v, _ := property.Get("rule")
			found = append(found, tourPut(bug, "rule", v))
		}
	}
	return found
}

func chartProject(input jsonx.Value, graph, walked jsonx.Value, found []jsonx.Value) (jsonx.Value, jsonx.Value, error) {
	ordering := chartDrawOrder(walked)
	rank, _ := ordering.Get("rank")
	order, _ := ordering.Get("order")
	view, _ := input.Get("view")
	var answers jsonx.Value
	if mcpBool(input, "defaultView") {
		v, err := chartDefaultAnswers(graph, walked)
		if err != nil {
			return jsonx.Value{}, jsonx.Value{}, err
		}
		answers = v
	} else if view.Lookup("regions") != nil {
		if err := chartValidateView(view); err != nil {
			return jsonx.Value{}, jsonx.Value{}, err
		}
		v, err := chartViewAnswers(graph, walked, view)
		if err != nil {
			return jsonx.Value{}, jsonx.Value{}, err
		}
		answers = v
	} else {
		v, ok4 := input.Get("answers")
		if !ok4 {
			return jsonx.Value{}, jsonx.Value{}, UsageError{Message: "Expected statechart view answers."}
		}
		answers = v
	}
	bugs := tourRows(found)
	first, err := chartLabelGraph(graph, walked, answers, rank, bugs)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, err
	}
	var labels jsonx.Value = first
	chart, err := chartDrawRegions(walked, labels, order, bugs, view)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, err
	}
	v2, _ := chart.Get("regions")
	lie, err := chartRegionsLie(v2, labels, walked, order)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, err
	}
	if lie.AsString() != nil {
		parents, err := chartAsParents(walked, answers)
		if err != nil {
			return jsonx.Value{}, jsonx.Value{}, err
		}
		v3, err := chartLabelGraph(graph, walked, parents, rank, bugs)
		if err != nil {
			return jsonx.Value{}, jsonx.Value{}, err
		}
		labels = v3
		v4, err := chartDrawRegions(walked, labels, order, bugs, view)
		if err != nil {
			return jsonx.Value{}, jsonx.Value{}, err
		}
		chart = tourPut(v4, "lie", lie)
	}
	if err := chartLoopCheck(chart, labels, walked, found); err != nil {
		return jsonx.Value{}, jsonx.Value{}, err
	}
	v6 := chartLift(chart)
	v5, err := chartStories(graph, bugs, walked, first)
	if err != nil {
		return jsonx.Value{}, jsonx.Value{}, err
	}
	return v6, v5, nil
}

func chartRenderResult(input jsonx.Value) (jsonx.Value, error) {
	result, ok := input.Get("result")
	if !ok {
		return jsonx.Value{}, UsageError{Message: "Expected a statechart result."}
	}
	graph, _ := result.Get("graph")
	walked, err := chartWalk(graph)
	if err != nil {
		return jsonx.Value{}, err
	}
	found := chartFindBugs(result, graph, walked)
	report := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "result", B: result}, rt.Tuple2[string, jsonx.Value]{A: "found", B: tourRows(found)}})
	var files rt.Map[string, jsonx.Value]
	if !(len(found) == 0) || result.Lookup("paths") == nil {
		chart, stories, err := chartProject(input, graph, walked, found)
		if err != nil {
			return jsonx.Value{}, err
		}
		report = tourPut(tourPut(report, "chart", chart), "stories", stories)
		v, err := chartMermaid(chart)
		if err != nil {
			return jsonx.Value{}, err
		}
		files.Insert("chart.mmd", cockpitStr(v))
	}
	v2, err := chartReport(report)
	if err != nil {
		return jsonx.Value{}, err
	}
	files.Insert("report.md", cockpitStr(v2))
	var drawn rt.Set[string]
	for _, bug := range found {
		rule, _ := bug.Get("rule")
		if boardDisplay(rule, "kind", "") != "property" {
			drawn.Insert(chartRuleKey(rule))
		}
	}
	var logs []string
	for _, field := range []string{"rules", "properties"} {
		for _, item := range rulesRows(result, field) {
			rule, _ := item.Get("rule")
			if boardDisplay(item, "outcome", "") == "broken" && item.Lookup("messages") != nil && !drawn.Has(chartRuleKey(rule)) {
				logs = append(logs, chartRuleKey(rule))
			}
		}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "files", B: rulesObj(files)}, rt.Tuple2[string, jsonx.Value]{A: "logs", B: modelList(logs)}}), nil
}
