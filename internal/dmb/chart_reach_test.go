package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ChartReach_StatechartWalkPreservesNumericStateInsertionOrder(t *testing.T) {
	graph, err := jsonx.Parse(`{"states":{"1":{"vars":{"x":1}},"2":{"vars":{"x":2},"start":true}},"stateOrder":["2","1"],"steps":[{"from":"2","to":"1","action":"Move"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	walked, err := chartWalk(graph)
	if err != nil {
		t.Fatal(err)
	}
	if jsonField(walked, "ids") != `["2","1"]` {
		t.Fatal("assert failed: jsonField(walked, \"ids\") != `[\"2\",\"1\"]`")
	}
	if jsonField(walked, "depth") != "[0,1]" {
		t.Fatal("assert failed: jsonField(walked, \"depth\") != \"[0,1]\"")
	}
	if rt.Try(chartWalk(tourPut(graph, "stateOrder", modelList([]string{"1", "1"})))).Err == nil {
		t.Fatal("assert failed: rt.Try(chartWalk(tourPut(graph, \"stateOrder\", modelList([]string{\"1\", \"1\"})))).Err == nil")
	}
}

func Test_ChartReach_StatechartWalkOrdersStartsChoosesShortestPathsAndDrawsUnreachableStatesLast(t *testing.T) {
	graph, err := jsonx.Parse(`{"states":{"r":{"vars":{"x":3},"start":true},"l":{"vars":{"x":1},"start":true},"t":{"vars":{"x":2},"breaks":[{"kind":"invariant","name":"Safe"}]},"u":{"vars":{"x":0}}},"steps":[{"from":"r","to":"t","action":"a"},{"from":"l","to":"t","action":"z"},{"from":"l","to":"t","action":"b"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	walked, err := chartWalk(graph)
	if err != nil {
		t.Fatal(err)
	}
	if jsonField(walked, "reached") != "[1,0,2]" {
		t.Fatal("assert failed: jsonField(walked, \"reached\") != \"[1,0,2]\"")
	}
	if jsonField(walked, "depth") != "[0,0,1,-1]" {
		t.Fatal("assert failed: jsonField(walked, \"depth\") != \"[0,0,1,-1]\"")
	}
	if jsonField(walked, "via") != "[-1,-1,2,-1]" {
		t.Fatal("assert failed: jsonField(walked, \"via\") != \"[-1,-1,2,-1]\"")
	}
	if jsonField(chartDrawOrder(walked), "order") != "[1,0,2,3]" {
		t.Fatal("assert failed: jsonField(chartDrawOrder(walked), \"order\") != \"[1,0,2,3]\"")
	}
	bugs := chartBugs(graph, walked)
	if !(len(bugs) == 1 && boardDisplay(bugs[0], "start", "") == "l") {
		t.Fatal("assert failed: !(len(bugs) == 1 && boardDisplay(bugs[0], \"start\", \"\") == \"l\")")
	}
	if boardDisplay(rulesRows(bugs[0], "path")[0], "action", "") != "b" {
		t.Fatal("assert failed: boardDisplay(rulesRows(bugs[0], \"path\")[0], \"action\", \"\") != \"b\"")
	}
}

func Test_ChartReach_StatechartMarkedEndpointsOverrideEarlierBreaksAndUnknownStatesFail(t *testing.T) {
	graph, err := jsonx.Parse(`{"states":{"a":{"vars":{},"start":true,"breaks":[{"kind":"invariant","name":"Safe"}]},"b":{"vars":{},"past":true,"ends":[{"kind":"invariant","name":"Safe"}]}},"steps":[{"from":"a","to":"b","action":"Move"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := chartWalk(graph)
	if err != nil {
		t.Fatal(err)
	}
	found := chartBugs(graph, v)
	if !(len(found) == 1 && len(rulesRows(found[0], "path")) == 1) {
		t.Fatal("assert failed: !(len(found) == 1 && len(rulesRows(found[0], \"path\")) == 1)")
	}
	broken, err := jsonx.Parse(`{"states":{},"steps":[{"from":"missing","to":"other","action":"A"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(chartWalk(broken)).Err == nil {
		t.Fatal("assert failed: rt.Try(chartWalk(broken)).Err == nil")
	}
}
