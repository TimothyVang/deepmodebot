package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_SuggestHygiene_SuggestCoreTasksPreferProductModulesAndBoundEachSubsystem(t *testing.T) {
	groups := suggestCoreGroups([]rt.Tuple2[string, int]{rt.Tuple2[string, int]{A: "examples/demo.rs", B: 900}, rt.Tuple2[string, int]{A: "src/net/parser.rs", B: 600}, rt.Tuple2[string, int]{A: "src/net/http.rs", B: 500}, rt.Tuple2[string, int]{A: "src/net/udp.rs", B: 450}, rt.Tuple2[string, int]{A: "src/net/tcp.rs", B: 400}, rt.Tuple2[string, int]{A: "src/net/dns.rs", B: 380}, rt.Tuple2[string, int]{A: "src/db/query.rs", B: 220}, rt.Tuple2[string, int]{A: "src/db/pool.rs", B: 219}, rt.Tuple2[string, int]{A: "src/misc/log.rs", B: 160}})
	if len(groups) != 2 {
		t.Fatal("assert failed: len(groups) != 2")
	}
	pair := groups[0]
	first, network := pair.A, pair.B
	pair2 := groups[1]
	second, db := pair2.A, pair2.B
	if !(first == "src/net" && len(network) == 4) {
		t.Fatal("assert failed: !(first == \"src/net\" && len(network) == 4)")
	}
	if !(second == "src/db" && len(db) == 1) {
		t.Fatal("assert failed: !(second == \"src/db\" && len(db) == 1)")
	}
	small := suggestCoreGroups([]rt.Tuple2[string, int]{rt.Tuple2[string, int]{A: "src/app/ui.rs", B: 100}, rt.Tuple2[string, int]{A: "src/app/main.rs", B: 90}})
	pair3 := small[0]
	_, members := pair3.A, pair3.B
	if len(members) != 2 {
		t.Fatal("assert failed: len(members) != 2")
	}
}

func Test_SuggestHygiene_SuggestIssueEvidencePreservesLineNumbersAndCategoryFormatting(t *testing.T) {
	row, err := jsonx.Parse(`{"line":5,"kind":"timer","rule":"pool","file":"a.rs","path":"a.ts"}`)
	if err != nil {
		t.Fatal(err)
	}
	if suggestIssueRef(SuggestIssuePerformance, row, "file") != "a.rs:5 (pool)" {
		t.Fatal("assert failed: suggestIssueRef(SuggestIssuePerformance, row, \"file\") != \"a.rs:5 (pool)\"")
	}
	if suggestIssueRef(SuggestIssueWorkaround, row, "path") != "a.ts:5(timer)" {
		t.Fatal("assert failed: suggestIssueRef(SuggestIssueWorkaround, row, \"path\") != \"a.ts:5(timer)\"")
	}
}

func Test_SuggestHygiene_SuggestCoverageGroupsUntestedDirectoriesAndLowersAuxiliaryPriority(t *testing.T) {
	list := SuggestList{FanIn: rt.Map[string, int]{}, Churn: rt.Map[string, int]{}}
	suggestCoverageTasks(&list, []string{"examples/ui", "src/db/read", "src/db/write"})
	if len(list.Items) != 2 {
		t.Fatal("assert failed: len(list.Items) != 2")
	}
	if !(list.Items[0].Priority == "P1" && list.Items[0].Subsystem == "src/db") {
		t.Fatal("assert failed: !(list.Items[0].Priority == \"P1\" && list.Items[0].Subsystem == \"src/db\")")
	}
	if len(list.Items[0].Evidence) != 2 {
		t.Fatal("assert failed: len(list.Items[0].Evidence) != 2")
	}
	if !strings.Contains(list.Items[0].Prompt, "src/db/read, src/db/write") {
		t.Fatal("assert failed: !strings.Contains(list.Items[0].Prompt, \"src/db/read, src/db/write\")")
	}
	if !(list.Items[1].Priority == "P2" && list.Items[1].Subsystem == "examples") {
		t.Fatal("assert failed: !(list.Items[1].Priority == \"P2\" && list.Items[1].Subsystem == \"examples\")")
	}
}
