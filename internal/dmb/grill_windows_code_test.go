package dmb

import (
	"strconv"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_GrillWindows_SelfGrillWindowsOrderBySensitivityFlagsCodeLineCountThenName(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"a.rs", "c.rs", "b.lean", "t.md", "rules.md", "notes.md"} {
		if err := h.Fs.WriteText("/repo/"+file, "one"); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Fs.WriteText("/repo/c.rs", "one\ntwo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/binary.rs", "\x00\nline\nline\n"); err != nil {
		t.Fatal(err)
	}
	data, err := jsonx.Parse(`{"files":["a.rs","t.md","b.lean","c.rs","rules.md","notes.md","binary.rs"],"sensitive_paths":["rules.md"],"reward_hacks":[{"file":"notes.md"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, row := range grillRanked(h, "/repo", data) {
		names = append(names, row.Rel)
	}
	if !rt.Equal(names, []string{"rules.md", "notes.md", "c.rs", "a.rs", "b.lean", "binary.rs", "t.md"}) {
		t.Fatal("assert failed: !rt.Equal(names, []string{\"rules.md\", \"notes.md\", \"c.rs\", \"a.rs\", \"b.lean\", \"binary.rs\", \"t.md\"})")
	}
}

func Test_GrillWindows_SelfGrillWindowsSkipOutsideAndSymlinkPathsAndPreserveProofBudgets(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/other"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/other/private", "not for the bundle"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/other", "/repo/sub"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/other/private", "/repo/alias"); err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	for i := range 451 {
		text.WriteString("row " + strconv.Itoa(i+1) + "\r\n")
	}
	if err := h.Fs.WriteText("/repo/topic.lean", text.String()); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/long.rs", text.String()); err != nil {
		t.Fatal(err)
	}
	report, err := jsonx.Parse(`{"files":["../other/private","sub/private","alias","long.rs","topic.lean"]}`)
	if err != nil {
		t.Fatal(err)
	}
	var sections []string
	grillWindows(h, "/repo", report, &sections)
	if len(sections) != 2 {
		t.Fatal("assert failed: len(sections) != 2")
	}
	if !strings.Contains(sections[0], "220: row 220\n... [111 lines elided; read long.rs:221-331 on disk] ...\n332: row 332") {
		t.Fatal("assert failed: !strings.Contains(sections[0], \"220: row 220\\n... [111 lines elided; read long.rs:221-331 on disk] ...\\n332: row 332\")")
	}
	if !strings.Contains(sections[1], "FILE: topic.lean (451 lines)") {
		t.Fatal("assert failed: !strings.Contains(sections[1], \"FILE: topic.lean (451 lines)\")")
	}
	if !strings.HasSuffix(sections[1], "451: row 451") {
		t.Fatal("assert failed: !strings.HasSuffix(sections[1], \"451: row 451\")")
	}
	hunk := grillFileSection("long.rs", rt.Lines(text.String()), "@@ -1 +1 @@")
	if !(strings.Contains(hunk, "HUNK WINDOW, 451 total lines") && strings.HasSuffix(hunk, "\n@@ -1 +1 @@")) {
		t.Fatal("assert failed: !(strings.Contains(hunk, \"HUNK WINDOW, 451 total lines\") && strings.HasSuffix(hunk, \"\\n@@ -1 +1 @@\"))")
	}
}

func Test_GrillWindows_SelfGrillWindowsLimitOmittedPathsToTheNextThirtyAfterSelection(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	var files []string
	for i := 100; i < 158; i++ {
		files = append(files, strconv.Itoa(i)+".md")
		if err := h.Fs.WriteText("/repo/"+strconv.Itoa(i)+".md", "sample"); err != nil {
			t.Fatal(err)
		}
	}
	paths, err := jsonx.Parse(jsonx.Encode(files))
	if err != nil {
		t.Fatal(err)
	}
	var sections []string
	grillWindows(h, "/repo", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "files", B: paths}}), &sections)
	if len(sections) != 26 {
		t.Fatal("assert failed: len(sections) != 26")
	}
	if !(strings.Contains(sections[0], "(33 —") && strings.Contains(sections[0], "154.md") && !strings.Contains(sections[0], "155.md")) {
		t.Fatal("assert failed: !(strings.Contains(sections[0], \"(33 —\") && strings.Contains(sections[0], \"154.md\") && !strings.Contains(sections[0], \"155.md\"))")
	}
	if !strings.Contains(sections[25], "FILE: 124.md") {
		t.Fatal("assert failed: !strings.Contains(sections[25], \"FILE: 124.md\")")
	}
}
