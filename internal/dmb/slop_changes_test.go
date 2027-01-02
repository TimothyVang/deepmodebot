package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_SlopChanges_SlopScopeNormalizesCommaSeparatedPathsWithoutChangingDirectoryCase(t *testing.T) {
	result := slopExplicit([]string{"././b.rs,a\\src.js", "/b.rs, ,A/src.js"})
	if strings.Join(result, ",") != "A/src.js,a/src.js,b.rs" {
		t.Fatal("assert failed: strings.Join(result, \",\") != \"A/src.js,a/src.js,b.rs\"")
	}
}

func Test_SlopChanges_SlopPatchCachePreservesSectionsEmbeddedMarkersAndLinePositions(t *testing.T) {
	one := `diff --git a/[slug].ts b/[slug].ts
+++ b/[slug].ts
@@ -1 +2,2 @@
-one
+diff --git a/x b/x
+two
@@ -8 +12 @@
+three
`
	two := "diff --git a/with space b/with space\nBinary files differ"
	names := []string{"[slug].ts", "with space"}
	found := slopSplitDiff(one+two, names)
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	v, ok := found.Get(names[0])
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != one {
		t.Fatal("assert failed: v != one")
	}
	v2, ok2 := found.Get(names[1])
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != two {
		t.Fatal("assert failed: v2 != two")
	}
	if slopSplitDiff(one+one+two, names) != nil {
		t.Fatal("assert failed: slopSplitDiff(one + one + two, names) != nil")
	}
	if slopSplitDiff(two+one, names) != nil {
		t.Fatal("assert failed: slopSplitDiff(two + one, names) != nil")
	}
	added := slopPatchLines(one)
	if !(len(added) == 3 && added[0].Number == 2 && added[0].Text == "diff --git a/x b/x") {
		t.Fatal("assert failed: !(len(added) == 3 && added[0].Number == 2 && added[0].Text == \"diff --git a/x b/x\")")
	}
	if !(added[1].Number == 3 && added[2].Number == 12) {
		t.Fatal("assert failed: !(added[1].Number == 3 && added[2].Number == 12)")
	}
}
