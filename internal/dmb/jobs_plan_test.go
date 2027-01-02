package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_JobsPlan_OneBlockingJobIsNamedAndTheRestStillRunTogether(t *testing.T) {
	jobs := []WorkJob{jobNew("guilds", "", 60, []string{}, []string{"sim/folk.ts", "sim/market.ts", "sim/factions.ts"}), jobNew("guards", "", 20, []string{}, []string{"sim/folk.ts"}), jobNew("prices", "", 20, []string{}, []string{"sim/market.ts"}), jobNew("killers", "", 20, []string{}, []string{"sim/factions.ts"})}
	plan, err := jobsPlan(jobs)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(plan.MostConnected, new(rt.Tuple2[string, int]{A: "guilds", B: 3})) {
		t.Fatal("assert failed: !rt.Equal(plan.MostConnected, new(rt.Tuple2[string, int]{A: \"guilds\", B: 3}))")
	}
	groups := [][]string{[]string{"guards", "killers", "prices"}, []string{"guilds"}}
	if !rt.Equal(plan.Groups, groups) {
		t.Fatal("assert failed: !rt.Equal(plan.Groups, groups)")
	}
	v, err := jobsNext(jobs, 0, 60)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Or(v, "") == "guilds" {
		t.Fatal("assert failed: rt.Or(v, \"\") == \"guilds\"")
	}
}

func Test_JobsPlan_AClashingJobStartsFirstWhenALongChainWaitsForIt(t *testing.T) {
	jobs := []WorkJob{jobNew("root", "", 10, []string{}, []string{"a.rs"}), jobNew("chain", "", 190, []string{"root"}, []string{"b.rs"}), jobNew("small", "", 30, []string{}, []string{"a.rs"})}
	v, err := jobsNext(jobs, 0, 60)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Or(v, "") != "root" {
		t.Fatal("assert failed: rt.Or(v, \"\") != \"root\"")
	}
}

func Test_JobsPlan_ABigJobIsNotPassedOverForever(t *testing.T) {
	jobs := []WorkJob{jobNew("big", "", 90, []string{}, []string{"a.rs", "b.rs", "c.rs"}), jobNew("a", "", 5, []string{}, []string{"a.rs"}), jobNew("b", "", 5, []string{}, []string{"b.rs"}), jobNew("c", "", 5, []string{}, []string{"c.rs"})}
	for i := 1; i < 4; i++ {
		want := jobs[i].ID
		v, err := jobsNext(jobs, 0, 60)
		if err != nil {
			t.Fatal(err)
		}
		if rt.Or(v, "") != want {
			t.Fatal("assert failed: rt.Or(v, \"\") != want")
		}
		jobs[i].State = jobWorking
		jobsCountPassedOver(&jobs, want)
	}
	for i := 1; i < 4; i++ {
		jobs[i].State = jobLanded
	}
	jobs = append(jobs, jobNew("late", "", 5, []string{}, []string{"a.rs"}))
	if !strings.Contains(rt.Or(jobHeldBack(jobs[4], jobs), ""), "lets big go first") {
		t.Fatal("assert failed: !strings.Contains(rt.Or(jobHeldBack(jobs[4], jobs), \"\"), \"lets big go first\")")
	}
	v, err := jobsNext(jobs, 0, 60)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Or(v, "") != "big" {
		t.Fatal("assert failed: rt.Or(v, \"\") != \"big\"")
	}
}

func Test_JobsPlan_TheLongestChainCountsMinutesNotJobs(t *testing.T) {
	jobs := []WorkJob{jobNew("a", "", 5, []string{}, []string{}), jobNew("b", "", 5, []string{"a"}, []string{}), jobNew("c", "", 5, []string{"b"}, []string{}), jobNew("slow", "", 40, []string{}, []string{}), jobNew("end", "", 1, []string{"c", "slow"}, []string{})}
	plan, err := jobsPlan(jobs)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(plan.LongestChain, " ") != "slow end" {
		t.Fatal("assert failed: strings.Join(plan.LongestChain, \" \") != \"slow end\"")
	}
	if plan.LongestChainMinutes != 41 {
		t.Fatal("assert failed: plan.LongestChainMinutes != 41")
	}
	v, err := jobsNext(jobs, 0, 60)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Or(v, "") != "slow" {
		t.Fatal("assert failed: rt.Or(v, \"\") != \"slow\"")
	}
}

func Test_JobsPlan_JobGlobsClashWithThePathsTheyCoverAndWithOverlappingGlobs(t *testing.T) {
	if !jobCovers("src/ui/**", "src/ui/menu.ts") {
		t.Fatal("assert failed: !jobCovers(\"src/ui/**\", \"src/ui/menu.ts\")")
	}
	if !jobCovers("src/**", "src/ui/*.ts") {
		t.Fatal("assert failed: !jobCovers(\"src/**\", \"src/ui/*.ts\")")
	}
	if !jobCovers("*.ts", "src/ui/menu.ts") {
		t.Fatal("assert failed: !jobCovers(\"*.ts\", \"src/ui/menu.ts\")")
	}
	if !jobCovers("src/[ab].ts", "src/a.ts") {
		t.Fatal("assert failed: !jobCovers(\"src/[ab].ts\", \"src/a.ts\")")
	}
	if jobCovers("src/ui/**", "src/sim/folk.ts") {
		t.Fatal("assert failed: jobCovers(\"src/ui/**\", \"src/sim/folk.ts\")")
	}
	if jobCovers("src/sim/folk.ts", "src/sim/folk.tsx") {
		t.Fatal("assert failed: jobCovers(\"src/sim/folk.ts\", \"src/sim/folk.tsx\")")
	}
}

