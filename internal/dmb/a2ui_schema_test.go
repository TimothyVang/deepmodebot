package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_A2uiSchema_A2UICatalogRetainsNineComponentsAndScalarOrMixedSchemaTypes(t *testing.T) {
	catalog := a2uiCatalog()
	v, ok := catalog.Get("catalogId")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsString(), new(a2uiCatalogID)) {
		t.Fatal("assert failed: !rt.Equal(v.AsString(), new(a2uiCatalogID))")
	}
	components, ok2 := catalog.Get("components")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if len(ompKeys(components)) != 9 {
		t.Fatal("assert failed: len(ompKeys(components)) != 9")
	}
	v2, ok3 := components.Get("MetricTile")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	v3, ok4 := v2.Get("properties")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	v4, ok5 := v3.Get("value")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	types, ok6 := v4.Get("type")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(a2uiTypes(types), []string{"string", "number", "object"}) {
		t.Fatal("assert failed: !rt.Equal(a2uiTypes(types), []string{\"string\", \"number\", \"object\"})")
	}
	number, err := jsonx.Parse("1.0")
	if err != nil {
		t.Fatal(err)
	}
	if !(a2uiTypeName(number) == "float" && !a2uiMatchesType(number, []string{"integer"})) {
		t.Fatal("assert failed: !(a2uiTypeName(number) == \"float\" && !a2uiMatchesType(number, []string{\"integer\"}))")
	}
	if !a2uiMatchesType(number, a2uiTypes(types)) {
		t.Fatal("assert failed: !a2uiMatchesType(number, a2uiTypes(types))")
	}
	v5, err := jsonx.Parse("2")
	if err != nil {
		t.Fatal(err)
	}
	if !a2uiMatchesType(v5, []string{"integer"}) {
		t.Fatal("assert failed: !a2uiMatchesType(v5, []string{\"integer\"})")
	}
	if a2uiMatchesType(jsonx.Value{}, []string{"null"}) {
		t.Fatal("assert failed: a2uiMatchesType(jsonx.Value{}, []string{\"null\"})")
	}
}

func Test_A2uiSchema_A2UISlugsLimitASCIINamesAndJSONPointersDecodeEscapedSegments(t *testing.T) {
	if a2uiSlug(" .. --  ") != "surface" {
		t.Fatal("assert failed: a2uiSlug(\" .. --  \") != \"surface\"")
	}
	if a2uiSlug(" x/  y...") != "x-y" {
		t.Fatal("assert failed: a2uiSlug(\" x/  y...\") != \"x-y\"")
	}
	data, err := jsonx.Parse(`{"a/b":{"~":["ok"]}}`)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(a2uiPointer(data, "/"), new(data)) {
		t.Fatal("assert failed: !rt.Equal(a2uiPointer(data, \"/\"), new(data))")
	}
	if !rt.Equal(a2uiPointer(data, "//a~1b/~0/00"), new(jsonx.String("ok"))) {
		t.Fatal("assert failed: !rt.Equal(a2uiPointer(data, \"//a~1b/~0/00\"), new(jsonx.String(\"ok\")))")
	}
	for _, bad := range []string{"", "a", "/a~1b/~0/", "/a~1b/~0/+0", "/a~1b/~0/2"} {
		if a2uiPointer(data, bad) != nil {
			t.Fatal("assert failed: a2uiPointer(data, bad) != nil")
		}
	}
}

func Test_A2uiSchema_A2UIBoundDataReportsForbiddenContentOnceAndRejectsInvalidReferences(t *testing.T) {
	data, err := jsonx.Parse(`{"list":["<SCRIPT>","plain"]}`)
	if err != nil {
		t.Fatal(err)
	}
	comp, err := jsonx.Parse(`[{"@path":"/list"},{"@path":"x"},{"@path":false},{"@path":"/absent"}]`)
	if err != nil {
		t.Fatal(err)
	}
	var errorsValue []string
	a2uiScanData(data, "", &errorsValue, 0)
	a2uiScanComponent(comp, "t", data, &errorsValue)
	if !rt.Equal(errorsValue, []string{"updateDataModel/list/0 contains forbidden executable/script pattern in string value", "component 't' has invalid @path pointer Some(\"x\") (must start with '/')", "component 't' has invalid @path pointer None (must start with '/')", "component 't' @path \"/absent\" does not resolve in updateDataModel"}) {
		t.Fatal("assert failed: !rt.Equal(errorsValue, []string{\"updateDataModel/list/0 contains forbidden executable/script pattern in string value\", \"component 't' has invalid @path pointer Some(\\\"x\\\") (must start with '/')\", \"component 't' has invalid @path pointer None (must start with '/')\", \"component 't' @path \\\"/absent\\\" does not resolve in updateDataModel\"})")
	}
}

func Test_A2uiSchema_A2UIChecksKeysComponentValuesAndDataNestingDepth(t *testing.T) {
	obj, err := jsonx.Parse(`{"onclick=":"data: text/html"}`)
	if err != nil {
		t.Fatal(err)
	}
	var errorsValue []string
	a2uiScanComponent(obj, "c", jsonx.Value{}, &errorsValue)
	if len(errorsValue) != 2 {
		t.Fatal("assert failed: len(errorsValue) != 2")
	}
	a2uiScanData(obj, "/deep", &errorsValue, 65)
	if errorsValue[2] != "updateDataModel/deep exceeds maximum nesting depth (64)" {
		t.Fatal("assert failed: errorsValue[2] != \"updateDataModel/deep exceeds maximum nesting depth (64)\"")
	}
}
