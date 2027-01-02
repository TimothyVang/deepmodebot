package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ChartJudge_ChartJudgeChecksTheOriginalConfigEvenWithoutRules(t *testing.T) {
	v, err := jsonx.Parse(`{"all":[],"runs":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := chartJudge(v)
	if err != nil {
		t.Fatal(err)
	}
	v2, ok := plan.Get("next")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if mcpBool(v2, "bounded") {
		t.Fatal("assert failed: mcpBool(v2, \"bounded\")")
	}
	v3, ok2 := plan.Get("next")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if len(rulesRows(v3, "extra")) != 0 {
		t.Fatal("assert failed: len(rulesRows(v3, \"extra\")) != 0")
	}
	v4, err := jsonx.Parse(`{"all":[],"runs":[{"status":0,"distinct":2}]}`)
	if err != nil {
		t.Fatal(err)
	}
	result, err := chartJudge(v4)
	if err != nil {
		t.Fatal(err)
	}
	if result.Lookup("next") != nil {
		t.Fatal("assert failed: result.Lookup(\"next\") != nil")
	}
	v5, ok3 := result.Get("states")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !mcpBool(v5, "complete") {
		t.Fatal("assert failed: !mcpBool(v5, \"complete\")")
	}
}

func Test_ChartJudge_ChartJudgeRerunsWithChartBoundAndKeepsUncheckedStatesAtTheLimit(t *testing.T) {
	input, err := jsonx.Parse(`{"all":[{"kind":"deadlock","name":"Dead"},{"kind":"invariant","name":"Safe"},{"kind":"property","name":"Valid"}],"runs":[{"status":11,"distinct":45,"initial":5,"broke":{"kind":"invariant","name":"Valid"}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := chartJudge(input)
	if err != nil {
		t.Fatal(err)
	}
	next, ok := plan.Get("next")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !(mcpBool(next, "bounded") && mcpBool(next, "deadlock")) {
		t.Fatal("assert failed: !(mcpBool(next, \"bounded\") && mcpBool(next, \"deadlock\"))")
	}
	if strings.Join(cockpitStrings(next, "extra"), ";") != "INVARIANT Safe;CONSTRAINT ChartBound" {
		t.Fatal("assert failed: strings.Join(cockpitStrings(next, \"extra\"), \";\") != \"INVARIANT Safe;CONSTRAINT ChartBound\"")
	}
	runs := rulesRows(input, "runs")
	v, err := jsonx.Parse(`{"status":0,"distinct":100000,"initial":1}`)
	if err != nil {
		t.Fatal(err)
	}
	runs = append(runs, v)
	result, err := chartJudge(tourPut(input, "runs", tourRows(runs)))
	if err != nil {
		t.Fatal(err)
	}
	states, ok2 := result.Get("states")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !(mcpBool(states, "cut") && !mcpBool(states, "complete") && boardRenderScore(states, "initial") == 5) {
		t.Fatal("assert failed: !(mcpBool(states, \"cut\") && !mcpBool(states, \"complete\") && boardRenderScore(states, \"initial\") == 5)")
	}
	verdicts := rulesRows(result, "verdicts")
	if !(len(verdicts) == 3 && boardRenderScore(verdicts[0], "run") == 0) {
		t.Fatal("assert failed: !(len(verdicts) == 3 && boardRenderScore(verdicts[0], \"run\") == 0)")
	}
	if boardDisplay(verdicts[1], "outcome", "") != "not checked" {
		t.Fatal("assert failed: boardDisplay(verdicts[1], \"outcome\", \"\") != \"not checked\"")
	}
}

func Test_ChartJudge_ChartJudgeSplitsTemporalPropertiesInOrderAfterAFullExploration(t *testing.T) {
	input, err := jsonx.Parse(`{"all":[{"kind":"property","name":"A"},{"kind":"deadlock","name":"Dead"},{"kind":"property","name":"B"}],"runs":[{"status":13,"broke":{"kind":"temporal"}},{"status":0}]}`)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := chartJudge(input)
	if err != nil {
		t.Fatal(err)
	}
	next, ok := plan.Get("next")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !(!mcpBool(next, "bounded") && !mcpBool(next, "deadlock")) {
		t.Fatal("assert failed: !(!mcpBool(next, \"bounded\") && !mcpBool(next, \"deadlock\"))")
	}
	if strings.Join(cockpitStrings(next, "extra"), ";") != "PROPERTY B" {
		t.Fatal("assert failed: strings.Join(cockpitStrings(next, \"extra\"), \";\") != \"PROPERTY B\"")
	}
	runs := rulesRows(input, "runs")
	v, err := jsonx.Parse(`{"status":13,"broke":{"kind":"temporal"}}`)
	if err != nil {
		t.Fatal(err)
	}
	runs = append(runs, v)
	result, err := chartJudge(tourPut(input, "runs", tourRows(runs)))
	if err != nil {
		t.Fatal(err)
	}
	verdicts := rulesRows(result, "verdicts")
	if !(len(verdicts) == 3 && boardRenderScore(verdicts[2], "run") == 2) {
		t.Fatal("assert failed: !(len(verdicts) == 3 && boardRenderScore(verdicts[2], \"run\") == 2)")
	}
	if boardDisplay(verdicts[2], "outcome", "") != "broken" {
		t.Fatal("assert failed: boardDisplay(verdicts[2], \"outcome\", \"\") != \"broken\"")
	}
}

func Test_ChartJudge_ChartJudgeDistinguishesStoppedAndUnmatchedRuns(t *testing.T) {
	v, err := jsonx.Parse(`{"all":[{"kind":"invariant","name":"I"}],"runs":[{"status":null}]}`)
	if err != nil {
		t.Fatal(err)
	}
	stopped, err := chartJudge(v)
	if err != nil {
		t.Fatal(err)
	}
	if !(mcpBool(stopped, "stopped") && boardDisplay(rulesRows(stopped, "verdicts")[0], "outcome", "") == "not checked") {
		t.Fatal("assert failed: !(mcpBool(stopped, \"stopped\") && boardDisplay(rulesRows(stopped, \"verdicts\")[0], \"outcome\", \"\") == \"not checked\")")
	}
	v2, err := jsonx.Parse(`{"all":[],"runs":[{"status":12}]}`)
	if err != nil {
		t.Fatal(err)
	}
	result, err := chartJudge(v2)
	if err != nil {
		t.Fatal(err)
	}
	if !mcpBool(result, "unmatched") {
		t.Fatal("assert failed: !mcpBool(result, \"unmatched\")")
	}
}
