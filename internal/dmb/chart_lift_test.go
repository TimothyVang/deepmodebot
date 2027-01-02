package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_ChartLift_StatechartLiftsCommonExitsAtTheShallowestParentAndRetainsLocalActions(t *testing.T) {
	chart, err := jsonx.Parse(`{"regions":[{"states":[{"path":["P","Q","a"]},{"path":["P","Q","b"]},{"path":["P","c"]}],"steps":[{"from":["P","Q","a"],"to":["X"],"label":"quit"},{"from":["P","Q","b"],"to":["X"],"label":"quit"},{"from":["P","c"],"to":["X"],"label":"quit"},{"from":["P","c"],"to":["P","Q","a"],"label":"enter"}]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	steps := rulesRows(rulesRows(chartLift(chart), "regions")[0], "steps")
	if !(len(steps) == 2 && boardDisplay(steps[0], "label", "") == "enter") {
		t.Fatal("assert failed: !(len(steps) == 2 && boardDisplay(steps[0], \"label\", \"\") == \"enter\")")
	}
	if strings.Join(cockpitStrings(steps[1], "from"), "/") != "P" {
		t.Fatal("assert failed: strings.Join(cockpitStrings(steps[1], \"from\"), \"/\") != \"P\"")
	}
}

func Test_ChartLift_StatechartCombinesArrowsOnlyWhenPathsAndConditionsAgree(t *testing.T) {
	r, err := jsonx.Parse(`{"states":[],"steps":[{"from":["A"],"to":["B"],"label":"go"},{"from":["A"],"to":["B"],"label":"skip","when":"ok"},{"from":["A"],"to":["B"],"label":"move"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	steps := rulesRows(chartLiftSteps(r), "steps")
	if !(len(steps) == 2 && boardDisplay(steps[0], "label", "") == "go or move") {
		t.Fatal("assert failed: !(len(steps) == 2 && boardDisplay(steps[0], \"label\", \"\") == \"go or move\")")
	}
	if boardDisplay(steps[1], "when", "") != "ok" {
		t.Fatal("assert failed: boardDisplay(steps[1], \"when\", \"\") != \"ok\"")
	}
}
