package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ReviewContext_ReviewContextAcceptsASingleLiteralRegularBlobAndRejectsSymlinks(t *testing.T) {
	oid := "abcdef1234567890abcdef1234567890abcdef12"
	row := "100644 blob " + oid + "\ta.ts\x00"
	if rt.Or(rvContextBlobID(row, "a.ts"), "") != oid {
		t.Fatal("assert failed: rt.Or(rvContextBlobID(row, \"a.ts\"), \"\") != oid")
	}
	if rvContextBlobID(rt.Replace(row, "100644", "120000"), "a.ts") != nil {
		t.Fatal("assert failed: rvContextBlobID(rt.Replace(row, \"100644\", \"120000\"), \"a.ts\") != nil")
	}
	if rvContextBlobID(row, "b.ts") != nil {
		t.Fatal("assert failed: rvContextBlobID(row, \"b.ts\") != nil")
	}
	if rvContextBlobID(row+row, "a.ts") != nil {
		t.Fatal("assert failed: rvContextBlobID(row + row, \"a.ts\") != nil")
	}
}

func Test_ReviewContext_ReviewContextSortsChangedPathsAndDeduplicatesExcludedNames(t *testing.T) {
	ctx := RvContextBuilder{Repo: ".", Head: "", MaxFiles: 1, MaxFileBytes: 1, Remaining: 1}
	rvContextQueue(&ctx, []byte("b.py\x00a.py\x00b.py\x00notes.md\x00.hidden.py\x00"))
	if !(len(ctx.Queue) == 2 && ctx.Queue[0] == "a.py" && ctx.Queue[1] == "b.py") {
		t.Fatal("assert failed: !(len(ctx.Queue) == 2 && ctx.Queue[0] == \"a.py\" && ctx.Queue[1] == \"b.py\")")
	}
	if ctx.Omitted.Len() != 2 {
		t.Fatal("assert failed: ctx.Omitted.Len() != 2")
	}
}
