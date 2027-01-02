package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ChartRegionCheck_StatechartDetectsImpossibleStartsBeforeDrawingArrows(t *testing.T) {
	labels, err := jsonx.Parse(`{"names":["A","B"],"keys":[["[\"a\"]","[\"b\"]"],["[\"a\"]","[\"b\"]"]],"sorted":[],"drawnLabels":[],"pathSteps":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	walked, err := jsonx.Parse(`{"starts":[0,1],"states":[{},{}],"from":[],"to":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	states, err := jsonx.Parse(`{"states":[{"path":["a"],"start":true},{"path":["b"],"start":true}]}`)
	if err != nil {
		t.Fatal(err)
	}
	lie, err := chartRegionsLie(tourRows([]jsonx.Value{states, states}), labels, walked, chartIndices([]int{0, 1}))
	if err != nil {
		t.Fatal(err)
	}
	if rt.Or(lie.AsString(), "") != "The regions chart starts at A a, B b, where the model never starts." {
		t.Fatal("assert failed: rt.Or(lie.AsString(), \"\") != \"The regions chart starts at A a, B b, where the model never starts.\"")
	}
}

func Test_ChartRegionCheck_StatechartRegionConditionsDistinguishUnionsIntersectionsAndOrderedTuples(t *testing.T) {
	keys, err := jsonx.Parse(`{"kind":"or","otherKeys":[["a"],["b"]]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !chartHolds(keys, []string{"a", "c"}) {
		t.Fatal("assert failed: !chartHolds(keys, []string{\"a\", \"c\"})")
	}
	if chartHolds(tourPut(keys, "kind", cockpitStr("and")), []string{"a", "c"}) {
		t.Fatal("assert failed: chartHolds(tourPut(keys, \"kind\", cockpitStr(\"and\")), []string{\"a\", \"c\"})")
	}
	exact, err := jsonx.Parse(`{"kind":"tuples","otherTuples":["[\"a\",\"b\"]"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !(chartHolds(exact, []string{"a", "b"}) && !chartHolds(exact, []string{"b", "a"})) {
		t.Fatal("assert failed: !(chartHolds(exact, []string{\"a\", \"b\"}) && !chartHolds(exact, []string{\"b\", \"a\"}))")
	}
	if rt.Try(chartUnkey("[1]")).Err == nil {
		t.Fatal("assert failed: rt.Try(chartUnkey(\"[1]\")).Err == nil")
	}
}

func Test_ChartRegionCheck_StatechartChecksSynchronizedStepsExtraMovesAndMissingMoves(t *testing.T) {
	labels, err := jsonx.Parse(`{"names":["A","B"],"keys":[["[\"a\"]","[\"b\"]"],["[\"a\"]","[\"b\"]"]],"sorted":[0],"drawnLabels":["go"],"pathSteps":[0],"together":["go"]}`)
	if err != nil {
		t.Fatal(err)
	}
	walked, err := jsonx.Parse(`{"starts":[0],"states":[{},{}],"from":[0],"to":[1]}`)
	if err != nil {
		t.Fatal(err)
	}
	area, err := jsonx.Parse(`{"arrows":[{"from":"[\"a\"]","to":"[\"b\"]","label":"go","condition":{"kind":"and","otherKeys":[["[\"a\"]"]]}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	regions := tourRows([]jsonx.Value{area, area})
	order := chartIndices([]int{0, 1})
	v, err := chartRegionsLie(regions, labels, walked, order)
	if err != nil {
		t.Fatal(err)
	}
	if !v.IsNull() {
		t.Fatal("assert failed: !v.IsNull()")
	}
	separate := tourPut(labels, "together", tourRows([]jsonx.Value{}))
	extra, err := chartRegionsLie(regions, separate, walked, order)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Or(extra.AsString(), "") != "The regions chart lets A a, B a go to A b, B a by go, which the model never does." {
		t.Fatal("assert failed: rt.Or(extra.AsString(), \"\") != \"The regions chart lets A a, B a go to A b, B a by go, which the model never does.\"")
	}
	missing, err := chartRegionsLie(tourRows([]jsonx.Value{jsonx.Value{}, jsonx.Value{}}), labels, walked, order)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Or(missing.AsString(), "") != "The model goes from A a, B a to A b, B b by go, which the regions chart cannot show." {
		t.Fatal("assert failed: rt.Or(missing.AsString(), \"\") != \"The model goes from A a, B a to A b, B b by go, which the regions chart cannot show.\"")
	}
}
