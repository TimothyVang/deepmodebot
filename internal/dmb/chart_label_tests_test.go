package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ChartLabelTests_StatechartLabelsSortEdgesAndSummarizeRegionChanges(t *testing.T) {
	graph, err := jsonx.Parse(`{"states":{"a":{"vars":{"x":0},"start":true},"b":{"vars":{"x":1}},"c":{"vars":{"x":2},"breaks":[{"kind":"invariant","name":"Safe"}]}},"steps":[{"from":"a","to":"c","action":"Both"},{"from":"a","to":"b","action":"One"},{"from":"b","to":"c","action":"Other"},{"from":"c","to":"a","action":"Hide"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	walked, err := chartWalk(graph)
	if err != nil {
		t.Fatal(err)
	}
	rank, _ := chartDrawOrder(walked).Get("rank")
	answers, err := jsonx.Parse(`{"names":["x","y"],"shapes":[{"x":["X0"],"y":["Y0"]},{"x":["X1","child"],"y":["Y0"]},{"x":["X1","child"],"y":["Y1"]}],"labels":["Change","Flip","Flip",null],"group":[null,null,null]}`)
	if err != nil {
		t.Fatal(err)
	}
	found := tourRows(chartBugs(graph, walked))
	labels, err := chartLabelGraph(graph, walked, answers, rank, found)
	if err != nil {
		t.Fatal(err)
	}
	if jsonField(labels, "kinds") != "[[0,1,1],[0,0,1]]" {
		t.Fatal("assert failed: jsonField(labels, \"kinds\") != \"[[0,1,1],[0,0,1]]\"")
	}
	if jsonField(labels, "sizes") != "[2,2]" {
		t.Fatal("assert failed: jsonField(labels, \"sizes\") != \"[2,2]\"")
	}
	if jsonField(labels, "sorted") != "[1,0,2]" {
		t.Fatal("assert failed: jsonField(labels, \"sorted\") != \"[1,0,2]\"")
	}
	if jsonField(labels, "pathSteps") != "[1,0,0,0]" {
		t.Fatal("assert failed: jsonField(labels, \"pathSteps\") != \"[1,0,0,0]\"")
	}
	if jsonField(labels, "together") != "[\"Change\"]" {
		t.Fatal("assert failed: jsonField(labels, \"together\") != \"[\\\"Change\\\"]\"")
	}
	if jsonField(labels, "notes") != `["The step Flip changes only one of x and y at a time.","The step Change changes x and y at the same time."]` {
		t.Fatal("assert failed: jsonField(labels, \"notes\") != `[\"The step Flip changes only one of x and y at a time.\",\"The step Change changes x and y at the same time.\"]`")
	}
	parents, err := chartAsParents(walked, answers)
	if err != nil {
		t.Fatal(err)
	}
	if jsonField(rulesRows(parents, "shapes")[1], "") != `["x X1","x child","y Y0"]` {
		t.Fatal("assert failed: jsonField(rulesRows(parents, \"shapes\")[1], \"\") != `[\"x X1\",\"x child\",\"y Y0\"]`")
	}
	stories, err := chartStories(graph, found, walked, labels)
	if err != nil {
		t.Fatal(err)
	}
	if !stories.IsList() {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	items := stories.Items()
	if len(items) != 1 {
		t.Fatal("assert failed: len(items) != 1")
	}
	value := items[0]
	if !value.IsList() {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	story := value.Items()
	if !(len(story) == 2 && boardDisplay(story[1], "step", "") == "Change") {
		t.Fatal("assert failed: !(len(story) == 2 && boardDisplay(story[1], \"step\", \"\") == \"Change\")")
	}
	v, _ := story[1].Get("state")
	if !rt.Equal(v, rulesRows(answers, "shapes")[2]) {
		t.Fatal("assert failed: !rt.Equal(v, rulesRows(answers, \"shapes\")[2])")
	}
}

func Test_ChartLabelTests_StatechartRejectsAHiddenFailurePathOrHiddenLoopExit(t *testing.T) {
	graph, err := jsonx.Parse(`{"states":{"a":{"vars":{"x":0},"start":true},"b":{"vars":{"x":1},"breaks":[{"kind":"property","name":"Safe"}]}},"steps":[{"from":"a","to":"b","action":"Move"},{"from":"b","to":"a","action":"Exit"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	walked, err := chartWalk(graph)
	if err != nil {
		t.Fatal(err)
	}
	rank, _ := chartDrawOrder(walked).Get("rank")
	answers, err := jsonx.Parse(`{"names":[""],"shapes":[{"":["A"]},{"":["B"]}],"labels":[null,"Exit"],"group":[null,null]}`)
	if err != nil {
		t.Fatal(err)
	}
	bugs := chartBugs(graph, walked)
	if rt.Try(chartLabelGraph(graph, walked, answers, rank, tourRows(bugs))).Err == nil {
		t.Fatal("assert failed: rt.Try(chartLabelGraph(graph, walked, answers, rank, tourRows(bugs))).Err == nil")
	}
	hidden := tourPut(answers, "labels", tourRows([]jsonx.Value{cockpitStr("Move"), jsonx.Value{}}))
	looped := tourPut(bugs[0], "loop", cockpitNum(1))
	v, _ := walked.Get("index")
	members, err := chartLoopOf(looped, v)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(members) == 1 && members[0] == 1) {
		t.Fatal("assert failed: !(len(members) == 1 && members[0] == 1)")
	}
	if _, err := chartLabelGraph(graph, walked, hidden, rank, tourRows([]jsonx.Value{looped})); err != nil {
		failure := err.(UsageError)
		if failure.Message != "The view's step() returned null for the step Exit that changes x. It is on the path to the Safe bug or leaves its loop, so label it." {
			t.Fatal("assert failed: failure.Message != \"The view's step() returned null for the step Exit that changes x. It is on the path to the Safe bug or leaves its loop, so label it.\"")
		}
		return
	}
	if !false {
		t.Fatal("assert failed: !false")
	}
}
