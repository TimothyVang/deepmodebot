package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ChartViewTests_StatechartNativeViewMapsOrderedRegionsNestedFunctionsAndActionWords(t *testing.T) {
	view, err := jsonx.Parse(`{"regions":[{"name":"Stage","path":"phase","split":"."},{"name":"Worker","path":"rm.r1"}],"steps":"words","group":"phase"}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := chartValidateView(view); err != nil {
		t.Fatal(err)
	}
	walked, err := jsonx.Parse(`{"states":[{"vars":{"phase":"Running.Wait","rm":{"kind":"function","keys":[{"kind":"model","name":"r1"}],"values":["ready"]}}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	graph, err := jsonx.Parse(`{"steps":[{"action":"ACallComesIn"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	answers, err := chartViewAnswers(graph, walked, view)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(cockpitStrings(answers, "names"), ",") != "Stage,Worker" {
		t.Fatal("assert failed: strings.Join(cockpitStrings(answers, \"names\"), \",\") != \"Stage,Worker\"")
	}
	var shape jsonx.Value = rulesRows(answers, "shapes")[0]
	if strings.Join(cockpitStrings(shape, "Stage"), "/") != "Running/Wait" {
		t.Fatal("assert failed: strings.Join(cockpitStrings(shape, \"Stage\"), \"/\") != \"Running/Wait\"")
	}
	if cockpitStrings(shape, "Worker")[0] != "ready" {
		t.Fatal("assert failed: cockpitStrings(shape, \"Worker\")[0] != \"ready\"")
	}
	if cockpitStrings(answers, "labels")[0] != "a call comes in" {
		t.Fatal("assert failed: cockpitStrings(answers, \"labels\")[0] != \"a call comes in\"")
	}
	if cockpitStrings(answers, "group")[0] != "Running.Wait" {
		t.Fatal("assert failed: cockpitStrings(answers, \"group\")[0] != \"Running.Wait\"")
	}
}

func Test_ChartViewTests_StatechartRejectsMalformedOrAmbiguousNativeViews(t *testing.T) {
	for _, raw := range []string{"{}", "{\"regions\":[]}", `{"regions":[{"path":"x","modulo":0}]}`, `{"regions":[{"path":"x","split":""}]}`, `{"regions":[{"path":"x","extra":true}]}`, `{"regions":[{"name":"A","path":"x"},{"name":"A","path":"y"}]}`, `{"regions":[{"path":"x"}],"colors":{"one":"invalid"}}`} {
		view, err := jsonx.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if rt.TryUnit(chartValidateView(view)).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(chartValidateView(view)).Err == nil")
		}
	}
	view, err := jsonx.Parse(`{"regions":[{"path":"absent"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	walked, err := jsonx.Parse(`{"states":[{"vars":{"x":0}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(chartViewAnswers(jsonx.Value{}, walked, view)).Err == nil {
		t.Fatal("assert failed: rt.Try(chartViewAnswers(jsonx.Value{}, walked, view)).Err == nil")
	}
}

func Test_ChartViewTests_StatechartNativeViewsParseOnlyForRenderedReports(t *testing.T) {
	_, _, _, path, err := chartCheckArgs([]string{"report", "a.tla", "--view", "test.json"})
	if err != nil {
		t.Fatal(err)
	}
	if path != "test.json" {
		t.Fatal("assert failed: path != \"test.json\"")
	}
	if rt.Try4(chartCheckArgs([]string{"check", "a.tla", "--view", "test.json"})).Err == nil {
		t.Fatal("assert failed: rt.Try4(chartCheckArgs([]string{\"check\", \"a.tla\", \"--view\", \"test.json\"})).Err == nil")
	}
	if rt.Try4(chartCheckArgs([]string{"a.tla", "--view", "a.json", "--view", "b.json"})).Err == nil {
		t.Fatal("assert failed: rt.Try4(chartCheckArgs([]string{\"a.tla\", \"--view\", \"a.json\", \"--view\", \"b.json\"})).Err == nil")
	}
	if rt.Try4(chartCheckArgs([]string{"a.tla", "--view", "callback.mjs"})).Err == nil {
		t.Fatal("assert failed: rt.Try4(chartCheckArgs([]string{\"a.tla\", \"--view\", \"callback.mjs\"})).Err == nil")
	}
}
