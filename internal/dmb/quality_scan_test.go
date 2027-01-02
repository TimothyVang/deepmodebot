package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_QualityScan_QualityScanWalksSortedSourcePathsOnceAndSkipsGeneratedArtifacts(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	for _, folder := range []string{"/repo/a", "/repo/target", "/repo/b"} {
		if err := h.Fs.MakeDirAll(folder); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"a/f.rs", "a.ts", "target/t.rs", "b/y.min.JS", "b/c.pyw", "other.txt"} {
		if err := h.Fs.WriteText("/repo/"+path, ""); err != nil {
			t.Fatal(err)
		}
	}
	found := cqSources(h, "/repo", []string{"a", "a/f.rs", "a.ts", "b", "target/t.rs"})
	if strings.Join(found, " ") != "/repo/a/f.rs /repo/a.ts /repo/b/c.pyw /repo/target/t.rs" {
		t.Fatal("assert failed: strings.Join(found, \" \") != \"/repo/a/f.rs /repo/a.ts /repo/b/c.pyw /repo/target/t.rs\"")
	}
	if strings.Join(cqSources(h, "/repo", []string{}), " ") != "/repo/a/f.rs /repo/a.ts /repo/b/c.pyw" {
		t.Fatal("assert failed: strings.Join(cqSources(h, \"/repo\", []string{}), \" \") != \"/repo/a/f.rs /repo/a.ts /repo/b/c.pyw\"")
	}
	if !(cqAnalyzable("a.swift", 2097152) && !cqAnalyzable("x.py", 2097153)) {
		t.Fatal("assert failed: !(cqAnalyzable(\"a.swift\", 2097152) && !cqAnalyzable(\"x.py\", 2097153))")
	}
}

func Test_QualityScan_QualityASTCacheRequiresMatchingSourceChecksumAndCompleteRequestedMetrics(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/tests"); err != nil {
		t.Fatal(err)
	}
	path := "/repo/tests/example.rs"
	if err := h.Fs.WriteText(path, "fn demo() {}\n"); err != nil {
		t.Fatal(err)
	}
	var rows rt.Map[string, CqCached]
	found := cqScanOne(h, "/repo", path, false, true, rows)
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(found.Entry.IsTest && found.Entry.Sloc == 1 && found.Entry.Functions == nil) {
		t.Fatal("assert failed: !(found.Entry.IsTest && found.Entry.Sloc == 1 && found.Entry.Functions == nil)")
	}
	rows.Insert(found.Rel, rt.Clone(found.Entry))
	found2 := cqScanOne(h, "/repo", path, true, true, rows)
	if found2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(found2.Changed && found2.Entry.Summary != nil && found2.Entry.Functions != nil) {
		t.Fatal("assert failed: !(found2.Changed && found2.Entry.Summary != nil && found2.Entry.Functions != nil)")
	}
	rows.Insert(found2.Rel, rt.Clone(found2.Entry))
	encoded := cqEncodeCache(rows)
	if cqDecodeCache(rt.Replace(encoded, "example.rs", "different.rs")).Len() != 0 {
		t.Fatal("assert failed: cqDecodeCache(rt.Replace(encoded, \"example.rs\", \"different.rs\")).Len() != 0")
	}
	decoded := cqDecodeCache(encoded)
	if decoded.Len() != 1 {
		t.Fatal("assert failed: decoded.Len() != 1")
	}
	found3 := cqScanOne(h, "/repo", path, true, true, decoded)
	if found3 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(!found3.Changed && found3.Entry.Sloc == 1) {
		t.Fatal("assert failed: !(!found3.Changed && found3.Entry.Sloc == 1)")
	}
	if err := h.Fs.WriteText(path, "fn other() {\n}\n"); err != nil {
		t.Fatal(err)
	}
	found4 := cqScanOne(h, "/repo", path, true, true, decoded)
	if found4 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(found4.Changed && found4.Entry.Sloc == 2) {
		t.Fatal("assert failed: !(found4.Changed && found4.Entry.Sloc == 2)")
	}
}
