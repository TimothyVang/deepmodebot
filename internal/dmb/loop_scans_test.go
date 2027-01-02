package dmb

import (
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LoopScans_LoopScansShareSkipRulesPreserveSourceLineNumbersAndSnapshotChanges(t *testing.T) {
	if !slices.Contains(loopScanExts, loopScanExt("native/blood/Main.BLOOD")) {
		t.Fatal("assert failed: !slices.Contains(loopScanExts, loopScanExt(\"native/blood/Main.BLOOD\"))")
	}
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Tasks = rt.Tasks(1)
	if err := h.Fs.MakeDirAll("/repo/target"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/target/a.rs", "v.unwrap()"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/main.rs", "fn run() {\n    v.unwrap();\n}"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/a.rs", "v.unwrap()"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/repo/main.rs", "/repo/link.rs"); err != nil {
		t.Fatal(err)
	}
	var skip rt.Set[string]
	skip.Insert("a.rs")
	before := loopSnapshotFiles(h, "/repo", skip)
	if before.Len() != 1 {
		t.Fatal("assert failed: before.Len() != 1")
	}
	v, ok := before.Get("main.rs")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if len(v) != 64 {
		t.Fatal("assert failed: len(v) != 64")
	}
	rows := loopScanRepoSlopNative(h, "/repo", skip)
	if len(rows) != 1 {
		t.Fatal("assert failed: len(rows) != 1")
	}
	pair := rows[0]
	file, line, _, _ := pair.A, pair.B, pair.C, pair.D
	if !(file == "main.rs" && line == 2) {
		t.Fatal("assert failed: !(file == \"main.rs\" && line == 2)")
	}
	if err := h.Fs.WriteText("/repo/main.rs", "fn run() {}"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/doc.txt", "hello"); err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(loopChangedKeys(before, loopSnapshotFiles(h, "/repo", skip)), []string{"doc.txt", "main.rs"}) {
		t.Fatal("assert failed: !rt.Equal(loopChangedKeys(before, loopSnapshotFiles(h, \"/repo\", skip)), []string{\"doc.txt\", \"main.rs\"})")
	}
	if loopSlopKey("a:b", "c") == loopSlopKey("a", "b:c") {
		t.Fatal("assert failed: loopSlopKey(\"a:b\", \"c\") == loopSlopKey(\"a\", \"b:c\")")
	}
}

func Test_LoopScans_LoopStageOutputSelectsUniqueDirectivesAndIncludesGenericFallback(t *testing.T) {
	var catalog []GuardRule
	for _, id := range []string{"AI002", "AI031", "custom"} {
		catalog = append(catalog, GuardRule{
			ID:       id,
			Slug:     id,
			Category: "",
			Surface:  "",
			Severity: "P1",
			Wrong:    "",
			MustDo:   "Follow " + id,
			NeverDo:  "",
			Verify:   "",
		})
	}
	if loopCompileGuards(catalog, []SlopFinding{}, "", "") != "" {
		t.Fatal("assert failed: loopCompileGuards(catalog, []SlopFinding{}, \"\", \"\") != \"\"")
	}
	fallback := loopCompileGuards(catalog, []SlopFinding{}, "unknown", "")
	if !(strings.Contains(fallback, "Follow AI002") && strings.Contains(fallback, "Follow AI031")) {
		t.Fatal("assert failed: !(strings.Contains(fallback, \"Follow AI002\") && strings.Contains(fallback, \"Follow AI031\"))")
	}
	block := loopCompileGuards(catalog, []SlopFinding{}, "", "[P1:custom] [custom]")
	if !(len(rt.Split(block, "Follow custom")) == 2 && strings.Contains(block, "Follow AI002") && !strings.Contains(block, "Follow AI031")) {
		t.Fatal("assert failed: !(len(rt.Split(block, \"Follow custom\")) == 2 && strings.Contains(block, \"Follow AI002\") && !strings.Contains(block, \"Follow AI031\"))")
	}
}
