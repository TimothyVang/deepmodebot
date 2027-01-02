package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ChartResult_ChartResultRestoresRuleOrderAndJoinsBrokenChecksToTheCorrectRun(t *testing.T) {
	prepared, err := jsonx.Parse(`{"spec":{"folder":"here","variables":["x"],"invariants":["Safe"],"deadlock":true,"properties":["NoDeadlock"]},"initialOnly":["NoDeadlock"]}`)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := prepared.Get("spec")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	all := chartAllRules(v)
	if boardDisplay(all[1], "name", "") != "CHECK_DEADLOCK" {
		t.Fatal("assert failed: boardDisplay(all[1], \"name\", \"\") != \"CHECK_DEADLOCK\"")
	}
	plan, err := jsonx.Parse(`{"states":{"distinct":2},"verdicts":[
        {"rule":{"kind":"property","name":"NoDeadlock"},"outcome":"broken","run":0},
        {"rule":{"kind":"deadlock","name":"CHECK_DEADLOCK"},"outcome":"holds"},
        {"rule":{"kind":"invariant","name":"Safe"},"outcome":"broken","run":1}
    ]}`)
	if err != nil {
		t.Fatal(err)
	}
	prop := `@!@!@STARTMSG 2108:1 @!@!@
Property NoDeadlock is violated by the initial state:
x = 1
@!@!@ENDMSG 2108 @!@!@
`
	inv := `@!@!@STARTMSG 2107:1 @!@!@
Invariant Safe is violated by the initial state:
x = 2
@!@!@ENDMSG 2107 @!@!@
`
	result, err := chartCheckedResult(prepared, all, plan, []string{prop, inv}, jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, jsonx.Value{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	rules := rulesRows(result, "rules")
	v2, ok2 := rules[0].Get("messages")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !(v2.IsObject() && rules[0].Lookup("trace") == nil) {
		t.Fatal("assert failed: !(v2.IsObject() && rules[0].Lookup(\"trace\") == nil)")
	}
	if !(boardDisplay(rules[1], "outcome", "") == "holds" && rules[1].Lookup("messages") == nil) {
		t.Fatal("assert failed: !(boardDisplay(rules[1], \"outcome\", \"\") == \"holds\" && rules[1].Lookup(\"messages\") == nil)")
	}
	var property jsonx.Value = rulesRows(result, "properties")[0]
	if !mcpBool(property, "initialOnly") {
		t.Fatal("assert failed: !mcpBool(property, \"initialOnly\")")
	}
	v3, ok3 := property.Get("messages")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !v3.IsObject() {
		t.Fatal("assert failed: !v3.IsObject()")
	}
	v4, ok4 := property.Get("bug")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if !(boardDisplay(v4, "start", "") == "1" && property.Lookup("trace") == nil) {
		t.Fatal("assert failed: !(boardDisplay(v4, \"start\", \"\") == \"1\" && property.Lookup(\"trace\") == nil)")
	}
	if len(rulesRows(result, "paths")) != 1 {
		t.Fatal("assert failed: len(rulesRows(result, \"paths\")) != 1")
	}
	v5, ok5 := result.Get("graph")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if len(cockpitStrings(v5, "stateOrder")) != 2 {
		t.Fatal("assert failed: len(cockpitStrings(v5, \"stateOrder\")) != 2")
	}
	v6, ok6 := result.Get("runs")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	if boardRenderScore(v6, chartRuleKey(all[0])) != 1 {
		t.Fatal("assert failed: boardRenderScore(v6, chartRuleKey(all[0])) != 1")
	}
	v7, ok7 := result.Get("runs")
	if !ok7 {
		t.Fatal(rt.NotFound{})
	}
	if v7.Lookup(chartRuleKey(all[1])) != nil {
		t.Fatal("assert failed: v7.Lookup(chartRuleKey(all[1])) != nil")
	}
	v8, ok8 := result.Get("runs")
	if !ok8 {
		t.Fatal(rt.NotFound{})
	}
	v9, ok9 := v8.Get(chartRuleKey(all[2]))
	if !ok9 {
		t.Fatal(rt.NotFound{})
	}
	if v9.Encode() != "0" {
		t.Fatal("assert failed: v9.Encode() != \"0\"")
	}
	if !(len(cockpitStrings(result, "outputs")) == 2 && result.Lookup("drawing") == nil) {
		t.Fatal("assert failed: !(len(cockpitStrings(result, \"outputs\")) == 2 && result.Lookup(\"drawing\") == nil)")
	}
}

func Test_ChartResult_ChartResultKeepsAPartialDumpAndStoppedRunSeparateFromTraceOnlyPaths(t *testing.T) {
	prepared, err := jsonx.Parse(`{"spec":{"deadlock":true,"variables":["x"]}}`)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := prepared.Get("spec")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	all := chartAllRules(v)
	plan, err := jsonx.Parse(`{"states":{"distinct":1},"verdicts":[{"rule":{"kind":"deadlock","name":"NoDeadlock"},"outcome":"not checked"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	graph, err := jsonx.Parse(`{"states":{"A":{"vars":{"x":1}}},"stateOrder":["A"],"steps":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	stop, err := jsonx.Parse(`{"status":null,"message":"stopped"}`)
	if err != nil {
		t.Fatal(err)
	}
	drawing, err := jsonx.Parse("{\"status\":12}")
	if err != nil {
		t.Fatal(err)
	}
	result, err := chartCheckedResult(prepared, all, plan, []string{"partial"}, graph, jsonx.Value{}, drawing, stop, 1)
	if err != nil {
		t.Fatal(err)
	}
	if result.Lookup("paths") != nil {
		t.Fatal("assert failed: result.Lookup(\"paths\") != nil")
	}
	v2, ok2 := result.Get("drawing")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if boardRenderScore(v2, "status") != 12 {
		t.Fatal("assert failed: boardRenderScore(v2, \"status\") != 12")
	}
	v3, ok3 := result.Get("stop")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v3, "message", "") != "stopped" {
		t.Fatal("assert failed: boardDisplay(v3, \"message\", \"\") != \"stopped\"")
	}
	v4, ok4 := result.Get("graph")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if cockpitStrings(v4, "stateOrder")[0] != "A" {
		t.Fatal("assert failed: cockpitStrings(v4, \"stateOrder\")[0] != \"A\"")
	}
}
