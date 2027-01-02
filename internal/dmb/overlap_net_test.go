package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_OverlapNet_PRPairsAreOrderedDeduplicatedAndWeightedForDependencyChanges(t *testing.T) {
	v, err := jsonx.Parse(`[{"number":20,"author":null,"files":[{"path":"src/lib.rs"},{"path":"Cargo.toml"}]},{"number":10,"files":[{"path":"Cargo.toml"},{"path":"src/lib.rs"},{"path":"Cargo.toml"}]},{"number":30,"files":[]}]`)
	if err != nil {
		t.Fatal(err)
	}
	prs, err := overlapReadPrs(v, false)
	if err != nil {
		t.Fatal(err)
	}
	out := overlapCompute(prs)
	if !(out.SeverityMatrix.High == 1 && out.OpenPrs == 3) {
		t.Fatal("assert failed: !(out.SeverityMatrix.High == 1 && out.OpenPrs == 3)")
	}
	if !strings.Contains(overlapPairsText(out), "PR #10 <-> PR #20 [high]: Cargo.toml, src/lib.rs") {
		t.Fatal("assert failed: !strings.Contains(overlapPairsText(out), \"PR #10 <-> PR #20 [high]: Cargo.toml, src/lib.rs\")")
	}
	if !(overlapLevel([]string{"pkg/GO.MOD"}) == "medium" && overlapLevel([]string{"a"}) == "low") {
		t.Fatal("assert failed: !(overlapLevel([]string{\"pkg/GO.MOD\"}) == \"medium\" && overlapLevel([]string{\"a\"}) == \"low\")")
	}
	v2, err := overlapRepo("/owner/name/")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "owner/name" {
		t.Fatal("assert failed: v2 != \"owner/name\"")
	}
	if rt.Try(overlapRepo("owner/..")).Err == nil {
		t.Fatal("assert failed: rt.Try(overlapRepo(\"owner/..\")).Err == nil")
	}
}
