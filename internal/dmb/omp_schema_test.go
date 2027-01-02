package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_OmpSchema_OMPPresetsRetainTheirToolAndModelDefaults(t *testing.T) {
	found := ompPreset("scout")
	if found == nil {
		t.Fatal(rt.NotFound{})
	}
	scout := *found
	found2 := scout.Tools
	if found2 == nil {
		found2 = new([]string{})
	}
	if !slices.Contains(*found2, "web_search") {
		t.Fatal("assert failed: !slices.Contains(*found2, \"web_search\")")
	}
	if rt.Or(scout.Model, "") != "@smol" {
		t.Fatal("assert failed: rt.Or(scout.Model, \"\") != \"@smol\"")
	}
	found3 := ompPreset("reviewer")
	if found3 == nil {
		t.Fatal(rt.NotFound{})
	}
	review := *found3
	found4 := review.Tools
	if found4 == nil {
		found4 = new([]string{})
	}
	if slices.Contains(*found4, "web_search") {
		t.Fatal("assert failed: slices.Contains(*found4, \"web_search\")")
	}
	if ompPreset("SCOUT") != nil {
		t.Fatal("assert failed: ompPreset(\"SCOUT\") != nil")
	}
	if ompServerInfo() != `{"name":"deepmodebot-omp","version":"2.0.0"}` {
		t.Fatal("assert failed: ompServerInfo() != `{\"name\":\"deepmodebot-omp\",\"version\":\"2.0.0\"}`")
	}
}

func Test_OmpSchema_OMPToolsExposeTheThreeInputSchemasAndSupportedAgentNames(t *testing.T) {
	schema, err := jsonx.Parse(ompToolsSchema())
	if err != nil {
		t.Fatal(err)
	}
	if !schema.IsList() {
		t.Fatal("assert failed: !schema.IsList()")
	}
	if schema.IsList() {
		items := schema.Items()
		if len(items) != 3 {
			t.Fatal("assert failed: len(items) != 3")
		}
		names := []string{"omp_run", "omp_task", "omp_resolve"}
		for i := range len(items) {
			found := items[i].Lookup("name")
			if found == nil {
				t.Fatal(rt.NotFound{})
			}
			var name jsonx.Value = *found
			if rt.Or(name.AsString(), "") != names[i] {
				t.Fatal("assert failed: rt.Or(name.AsString(), \"\") != names[i]")
			}
			found2 := items[i].Lookup("inputSchema")
			if found2 == nil {
				t.Fatal(rt.NotFound{})
			}
			var input jsonx.Value = *found2
			found3 := input.Lookup("properties")
			if found3 == nil {
				t.Fatal(rt.NotFound{})
			}
			var props jsonx.Value = *found3
			if props.Lookup("cwd") == nil {
				t.Fatal("assert failed: props.Lookup(\"cwd\") == nil")
			}
			if i == 1 {
				found4 := props.Lookup("agent")
				if found4 == nil {
					t.Fatal(rt.NotFound{})
				}
				var agent jsonx.Value = *found4
				found5 := agent.Lookup("enum")
				if found5 == nil {
					t.Fatal(rt.NotFound{})
				}
				var agents jsonx.Value = *found5
				if !agents.IsList() {
					t.Fatal("assert failed: !agents.IsList()")
				}
				if agents.IsList() {
					values := agents.Items()
					if len(values) != 6 {
						t.Fatal("assert failed: len(values) != 6")
					}
					for j := range len(values) {
						if ompPreset(rt.Or(values[j].AsString(), "")) == nil {
							t.Fatal("assert failed: ompPreset(rt.Or(values[j].AsString(), \"\")) == nil")
						}
					}
				}
			}
		}
	}
}
