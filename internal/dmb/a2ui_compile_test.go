package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_A2uiCompile_A2UICompilationNormalizesDefaultsAndProjectsTimelineAndComparisonFindings(t *testing.T) {
	spec, err := jsonx.Parse(`{"title":"","metrics":[{}],"decisions":[{},{"choice":"wait"}],"suggestions":[{"evidence":[3,"abc"]},{}],"timeline":[{"time":"today","label":"ready"}],"comparison":[{"label":"size","delta":"-4"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	data := cockpitData(spec, "stamp")
	v, ok := data.Meta.Get("title")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "Deepmodebot Visual Cockpit" {
		t.Fatal("assert failed: v != \"Deepmodebot Visual Cockpit\"")
	}
	if !rt.Equal(data.Metrics[0].Value.AsInt(), new(0)) {
		t.Fatal("assert failed: !rt.Equal(data.Metrics[0].Value.AsInt(), new(0))")
	}
	if !(data.Suggestions[0].Selected && !data.Suggestions[1].Selected) {
		t.Fatal("assert failed: !(data.Suggestions[0].Selected && !data.Suggestions[1].Selected)")
	}
	if data.Suggestions[0].Evidence[0] != "3" {
		t.Fatal("assert failed: data.Suggestions[0].Evidence[0] != \"3\"")
	}
	if !(data.Decisions[0].ID == "d1" && data.Decisions[0].Choice == "Proceed") {
		t.Fatal("assert failed: !(data.Decisions[0].ID == \"d1\" && data.Decisions[0].Choice == \"Proceed\")")
	}
	if data.Decisions[1].Options[0] != "wait" {
		t.Fatal("assert failed: data.Decisions[1].Options[0] != \"wait\"")
	}
	if !(data.Findings[0].Severity == "P2" && data.Findings[0].Location == "today") {
		t.Fatal("assert failed: !(data.Findings[0].Severity == \"P2\" && data.Findings[0].Location == \"today\")")
	}
	if !(data.Findings[1].Category == "comparison" && data.Findings[1].Detail == "-4") {
		t.Fatal("assert failed: !(data.Findings[1].Category == \"comparison\" && data.Findings[1].Detail == \"-4\")")
	}
}

func Test_A2uiCompile_A2UICompilationBindsCardEventsToTheSurfaceDataModel(t *testing.T) {
	spec, err := jsonx.Parse(`{"decisions":[{"id":"my-id"}],"suggestions":[{}]}`)
	if err != nil {
		t.Fatal(err)
	}
	var doc jsonx.Value
	{
		{
			h := &Host{}
			h.Clock = sys.FixedClock()
			doc = a2uiCompile(h, spec, "a\"b")
		}
	}
	if !mcpBool(a2uiValidate(doc), "valid") {
		t.Fatal("assert failed: !mcpBool(a2uiValidate(doc), \"valid\")")
	}
	messages := rulesRows(doc, "messages")
	if len(messages) != 3 {
		t.Fatal("assert failed: len(messages) != 3")
	}
	v, ok := messages[0].Get("createSurface")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v, "surfaceId", "") != "a\"b" {
		t.Fatal("assert failed: boardDisplay(v, \"surfaceId\", \"\") != \"a\\\"b\"")
	}
	v2, ok2 := messages[1].Get("updateComponents")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	components := rulesRows(v2, "components")
	if boardDisplay(components[0], "id", "") != "root" {
		t.Fatal("assert failed: boardDisplay(components[0], \"id\", \"\") != \"root\"")
	}
	v3, ok3 := components[1].Get("action")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	v4, ok4 := v3.Get("event")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	context, ok5 := v4.Get("context")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(context, "decisionId", "") != "my-id" {
		t.Fatal("assert failed: boardDisplay(context, \"decisionId\", \"\") != \"my-id\"")
	}
	v5, ok6 := context.Get("choice")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v5, "@path", "") != "/decisions/0/choice" {
		t.Fatal("assert failed: boardDisplay(v5, \"@path\", \"\") != \"/decisions/0/choice\"")
	}
	v6, ok7 := components[3].Get("selected")
	if !ok7 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v6, "@path", "") != "/suggestions/0/selected" {
		t.Fatal("assert failed: boardDisplay(v6, \"@path\", \"\") != \"/suggestions/0/selected\"")
	}
	v7, ok8 := messages[2].Get("updateDataModel")
	if !ok8 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v7, "path", "") != "/" {
		t.Fatal("assert failed: boardDisplay(v7, \"path\", \"\") != \"/\"")
	}
	empty := cockpitComponents(cockpitData(jsonx.Value{}, ""))
	if boardDisplay(empty[1], "id", "") != "empty_note" {
		t.Fatal("assert failed: boardDisplay(empty[1], \"id\", \"\") != \"empty_note\"")
	}
	if boardDisplay(empty[3], "id", "") != "export_btn" {
		t.Fatal("assert failed: boardDisplay(empty[3], \"id\", \"\") != \"export_btn\"")
	}
}

func Test_A2uiCompile_A2UISuggestPreservesTotalsWarningTonesAndCoreModuleEvidence(t *testing.T) {
	report, err := jsonx.Parse(`{"root":"work/app","suggestions":[{}],"total_leverage_tasks":8,"overclaim_hits":2,"core_modules":[{"path":"src/db.rs","lines":500}]}`)
	if err != nil {
		t.Fatal(err)
	}
	spec := a2uiSuggestSpec(report)
	data := cockpitData(spec, "")
	if !strings.HasSuffix(boardDisplay(spec, "title", ""), "(app)") {
		t.Fatal("assert failed: !strings.HasSuffix(boardDisplay(spec, \"title\", \"\"), \"(app)\")")
	}
	if !(len(data.Metrics) == 6 && data.Metrics[2].Tone == "warn" && data.Metrics[3].Tone == "ok") {
		t.Fatal("assert failed: !(len(data.Metrics) == 6 && data.Metrics[2].Tone == \"warn\" && data.Metrics[3].Tone == \"ok\")")
	}
	if !(data.Metrics[4].Tone == "warn" && rt.Equal(data.Metrics[5].Value.AsString(), new("1/8"))) {
		t.Fatal("assert failed: !(data.Metrics[4].Tone == \"warn\" && rt.Equal(data.Metrics[5].Value.AsString(), new(\"1/8\")))")
	}
	if !(data.Findings[0].Location == "src/db.rs" && strings.HasPrefix(data.Findings[0].Detail, "500 lines")) {
		t.Fatal("assert failed: !(data.Findings[0].Location == \"src/db.rs\" && strings.HasPrefix(data.Findings[0].Detail, \"500 lines\"))")
	}
}
