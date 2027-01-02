package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ChartModel_StatechartChecksRejectAmbiguousBehaviorAndPreserveNonCheckSections(t *testing.T) {
	config, err := jsonx.Parse(`{"spec":"Spec","init":"Init"}`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(chartReadChecks("a.cfg", config)).Err == nil {
		t.Fatal("assert failed: rt.Try(chartReadChecks(\"a.cfg\", config)).Err == nil")
	}
	if rt.Try(chartReadChecks("a.cfg", jsonx.Value{})).Err == nil {
		t.Fatal("assert failed: rt.Try(chartReadChecks(\"a.cfg\", jsonx.Value{})).Err == nil")
	}
	cfg, err := jsonx.Parse(`{"init":"I","checkDeadlock":false,"sections":[{"key":"INIT","tokens":["I"]},{"key":"INVARIANT"},{"key":"PROPERTY"},{"key":"CHECK_DEADLOCK"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	checks, err := chartReadChecks("a.cfg", cfg)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := checks.Get("deadlock")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v.AsBool(), new(false))")
	}
	v2, ok2 := checks.Get("written")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if chartConfigText(v2, []string{"NEXT N"}) != "INIT I\nNEXT N" {
		t.Fatal("assert failed: chartConfigText(v2, []string{\"NEXT N\"}) != \"INIT I\\nNEXT N\"")
	}
}

func Test_ChartModel_StatechartResolvesSANYReferencesInUIDOrderAndAppliesConstantOverrides(t *testing.T) {
	xml := "<modules><RootModule>M</RootModule><context>"
	xml += "<entry><UID>12</UID><OpDeclNode><kind>3</kind><uniquename>y</uniquename></OpDeclNode></entry>"
	xml += "<entry><UID>4</UID><OpDeclNode><kind>3</kind><uniquename>&#120;</uniquename></OpDeclNode></entry>"
	xml += "<entry><UID>5</UID><UserDefinedOpKind><uniquename>P</uniquename><level>1</level></UserDefinedOpKind></entry>"
	xml += "<entry><UID>6</UID><ModuleNode><uniquename>M</uniquename><OpDeclNodeRef><UID>12</UID></OpDeclNodeRef>"
	xml += "<OpDeclNodeRef><UID>4</UID></OpDeclNodeRef><UserDefinedOpKindRef><UID>5</UID></UserDefinedOpKindRef></ModuleNode></entry></context></modules>"
	sany := chartReadSany(xml)
	checks, err := jsonx.Parse(`{"invariants":["Safe"],"properties":["Q","Q","Absent"],"written":[{"key":"CONSTANT","tokens":["Q","<-","P"]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	spec := chartReadSpec("M", sany, checks)
	if strings.Join(chartInitialOnlyProperties(sany, spec), ",") != "Q" {
		t.Fatal("assert failed: strings.Join(chartInitialOnlyProperties(sany, spec), \",\") != \"Q\"")
	}
	run := chartRun(spec, "tag")
	if !strings.Contains(run, `ChartBroken == (IF ~Safe THEN {"Safe"} ELSE {}) \cup {}`) {
		t.Fatal("assert failed: !strings.Contains(run, `ChartBroken == (IF ~Safe THEN {\"Safe\"} ELSE {}) \\cup {}`)")
	}
	if !strings.Contains(run, "PrintT(<<\"tag\", <<x, y>>, ChartBroken>>)") {
		t.Fatal("assert failed: !strings.Contains(run, \"PrintT(<<\\\"tag\\\", <<x, y>>, ChartBroken>>)\")")
	}
	if !strings.Contains(chartBoundRun("M"), "ChartTLC!TLCGet(\"distinct\"), 100000)") {
		t.Fatal("assert failed: !strings.Contains(chartBoundRun(\"M\"), \"ChartTLC!TLCGet(\\\"distinct\\\"), 100000)\")")
	}
}