func Test_JobsPlan_ACircleOrAnUnknownJobNeedIsRefusedByName(t *testing.T) {
	subject := rt.Try(jobsPlan([]WorkJob{jobNew("a", "", 1, []string{"b"}, []string{}), jobNew("b", "", 1, []string{"a"}, []string{}), jobNew("c", "", 1, []string{}, []string{})}))
	matched := false
	if subject.Err != nil {
		if failure, ok := subject.Err.(DbError); ok {
			matched = true
			if !strings.HasSuffix(failure.Message, ": a, b") {
				t.Fatal("assert failed: !strings.HasSuffix(failure.Message, \": a, b\")")
			}
		}
	}
	if !matched && !false {
		t.Fatal("assert failed: !false")
	}
	subject2 := rt.Try(jobsPlan([]WorkJob{jobNew("a", "", 1, []string{"gone"}, []string{})}))
	matched2 := false
	if subject2.Err != nil {
		if failure2, ok2 := subject2.Err.(DbError); ok2 {
			matched2 = true
			if !strings.Contains(failure2.Message, "unknown job gone") {
				t.Fatal("assert failed: !strings.Contains(failure2.Message, \"unknown job gone\")")
			}
		}
	}
	if !matched2 && !false {
		t.Fatal("assert failed: !false")
	}
}

func Test_JobsPlan_ReturnedWorkGoesBeforeLeftWorkAndBothBeforeNewWork(t *testing.T) {
	jobs := []WorkJob{jobNew("new", "", 90, []string{}, []string{}), jobNew("left", "", 5, []string{}, []string{}), jobNew("returned", "", 5, []string{}, []string{})}
	jobs[1].State = jobWorking
	jobs[2].Fix = true
	v, err := jobsNext(jobs, 100, 60)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Or(v, "") != "returned" {
		t.Fatal("assert failed: rt.Or(v, \"\") != \"returned\"")
	}
	jobs[2].State = jobLanded
	v2, err := jobsNext(jobs, 100, 60)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Or(v2, "") != "left" {
		t.Fatal("assert failed: rt.Or(v2, \"\") != \"left\"")
	}
	v3, err := jobsNext(jobs, 30, 60)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Or(v3, "") != "new" {
		t.Fatal("assert failed: rt.Or(v3, \"\") != \"new\"")
	}
}

func Test_JobsPlan_ReturnedWorkNeverWaitsForAJobThatStartedLater(t *testing.T) {
	jobs := []WorkJob{jobNew("big", "", 90, []string{}, []string{"a.rs"}), jobNew("returned", "", 5, []string{}, []string{"a.rs"}), jobNew("other", "", 5, []string{}, []string{"a.rs"})}
	jobs[0].State = jobWorking
	jobs[1].Fix = true
	if jobHeldBack(jobs[1], jobs) != nil {
		t.Fatal("assert failed: jobHeldBack(jobs[1], jobs) != nil")
	}
	if jobHeldBack(jobs[2], jobs) == nil {
		t.Fatal("assert failed: jobHeldBack(jobs[2], jobs) == nil")
	}
	v, err := jobsNext(jobs, 0, 60)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Or(v, "") != "returned" {
		t.Fatal("assert failed: rt.Or(v, \"\") != \"returned\"")
	}
}

func Test_JobsPlan_ABuiltJobHoldsItsFilesUntilItLands(t *testing.T) {
	jobs := []WorkJob{jobNew("first", "", 1, []string{}, []string{"a.rs"}), jobNew("second", "", 1, []string{}, []string{"a.rs"})}
	jobs[0].State = jobBuiltValue
	if !strings.Contains(rt.Or(jobHeldBack(jobs[1], jobs), ""), "first") {
		t.Fatal("assert failed: !strings.Contains(rt.Or(jobHeldBack(jobs[1], jobs), \"\"), \"first\")")
	}
	jobs[0].State = jobLanded
	if jobHeldBack(jobs[1], jobs) != nil {
		t.Fatal("assert failed: jobHeldBack(jobs[1], jobs) != nil")
	}
}

func Test_JobsPlan_AJobWrittenByAnOlderBoardStillReads(t *testing.T) {
	old, err := jsonx.Decode[WorkJob](`{"id":"a","title":"A","needs":[],"files":[],"touched":[],"minutes":5,"state":"ready","fix":false,"owner":"","note":"","worktree":"","progress":0,"passed_over":0}`)
	if err != nil {
		t.Fatal(err)
	}
	if !(old.Returned == 0 && old.Head == "") {
		t.Fatal("assert failed: !(old.Returned == 0 && old.Head == \"\")")
	}
}
