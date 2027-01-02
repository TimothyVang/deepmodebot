package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_ChartReport_StatechartReportCoversALoopingCounterexampleWithNestedNames(t *testing.T) {
	input, err := jsonx.Parse(`{"result":{"spec":{"module":"M"},"graph":{"states":{"x":{}},"steps":[{"to":"x"}]}},"chart":{"regions":[{"states":[{}],"steps":[{}]}]},"found":[{"rule":{"kind":"property","name":"Live"},"path":[{}],"loop":0}],"stories":[[{"state":{"":["Idle"]}},{"step":"Start","state":{"A":["Busy","Run"]}}]]}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := chartReport(input)
	if err != nil {
		t.Fatal(err)
	}
	if v != `# M

TLC reached 1 states and 1 steps. The chart draws 1 states and 1 arrows.

## Live breaks
TLC's counterexample is in tlc-Live.out. It has 1 step:
0. Idle
1. Start: A Busy / Run
The run loops through "Idle" and "A Busy / Run" forever.` {
		t.Fatal("assert failed: v != `# M\n\nTLC reached 1 states and 1 steps. The chart draws 1 states and 1 arrows.\n\n## Live breaks\nTLC's counterexample is in tlc-Live.out. It has 1 step:\n0. Idle\n1. Start: A Busy / Run\nThe run loops through \"Idle\" and \"A Busy / Run\" forever.`")
	}
}

func Test_ChartReport_StatechartReportDistinguishesAMissingChartAndAStoppedRerun(t *testing.T) {
	input, err := jsonx.Parse(`{"result":{"spec":{"module":"Huge"},"paths":[],"states":{"distinct":1500,"complete":true},"rules":[{"rule":{"name":"Safe"},"outcome":"not checked"}],"stop":{"status":null,"message":"halt"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := chartReport(input)
	if err != nil {
		t.Fatal(err)
	}
	if v != "# Huge\n\nTLC reached 1,500 states, more than the chart budget of 500, so the command wrote no chart.mmd.\n\n## Rules not checked\nSafe\nTLC stopped with exit null before it checked this rule:\n```\nhalt\n```" {
		t.Fatal("assert failed: v != \"# Huge\\n\\nTLC reached 1,500 states, more than the chart budget of 500, so the command wrote no chart.mmd.\\n\\n## Rules not checked\\nSafe\\nTLC stopped with exit null before it checked this rule:\\n```\\nhalt\\n```\"")
	}
}
