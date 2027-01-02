package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_OutcomeSnapshot_OutcomeSnapshotCommandStripsOnlyLeadingMetadataAndRejectsUnsafeBrandPaths(t *testing.T) {
	if outcomeCommandBody(`---
name: x
---

work
---
more
`) != "work\n---\nmore" {
		t.Fatal("assert failed: outcomeCommandBody(`---\nname: x\n---\n\nwork\n---\nmore\n`) != \"work\\n---\\nmore\"")
	}
	if outcomeCommandBody("---\nunfinished") != "---\nunfinished" {
		t.Fatal("assert failed: outcomeCommandBody(\"---\\nunfinished\") != \"---\\nunfinished\"")
	}
	brand, err := jsonx.Parse(`{"slug":"a","commandName":"../unsafe"}`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try2(outcomeSnapshotBrand(brand)).Err == nil {
		t.Fatal("assert failed: rt.Try2(outcomeSnapshotBrand(brand)).Err == nil")
	}
}
