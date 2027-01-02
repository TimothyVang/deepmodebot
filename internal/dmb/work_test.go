package dmb

import (
	"strings"
	"testing"
)

func Test_Work_AWorkerIsToldAllItNeedsToKnow(t *testing.T) {
	job := jobNew("a", "Fix it", 10, []string{}, []string{"src/a.rs", "b"})
	job.Worktree = "/w/a"
	first := workBrief(job)
	if !strings.Contains(first, `

Job a: Fix it

Files it is expected to change: src/a.rs, b

Rules:
- Work only in /w/a, on`) {
		t.Fatal("assert failed: !strings.Contains(first, `\n\nJob a: Fix it\n\nFiles it is expected to change: src/a.rs, b\n\nRules:\n- Work only in /w/a, on`)")
	}
	if !(strings.Contains(first, "dmb load run --who a -- COMMAND") && !strings.Contains(first, "An earlier try") && strings.HasSuffix(first, "in your last line.\n")) {
		t.Fatal("assert failed: !(strings.Contains(first, \"dmb load run --who a -- COMMAND\") && !strings.Contains(first, \"An earlier try\") && strings.HasSuffix(first, \"in your last line.\\n\"))")
	}
	job.Details = "More"
	job.Note = "conflict"
	if !(strings.Contains(workBrief(job), `Job a: Fix it

More

Files`) && strings.Contains(workBrief(job), "did not land. The reason:\nconflict\n\nRules:")) {
		t.Fatal("assert failed: !(strings.Contains(workBrief(job), `Job a: Fix it\n\nMore\n\nFiles`) && strings.Contains(workBrief(job), \"did not land. The reason:\\nconflict\\n\\nRules:\"))")
	}
}
