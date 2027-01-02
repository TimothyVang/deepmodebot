package dmb

import (
	"strconv"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_A2uiGrill_GrillCustomSurfacesPreserveExplicitNullsAndFillOnlyAbsentMetadata(t *testing.T) {
	value, err := jsonx.Parse(`{"title":null,"subtitle":"","custom":true}`)
	if err != nil {
		t.Fatal(err)
	}
	custom := a2uiGrillDefault(value, "/repo", "repo")
	v, ok := custom.Get("title")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !(v.IsNull() && boardDisplay(custom, "subtitle", "") == "") {
		t.Fatal("assert failed: !(v.IsNull() && boardDisplay(custom, \"subtitle\", \"\") == \"\")")
	}
	if !(boardDisplay(custom, "mode_badge", "") == "A2UI 1.0 · grill" && mcpBool(custom, "custom")) {
		t.Fatal("assert failed: !(boardDisplay(custom, \"mode_badge\", \"\") == \"A2UI 1.0 · grill\" && mcpBool(custom, \"custom\"))")
	}
	v2, err := jsonx.Parse("{}")
	if err != nil {
		t.Fatal(err)
	}
	blank := a2uiGrillDefault(v2, "/project", "project")
	if boardDisplay(blank, "title", "") != "Decision & Plan Grill Cockpit (project)" {
		t.Fatal("assert failed: boardDisplay(blank, \"title\", \"\") != \"Decision & Plan Grill Cockpit (project)\"")
	}
	if boardDisplay(blank, "subtitle", "") != "/project" {
		t.Fatal("assert failed: boardDisplay(blank, \"subtitle\", \"\") != \"/project\"")
	}
	if value2 := a2uiGrillDefault(jsonx.Value{}, "/repo", "repo"); !value2.IsNull() {
		t.Fatal("assert failed: !value2.IsNull()")
	}
}

func Test_A2uiGrill_GrillDiffFindingsRetainPriorityOrderAndLimitCommentPreviewsToFifteen(t *testing.T) {
	var comments []string
	for i := 1; i < 18; i++ {
		comments = append(comments, `{"path":"main.rs","line":`+strconv.Itoa(i)+`,"text":"note"}`)
	}
	v, err := jsonx.Parse(`{"sensitive_paths":["auth.rs"],"toy_shortcuts":[{"kind":"stub","critical":true,"path":"src.rs","line":4,"text":"example"},{}],"workaround_smells":[{}],"added_comment_count":17,"lines_added":19,"lines_deleted":2,"file_count":3,"measured_size":"M","toy_shortcut_count":2}`)
	if err != nil {
		t.Fatal(err)
	}
	fields := decisionFields(v)
	v2, err := jsonx.Parse("[" + strings.Join(comments, ",") + "]")
	if err != nil {
		t.Fatal(err)
	}
	fields.Insert("added_comments", v2)
	spec := a2uiGrillDiff("/project", "project", rulesObj(fields))
	rows := rulesRows(spec, "findings")
	if !(len(rows) == 19 && boardDisplay(rows[0], "category", "") == "sensitive-path") {
		t.Fatal("assert failed: !(len(rows) == 19 && boardDisplay(rows[0], \"category\", \"\") == \"sensitive-path\")")
	}
	if !(boardDisplay(rows[1], "location", "") == "src.rs:4" && boardDisplay(rows[1], "severity", "") == "P0") {
		t.Fatal("assert failed: !(boardDisplay(rows[1], \"location\", \"\") == \"src.rs:4\" && boardDisplay(rows[1], \"severity\", \"\") == \"P0\")")
	}
	if !(boardDisplay(rows[2], "category", "") == "shortcut" && boardDisplay(rows[2], "severity", "") == "P1") {
		t.Fatal("assert failed: !(boardDisplay(rows[2], \"category\", \"\") == \"shortcut\" && boardDisplay(rows[2], \"severity\", \"\") == \"P1\")")
	}
	if !(boardDisplay(rows[3], "category", "") == "smell" && boardDisplay(rows[3], "location", "") == ":null") {
		t.Fatal("assert failed: !(boardDisplay(rows[3], \"category\", \"\") == \"smell\" && boardDisplay(rows[3], \"location\", \"\") == \":null\")")
	}
	if !(boardDisplay(rows[18], "location", "") == "main.rs:15" && boardDisplay(rows[18], "severity", "") == "P2") {
		t.Fatal("assert failed: !(boardDisplay(rows[18], \"location\", \"\") == \"main.rs:15\" && boardDisplay(rows[18], \"severity\", \"\") == \"P2\")")
	}
	metrics := rulesRows(spec, "metrics")
	if !(len(metrics) == 6 && boardDisplay(metrics[2], "value", "") == "+19/-2") {
		t.Fatal("assert failed: !(len(metrics) == 6 && boardDisplay(metrics[2], \"value\", \"\") == \"+19/-2\")")
	}
	if !(boardDisplay(metrics[0], "tone", "") == "neutral" && boardDisplay(metrics[3], "tone", "") == "warn") {
		t.Fatal("assert failed: !(boardDisplay(metrics[0], \"tone\", \"\") == \"neutral\" && boardDisplay(metrics[3], \"tone\", \"\") == \"warn\")")
	}
	v3, ok := metrics[5].Get("value")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsInt(), new(17)) {
		t.Fatal("assert failed: !rt.Equal(v3.AsInt(), new(17))")
	}
	empty := a2uiGrillDiff("/project", "project", jsonx.Value{})
	if len(rulesRows(empty, "findings")) != 0 {
		t.Fatal("assert failed: len(rulesRows(empty, \"findings\")) != 0")
	}
	if boardDisplay(rulesRows(empty, "metrics")[5], "tone", "") != "ok" {
		t.Fatal("assert failed: boardDisplay(rulesRows(empty, \"metrics\")[5], \"tone\", \"\") != \"ok\"")
	}
}
