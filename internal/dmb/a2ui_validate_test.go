package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_A2uiValidate_A2UIRejectsIncompleteEnvelopesBeforeEvaluatingTheSurface(t *testing.T) {
	v, err := jsonx.Parse(`{"version":2,"messages":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	report := a2uiValidate(v)
	errorsValue := rulesRows(report, "errors")
	if len(errorsValue) != 3 {
		t.Fatal("assert failed: len(errorsValue) != 3")
	}
	if rt.Or(errorsValue[0].AsString(), "") != "bundle version must be '1.0', got Some(Number(2))" {
		t.Fatal("assert failed: rt.Or(errorsValue[0].AsString(), \"\") != \"bundle version must be '1.0', got Some(Number(2))\"")
	}
	if rt.Or(errorsValue[1].AsString(), "") != "missing or invalid 'catalog' object" {
		t.Fatal("assert failed: rt.Or(errorsValue[1].AsString(), \"\") != \"missing or invalid 'catalog' object\"")
	}
	v2, _ := report.Get("component_count")
	if found := v2.AsInt(); !(found != nil && *found == 0) {
		t.Fatal("assert failed: !(found != nil && *found == 0)")
	}
}

func Test_A2uiValidate_A2UIResolvesDataBindingsAndValidatesTheTargetAgainstNonObjectTypes(t *testing.T) {
	raw := `{"version":"1.0","catalog":{"protocolVersion":"1.0","catalogId":"sample","components":{"Label":{"required":["text"],"properties":{"text":{"type":["string","object"]}}}}},"messages":[{"version":"1.0","createSurface":{"surfaceId":"view","catalogId":"sample"}},{"version":"1.0","updateComponents":{"surfaceId":"view","components":[{"id":"root","component":"Label","text":{"@path":"/title"}}]}},{"version":"1.0","updateDataModel":{"surfaceId":"view","path":"/","value":{"title":"Hello"}}}]}`
	v, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	report := a2uiValidate(v)
	if !(mcpBool(report, "valid") && boardDisplay(report, "surface_id", "") == "view") {
		t.Fatal("assert failed: !(mcpBool(report, \"valid\") && boardDisplay(report, \"surface_id\", \"\") == \"view\")")
	}
	v2, err := jsonx.Parse(rt.Replace(raw, "\"Hello\"", "{}"))
	if err != nil {
		t.Fatal(err)
	}
	bad := a2uiValidate(v2)
	errorsValue := rulesRows(bad, "errors")
	if len(errorsValue) != 1 {
		t.Fatal("assert failed: len(errorsValue) != 1")
	}
	if rt.Or(errorsValue[0].AsString(), "") != "component 'root'.text @path target has invalid type dict (expected [\"string\"])" {
		t.Fatal("assert failed: rt.Or(errorsValue[0].AsString(), \"\") != \"component 'root'.text @path target has invalid type dict (expected [\\\"string\\\"])\"")
	}
}

func Test_A2uiValidate_A2UIDistinguishesSharedChildrenBackEdgesMissingReferencesAndSortedOrphans(t *testing.T) {
	var edges rt.Map[string, []string]
	edges.Insert("root", []string{"a", "b"})
	edges.Insert("a", []string{"b"})
	edges.Insert("b", []string{})
	var errorsValue []string
	a2uiCheckGraph(edges, &errorsValue)
	if len(errorsValue) != 0 {
		t.Fatal("assert failed: len(errorsValue) != 0")
	}
	edges.Insert("b", []string{"root", "gone"})
	edges.Insert("z", []string{})
	edges.Insert("c", []string{})
	a2uiCheckGraph(edges, &errorsValue)
	if len(errorsValue) != 3 {
		t.Fatal("assert failed: len(errorsValue) != 3")
	}
	if errorsValue[0] != "component 'b' references non-existent child id \"gone\"" {
		t.Fatal("assert failed: errorsValue[0] != \"component 'b' references non-existent child id \\\"gone\\\"\"")
	}
	if errorsValue[1] != "cycle detected in component graph involving 'b' -> 'root'" {
		t.Fatal("assert failed: errorsValue[1] != \"cycle detected in component graph involving 'b' -> 'root'\"")
	}
	if errorsValue[2] != `unreachable orphan component(s) not connected from 'root': ["c", "z"]` {
		t.Fatal("assert failed: errorsValue[2] != `unreachable orphan component(s) not connected from 'root': [\"c\", \"z\"]`")
	}
}
