package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactSkills_ImpactSkillReferencesResolveRelativePathsAndRejectTransitiveRetirementThroughCycles(t *testing.T) {
	names := []string{"first", "next", "last", "unused"}
	var found []string
	impactFindRefs("skill://next. ../../last/a.md skills/first/doc.md not-skill://unused", "first/docs/file.md", names, &found)
	if !(len(found) == 3 && slices.Contains(found, "first") && slices.Contains(found, "next") && slices.Contains(found, "last")) {
		t.Fatal("assert failed: !(len(found) == 3 && slices.Contains(found, \"first\") && slices.Contains(found, \"next\") && slices.Contains(found, \"last\"))")
	}
	var graph rt.Map[string, []string]
	graph.Insert("<command>", []string{"first"})
	graph.Insert("first", []string{"next"})
	graph.Insert("next", []string{"first", "last"})
	graph.Insert("last", []string{})
	graph.Insert("unused", []string{})
	if err := impactRetirement(graph, "unused"); err != nil {
		t.Fatal(err)
	}
	result := rt.TryUnit(impactRetirement(graph, "last"))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	failure, ok := result.Err.(UsageError)
	if !ok {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if failure.Message != "skill is required: <command> -> first -> next -> last" {
		t.Fatal("assert failed: failure.Message != \"skill is required: <command> -> first -> next -> last\"")
	}
	if rt.TryUnit(impactRetirement(graph, "missing")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(impactRetirement(graph, \"missing\")).Err == nil")
	}
}
