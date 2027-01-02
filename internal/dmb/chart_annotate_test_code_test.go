package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ChartAnnotateTest_ChartAnnotationBuildsSharedPathsAndStutteringPropertyTracesWithoutADump(t *testing.T) {
	input, err := jsonx.Parse(`{
        "spec":{"variables":["x"]},
        "rules":[{"rule":{"kind":"invariant","name":"Safe"},"outcome":"broken",
          "trace":[{"vars":{"x":1}},{"action":"Next","vars":{"x":2}}]}],
        "properties":[{"outcome":"broken","initialOnly":true,"trace":{"loop":1,
          "seq":[{"vars":{"x":1}},{"action":"Next","vars":{"x":2}}]}},
          {"outcome":"broken","trace":{"seq":[{"vars":{"x":2}}]}}]
    }`)
	if err != nil {
		t.Fatal(err)
	}
	out, err := chartAnnotate(input)
	if err != nil {
		t.Fatal(err)
	}
	graph, ok := out.Get("graph")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if len(rulesRows(graph, "steps")) != 1 {
		t.Fatal("assert failed: len(rulesRows(graph, \"steps\")) != 1")
	}
	if len(rulesRows(out, "paths")) != 1 {
		t.Fatal("assert failed: len(rulesRows(out, \"paths\")) != 1")
	}
	v, ok2 := graph.Get("states")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	last, ok3 := v.Get("1")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !mcpBool(last, "start") {
		t.Fatal("assert failed: !mcpBool(last, \"start\")")
	}
	if len(rulesRows(last, "breaks")) != 1 {
		t.Fatal("assert failed: len(rulesRows(last, \"breaks\")) != 1")
	}
	var prop jsonx.Value = rulesRows(out, "properties")[0]
	if !(mcpBool(prop, "initialOnly") && prop.Lookup("trace") == nil) {
		t.Fatal("assert failed: !(mcpBool(prop, \"initialOnly\") && prop.Lookup(\"trace\") == nil)")
	}
	v2, ok4 := prop.Get("bug")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if !mcpBool(v2, "stutters") {
		t.Fatal("assert failed: !mcpBool(v2, \"stutters\")")
	}
	v3, ok5 := prop.Get("bug")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(rulesRows(v3, "path")[0], "state", "") != "1" {
		t.Fatal("assert failed: boardDisplay(rulesRows(v3, \"path\")[0], \"state\", \"\") != \"1\"")
	}
}

func Test_ChartAnnotateTest_ChartAnnotationSeparatesExcludedDestinationsAndMergesPendingInvariantMarks(t *testing.T) {
	input, err := jsonx.Parse(`{
        "spec":{"variables":["x"],"written":[{"key":"ACTION_CONSTRAINT"}]},
        "graph":{"states":{"A":{"vars":{"x":0}},"B":{"vars":{"x":1}}},"stateOrder":["A","B"],"steps":[]},
        "marks":[{"values":[1],"broken":["Other","Unknown"]},{"values":[2],"broken":["Safe"]}],
        "rules":[{"rule":{"kind":"invariant","name":"Safe"},"outcome":"broken",
            "trace":[{"vars":{"x":0}},{"action":"Move","vars":{"x":1}}]},
            {"rule":{"kind":"invariant","name":"Other"},"outcome":"broken",
            "trace":[{"vars":{"x":0}},{"action":"Next","vars":{"x":2}}]}]
    }`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := chartAnnotate(input)
	if err != nil {
		t.Fatal(err)
	}
	graph, ok := v.Get("graph")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	states, ok2 := graph.Get("states")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v2, ok3 := states.Get("B")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if len(rulesRows(v2, "breaks")) != 1 {
		t.Fatal("assert failed: len(rulesRows(v2, \"breaks\")) != 1")
	}
	excluded, ok4 := states.Get("past B Move A")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if !mcpBool(excluded, "excluded") {
		t.Fatal("assert failed: !mcpBool(excluded, \"excluded\")")
	}
	if len(rulesRows(excluded, "breaks")) != 2 {
		t.Fatal("assert failed: len(rulesRows(excluded, \"breaks\")) != 2")
	}
	v3, ok5 := states.Get("past 3")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if len(rulesRows(v3, "breaks")) != 2 {
		t.Fatal("assert failed: len(rulesRows(v3, \"breaks\")) != 2")
	}
	if len(rulesRows(graph, "steps")) != 2 {
		t.Fatal("assert failed: len(rulesRows(graph, \"steps\")) != 2")
	}
	partial, err := chartAnnotate(tourPut(input, "drawing", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitNum(1)}})))
	if err != nil {
		t.Fatal(err)
	}
	v4, ok6 := partial.Get("graph")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	if len(rulesRows(v4, "steps")) != 0 {
		t.Fatal("assert failed: len(rulesRows(v4, \"steps\")) != 0")
	}
}

func Test_ChartAnnotateTest_ChartAnnotationMarksDeadEndsAndRejectsIncompleteCounterexamples(t *testing.T) {
	input, err := jsonx.Parse(`{
        "spec":{"variables":["x"]},
        "graph":{"states":{"A":{"vars":{"x":0}},"B":{"vars":{"x":1}}},"stateOrder":["A","B"],
                 "steps":[{"from":"A","to":"B","action":"Next"}]},
        "rules":[{"rule":{"kind":"deadlock","name":"NoDeadlock"},"outcome":"broken"}]
    }`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := chartAnnotate(input)
	if err != nil {
		t.Fatal(err)
	}
	v2, ok := v.Get("graph")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	states, ok2 := v2.Get("states")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v3, ok3 := states.Get("A")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if len(rulesRows(v3, "breaks")) != 0 {
		t.Fatal("assert failed: len(rulesRows(v3, \"breaks\")) != 0")
	}
	v4, ok4 := states.Get("B")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if len(rulesRows(v4, "breaks")) != 1 {
		t.Fatal("assert failed: len(rulesRows(v4, \"breaks\")) != 1")
	}
	var rule jsonx.Value = rulesRows(input, "rules")[0]
	v5, err := jsonx.Parse(`[{"vars":{"x":9}},{"vars":{"x":0}}]`)
	if err != nil {
		t.Fatal(err)
	}
	bad := tourPut(rule, "trace", v5)
	if rt.Try(chartAnnotate(tourPut(input, "rules", tourRows([]jsonx.Value{bad})))).Err == nil {
		t.Fatal("assert failed: rt.Try(chartAnnotate(tourPut(input, \"rules\", tourRows([]jsonx.Value{bad})))).Err == nil")
	}
}
