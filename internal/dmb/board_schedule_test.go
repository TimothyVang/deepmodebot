package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_BoardSchedule_BoardSchedulerRespectsNormalizedResourceNamesJobLimitsAndExclusiveBarriers(t *testing.T) {
	plan := BoardPlan{}
	for _, command := range []string{"check a", "check b", "check c", "check d", "check e"} {
		var prior []rt.Tuple2[int, bool]
		if err := boardConsume(&plan, command, false, &prior); err != nil {
			t.Fatal(err)
		}
	}
	if err := boardApplyPolicy(&plan, []BoardDeclaration{BoardDeclaration{Command: "check a", Effect: "read-only", Resources: []string{" DB "}}, BoardDeclaration{Command: "check b", Effect: "read-only", Resources: []string{"db"}}, BoardDeclaration{Command: "check c", Effect: "read-only"}, BoardDeclaration{Command: "check e", Effect: "read-only"}}); err != nil {
		t.Fatal(err)
	}
	if err := boardPlanOrder(&plan); err != nil {
		t.Fatal(err)
	}
	var done rt.Set[int]
	if jsonx.Encode(boardBatch(plan, done, 1)) != "[0]" {
		t.Fatal("assert failed: jsonx.Encode(boardBatch(plan, done, 1)) != \"[0]\"")
	}
	if jsonx.Encode(boardBatch(plan, done, 5)) != "[0,2]" {
		t.Fatal("assert failed: jsonx.Encode(boardBatch(plan, done, 5)) != \"[0,2]\"")
	}
	done.Insert(0)
	done.Insert(2)
	if jsonx.Encode(boardBatch(plan, done, 5)) != "[1]" {
		t.Fatal("assert failed: jsonx.Encode(boardBatch(plan, done, 5)) != \"[1]\"")
	}
	done.Insert(1)
	if jsonx.Encode(boardBatch(plan, done, 5)) != "[3]" {
		t.Fatal("assert failed: jsonx.Encode(boardBatch(plan, done, 5)) != \"[3]\"")
	}
	done.Insert(3)
	if jsonx.Encode(boardBatch(plan, done, 5)) != "[4]" {
		t.Fatal("assert failed: jsonx.Encode(boardBatch(plan, done, 5)) != \"[4]\"")
	}
}

func Test_BoardSchedule_BoardSchedulerDeduplicatesEvidenceWithoutMergingConsumerTestRequirements(t *testing.T) {
	plan := BoardPlan{}
	var prior []rt.Tuple2[int, bool]
	if err := boardConsume(&plan, "cargo test", true, &prior); err != nil {
		t.Fatal(err)
	}
	if err := boardConsume(&plan, "check shared", false, &prior); err != nil {
		t.Fatal(err)
	}
	if err := boardConsume(&plan, "check last", false, &prior); err != nil {
		t.Fatal(err)
	}
	var independent []rt.Tuple2[int, bool]
	if err := boardConsume(&plan, "check shared", false, &independent); err != nil {
		t.Fatal(err)
	}
	if err := boardApplyPolicy(&plan, []BoardDeclaration{BoardDeclaration{Command: "check last", DependsOn: []string{"check shared"}, Effect: "exclusive"}}); err != nil {
		t.Fatal(err)
	}
	if err := boardPlanOrder(&plan); err != nil {
		t.Fatal(err)
	}
	if !(plan.Requested == 4 && len(plan.Tasks) == 3) {
		t.Fatal("assert failed: !(plan.Requested == 4 && len(plan.Tasks) == 3)")
	}
	cache := BoardCache{Cached: true}
	cache.Results.Insert("cargo test", rt.Tuple2[int32, string]{A: 0, B: "no tests"})
	if !boardCanRun(plan, 1, cache) {
		t.Fatal("assert failed: !boardCanRun(plan, 1, cache)")
	}
	cache.Results.Insert("check shared", rt.Tuple2[int32, string]{A: 0, B: "ok"})
	if boardCanRun(plan, 2, cache) {
		t.Fatal("assert failed: boardCanRun(plan, 2, cache)")
	}
	cache.Results.Insert("cargo test", rt.Tuple2[int32, string]{A: 0, B: "test result: ok. 1 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out"})
	if !boardCanRun(plan, 2, cache) {
		t.Fatal("assert failed: !boardCanRun(plan, 2, cache)")
	}
	cache.Results.Insert("check shared", rt.Tuple2[int32, string]{A: 1, B: "failed"})
	if boardCanRun(plan, 2, cache) {
		t.Fatal("assert failed: boardCanRun(plan, 2, cache)")
	}
}
