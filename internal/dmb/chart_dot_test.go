package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ChartDot_StatechartDOTDecodesFilledNodesAndDeduplicatesLabeledEdges(t *testing.T) {
	step := "-3 -> 4 [label=\"Move\"]\r\n"
	nodes := "-3 [label=\"/\\\\ x = 0\\n/\\\\ y = \\\"hi\\\"\",style = filled]\n4 [label=\"x = 1\"]"
	graph, err := chartParseDot(step + step + nodes)
	if err != nil {
		t.Fatal(err)
	}
	states, _ := graph.Get("states")
	origin, _ := states.Get("-3")
	vars, _ := origin.Get("vars")
	v, _ := vars.Get("y")
	if rt.Or(v.AsString(), "") != "hi" {
		t.Fatal("assert failed: rt.Or(v.AsString(), \"\") != \"hi\"")
	}
	v2, _ := origin.Get("start")
	if simJSON(v2) != "true" {
		t.Fatal("assert failed: simJSON(v2) != \"true\"")
	}
	v3, _ := states.Get("4")
	v4, _ := v3.Get("start")
	if simJSON(v4) != "false" {
		t.Fatal("assert failed: simJSON(v4) != \"false\"")
	}
	if len(rulesRows(graph, "steps")) != 1 {
		t.Fatal("assert failed: len(rulesRows(graph, \"steps\")) != 1")
	}
	if rt.Try(chartParseDot(step)).Err == nil {
		t.Fatal("assert failed: rt.Try(chartParseDot(step)).Err == nil")
	}
	if rt.Try(chartParseState("missing = 1\n/\\ not a variable")).Err == nil {
		t.Fatal("assert failed: rt.Try(chartParseState(\"missing = 1\\n/\\\\ not a variable\")).Err == nil")
	}
}
