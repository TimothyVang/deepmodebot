package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_OutcomeFreezeTree_OutcomeSnapshotNormalizesLineEndingsAndDistinguishesCompleteReviewPacks(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	src := "/source"
	if err := h.Fs.MakeDirAll(nativeJoin(src, ".omp")); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(src, ".omp/internal"), "data"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(src, "a.test.cjs"), "a\r\nb\rc"); err != nil {
		t.Fatal(err)
	}
	tests, err := freezeFiles(h, src, true)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := tests.Get("a.test.cjs")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "a\nb\nc" {
		t.Fatal("assert failed: v != \"a\\nb\\nc\"")
	}
	if !(outcomeIsSpec("tests/case.mjs") && !outcomeIsSpec("extra/tests/case.js")) {
		t.Fatal("assert failed: !(outcomeIsSpec(\"tests/case.mjs\") && !outcomeIsSpec(\"extra/tests/case.js\"))")
	}
	if err := outcomeCopyTree(h, src, "/snapshot"); err != nil {
		t.Fatal(err)
	}
	v2, err := h.Fs.Exists(nativeJoin("/snapshot", ".omp/internal"))
	if err != nil {
		t.Fatal(err)
	}
	if v2 {
		t.Fatal("assert failed: v2")
	}
	if err := outcomeCopyJudgePack(h, src, "/pack"); err != nil {
		t.Fatal(err)
	}
	v3, err := h.Fs.ReadText(nativeJoin("/pack", ".omp/internal"))
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "data" {
		t.Fatal("assert failed: v3 != \"data\"")
	}
}
