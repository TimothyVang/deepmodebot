package dmb

import (
	"testing"
)

func Test_PrFrameText_PRTextWrapsAfterSeparatorsAndPreservesUnicodeScalars(t *testing.T) {
	parts := ptSplitLong("café/name", 6)
	if !(len(parts) == 2 && parts[0] == "café/" && parts[1] == "name") {
		t.Fatal("assert failed: !(len(parts) == 2 && parts[0] == \"café/\" && parts[1] == \"name\")")
	}
	if ptCut("café", 3) != "ca." {
		t.Fatal("assert failed: ptCut(\"café\", 3) != \"ca.\"")
	}
	pages := ptPages("one two three", 5)
	if !(len(pages) == 2 && pages[0].B == "two" && pages[1].A == "three" && pages[1].B == "") {
		t.Fatal("assert failed: !(len(pages) == 2 && pages[0].B == \"two\" && pages[1].A == \"three\" && pages[1].B == \"\")")
	}
	if len(ptWrap("", 20)) != 1 {
		t.Fatal("assert failed: len(ptWrap(\"\", 20)) != 1")
	}
}
