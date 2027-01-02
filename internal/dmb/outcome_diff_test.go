package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_OutcomeDiff_OutcomePatchesRetainEmptyFileChangesAndOverlaySurvivingTests(t *testing.T) {
	var old rt.Map[string, string]
	var fresh rt.Map[string, string]
	old.Insert("tests/gone", "")
	fresh.Insert("new.test.js", "line")
	old.Insert("app", "a\nb\nc")
	fresh.Insert("app", "a\nc")
	delta := outcomeCompare(old, fresh)
	if delta.Patch != `--- a/app
+++ b/app
@@ -1,3 +1,2 @@
 a
-b
 c
--- a/new.test.js
+++ b/new.test.js
@@ -0,0 +1 @@
+line
` {
		t.Fatal("assert failed: delta.Patch != `--- a/app\n+++ b/app\n@@ -1,3 +1,2 @@\n a\n-b\n c\n--- a/new.test.js\n+++ b/new.test.js\n@@ -0,0 +1 @@\n+line\n`")
	}
	if !(delta.DiffLines == 2 && len(delta.FilesChanged) == 3) {
		t.Fatal("assert failed: !(delta.DiffLines == 2 && len(delta.FilesChanged) == 3)")
	}
	if !(len(delta.Specs) == 2 && len(delta.OverlaySpecs) == 1) {
		t.Fatal("assert failed: !(len(delta.Specs) == 2 && len(delta.OverlaySpecs) == 1)")
	}
	if len(outcomeLines("\r\nx\u0085y\u2028z")) != 4 {
		t.Fatal("assert failed: len(outcomeLines(\"\\r\\nx\\u0085y\\u2028z\")) != 4")
	}
}
