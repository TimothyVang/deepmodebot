package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_JobsCLI_TheBoardListsWhoWorksWhatWaitsAndWhatHoldsUpTheMost(t *testing.T) {
	jobs := []WorkJob{jobNew("a", "First", 10, []string{}, []string{"x"}), jobNew("b", "Second", 20, []string{"a"}, []string{"y"}), jobNew("c", "Third", 5, []string{}, []string{"z"})}
	jobs[0].State = jobWorking
	jobs[0].Owner = "ann"
	jobs[0].Progress = 100
	text, err := jobsRender(jobs, 280)
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.Contains(text, "ann at work, last change 3 min ago") && strings.Contains(text, "Longest chain: a > b (30 min)")) {
		t.Fatal("assert failed: !(strings.Contains(text, \"ann at work, last change 3 min ago\") && strings.Contains(text, \"Longest chain: a > b (30 min)\"))")
	}
	v, _ := rt.Find(text, "ann at work")
	v2, _ := rt.Find(text, "free to take")
	if !(v < v2) {
		t.Fatal("assert failed: !(v < v2)")
	}
	v3, err := jobsRender(jobs, 2000)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v3, "STALLED, ann silent for 31 min") {
		t.Fatal("assert failed: !strings.Contains(v3, \"STALLED, ann silent for 31 min\")")
	}
	v4, err := jobsJSON(jobs)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(jsonx.Decode[jsonx.Value](v4)).Err != nil {
		t.Fatal("assert failed: rt.Try(jsonx.Decode[jsonx.Value](v4)).Err != nil")
	}
}

func Test_JobsCLI_BoardOptionsAreCheckedPerCommand(t *testing.T) {
	ok, err := jobArgs([]string{"fix", "--title", "T", "--files", "a\\b, c", "--json"}, []string{"title", "files"})
	if err != nil {
		t.Fatal(err)
	}
	if !ok.JSON {
		t.Fatal("assert failed: !ok.JSON")
	}
	v, err := jobWord(ok)
	if err != nil {
		t.Fatal(err)
	}
	if !(v == "fix" && strings.Join(jobListFlag(ok, "files"), "|") == "a/b|c") {
		t.Fatal("assert failed: !(v == \"fix\" && strings.Join(jobListFlag(ok, \"files\"), \"|\") == \"a/b|c\")")
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "--why x", B: "unknown option --why"}, rt.Tuple2[string, string]{A: "--title", B: "--title needs a value"}, rt.Tuple2[string, string]{A: "--title --json", B: "--title needs a value"}} {
		said := ""
		if _, err := jobArgs(rt.Split(item.A, " "), []string{"title"}); err != nil {
			failure := err.(UsageError)
			said = failure.Message
			continue
		}
		if said != item.B {
			t.Fatal("assert failed: said != item.B")
		}
	}
}
