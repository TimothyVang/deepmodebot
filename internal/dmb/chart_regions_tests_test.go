package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ChartRegionsTests_ChartRegionsCombineVisibleMovesAndDistinguishGuardRestrictions(t *testing.T) {
	walked, err := jsonx.Parse(`{"states":[{"start":true},{},{},{}],"from":[0,0,3],"to":[1,1,3]}`)
	if err != nil {
		t.Fatal(err)
	}
	a := modelList([]string{"open"}).Encode()
	b := modelList([]string{"closed"}).Encode()
	c := modelList([]string{"pause"}).Encode()
	keys := tourRows([]jsonx.Value{modelList([]string{a, b, a, a}), modelList([]string{a, a, b, c})})
	labels := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "names", B: modelList([]string{"First", "Second"})}, rt.Tuple2[string, jsonx.Value]{A: "keys", B: keys}, rt.Tuple2[string, jsonx.Value]{A: "drawnLabels", B: modelList([]string{"shut", "shut", "idle"})}, rt.Tuple2[string, jsonx.Value]{A: "pathSteps", B: chartIndices([]int{0, 0, 0})}, rt.Tuple2[string, jsonx.Value]{A: "sorted", B: chartIndices([]int{0, 1, 2})}, rt.Tuple2[string, jsonx.Value]{A: "group", B: modelList([]string{"x", "y", "x", "x"})}})
	chart, err := chartDrawRegions(walked, labels, chartIndices([]int{0, 1, 2, 3}), tourRows([]jsonx.Value{}), cockpitObject([]rt.Tuple2[string, jsonx.Value]{}))
	if err != nil {
		t.Fatal(err)
	}
	v, ok := chart.Get("inside")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v, cockpitNum(1)) {
		t.Fatal("assert failed: !rt.Equal(v, cockpitNum(1))")
	}
	regions := rulesRows(chart, "regions")
	if len(regions) != 2 {
		t.Fatal("assert failed: len(regions) != 2")
	}
	states := rulesRows(regions[0], "states")
	if !(len(states) == 2 && mcpBool(states[0], "start") && mcpBool(states[0], "works")) {
		t.Fatal("assert failed: !(len(states) == 2 && mcpBool(states[0], \"start\") && mcpBool(states[0], \"works\"))")
	}
	if boardDisplay(states[0], "group", "") != "x" {
		t.Fatal("assert failed: boardDisplay(states[0], \"group\", \"\") != \"x\"")
	}
	steps := rulesRows(regions[0], "steps")
	if !(len(steps) == 1 && boardDisplay(steps[0], "when", "") == "when open") {
		t.Fatal("assert failed: !(len(steps) == 1 && boardDisplay(steps[0], \"when\", \"\") == \"when open\")")
	}
	if len(rulesRows(regions[1], "arrows")) != 0 {
		t.Fatal("assert failed: len(rulesRows(regions[1], \"arrows\")) != 0")
	}
}

func Test_ChartRegionsTests_ChartRegionsRejectOverlapBetweenLeavesAndParents(t *testing.T) {
	walked, err := jsonx.Parse(`{"states":[{},{}],"from":[],"to":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	keys := tourRows([]jsonx.Value{modelList([]string{modelList([]string{"A"}).Encode(), modelList([]string{"A", "B"}).Encode()})})
	labels := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "names", B: modelList([]string{"panel"})}, rt.Tuple2[string, jsonx.Value]{A: "keys", B: keys}, rt.Tuple2[string, jsonx.Value]{A: "drawnLabels", B: tourRows([]jsonx.Value{})}, rt.Tuple2[string, jsonx.Value]{A: "pathSteps", B: tourRows([]jsonx.Value{})}, rt.Tuple2[string, jsonx.Value]{A: "sorted", B: tourRows([]jsonx.Value{})}})
	result := rt.Try(chartDrawRegions(walked, labels, chartIndices([]int{0, 1}), tourRows([]jsonx.Value{}), jsonx.Value{}))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	failure, ok := result.Err.(UsageError)
	if !ok {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !strings.Contains(failure.Message, "as a parent state in panel") {
		t.Fatal("assert failed: !strings.Contains(failure.Message, \"as a parent state in panel\")")
	}
}
