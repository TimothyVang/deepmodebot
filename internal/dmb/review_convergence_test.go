package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ReviewConvergence_RepeatReviewRetainsUnresolvedBlockersInFirstSeenOrder(t *testing.T) {
	previous, err := jsonx.Parse(`{"open_blockers":[{"severity":"P1","file":"one"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	findings, err := jsonx.Parse(`[{"file":"one","severity":"P1"},{"severity":"P2"},{"severity":"P0","file":"two"}]`)
	if err != nil {
		t.Fatal(err)
	}
	v2 := jsonx.Value{}
	v, err := rvArray(findings, "findings")
	if err != nil {
		t.Fatal(err)
	}
	pending, err := rvBlockers(previous, v2, v, []jsonx.Value{})
	if err != nil {
		t.Fatal(err)
	}
	if !(len(pending) == 2 && boardDisplay(pending[0], "file", "") == "one" && boardDisplay(pending[1], "file", "") == "two") {
		t.Fatal("assert failed: !(len(pending) == 2 && boardDisplay(pending[0], \"file\", \"\") == \"one\" && boardDisplay(pending[1], \"file\", \"\") == \"two\")")
	}
	v3, err := jsonx.Parse("{\"round\":1.5}")
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(rvRound(v3, "round", 0, "bad")).Err == nil {
		t.Fatal("assert failed: rt.Try(rvRound(v3, \"round\", 0, \"bad\")).Err == nil")
	}
}
