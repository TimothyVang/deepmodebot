package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_BoardPlan_BoardPlanRejectsUnknownCommandsRepeatedDeclarationsEmptyResourcesAndDependencyCycles(t *testing.T) {
	plan := BoardPlan{}
	var prior []rt.Tuple2[int, bool]
	if err := boardConsume(&plan, "cargo check", false, &prior); err != nil {
		t.Fatal(err)
	}
	if err := boardConsume(&plan, "cargo test", true, &prior); err != nil {
		t.Fatal(err)
	}
	declaration := BoardDeclaration{Command: "cargo check", Effect: "exclusive"}
	if rt.TryUnit(boardApplyPolicy(&plan, []BoardDeclaration{BoardDeclaration{Command: "other", Effect: "exclusive"}})).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(boardApplyPolicy(&plan, []BoardDeclaration{BoardDeclaration{Command: \"other\", Effect: \"exclusive\"}})).Err == nil")
	}
	if rt.TryUnit(boardApplyPolicy(&plan, []BoardDeclaration{rt.Clone(declaration), rt.Clone(declaration)})).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(boardApplyPolicy(&plan, []BoardDeclaration{rt.Clone(declaration), rt.Clone(declaration)})).Err == nil")
	}
	if rt.TryUnit(boardApplyPolicy(&plan, []BoardDeclaration{BoardDeclaration{Command: "cargo check", Resources: []string{" "}, Effect: "exclusive"}})).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(boardApplyPolicy(&plan, []BoardDeclaration{BoardDeclaration{Command: \"cargo check\", Resources: []string{\" \"}, Effect: \"exclusive\"}})).Err == nil")
	}
	if rt.TryUnit(boardApplyPolicy(&plan, []BoardDeclaration{BoardDeclaration{Command: "cargo check", DependsOn: []string{"unknown"}, Effect: "exclusive"}})).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(boardApplyPolicy(&plan, []BoardDeclaration{BoardDeclaration{Command: \"cargo check\", DependsOn: []string{\"unknown\"}, Effect: \"exclusive\"}})).Err == nil")
	}
	if err := boardApplyPolicy(&plan, []BoardDeclaration{BoardDeclaration{Command: "cargo check", DependsOn: []string{"cargo test"}, Effect: "exclusive"}}); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(boardPlanOrder(&plan)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(boardPlanOrder(&plan)).Err == nil")
	}
}
