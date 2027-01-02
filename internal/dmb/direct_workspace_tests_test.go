package dmb

import (
	"strconv"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_DirectWorkspaceTests_WorkspaceToolsReadInclusiveLinesAndEditOnlyTheFirstMatch(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	write, err := jsonx.Parse(`{"path":"src/a","content":"alpha\nbeta\nbeta\n"}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := directWorkspace(h, "/repo", "write_file", write)
	if err != nil {
		t.Fatal(err)
	}
	if v != "OK: wrote src/a" {
		t.Fatal("assert failed: v != \"OK: wrote src/a\"")
	}
	lines, err := jsonx.Parse(`{"path":"src/a","start_line":2,"end_line":3}`)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := directWorkspace(h, "/repo", "read_file", lines)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "beta\nbeta" {
		t.Fatal("assert failed: v2 != \"beta\\nbeta\"")
	}
	edit, err := jsonx.Parse(`{"path":"src/a","target":"beta","replacement":"new"}`)
	if err != nil {
		t.Fatal(err)
	}
	v3, err := directWorkspace(h, "/repo", "edit_file", edit)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "OK: edited src/a" {
		t.Fatal("assert failed: v3 != \"OK: edited src/a\"")
	}
	v4, err := directWorkspace(h, "/repo", "read_file", write)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "alpha\nnew\nbeta\n" {
		t.Fatal("assert failed: v4 != \"alpha\\nnew\\nbeta\\n\"")
	}
	if rt.Try(directWorkspace(h, "/repo", "edit_file", write)).Err != nil {
		t.Fatal("assert failed: rt.Try(directWorkspace(h, \"/repo\", \"edit_file\", write)).Err != nil")
	}
	missing, err := jsonx.Parse(`{"path":"src/a","target":"n/a"}`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(directWorkspace(h, "/repo", "edit_file", missing)).Err == nil {
		t.Fatal("assert failed: rt.Try(directWorkspace(h, \"/repo\", \"edit_file\", missing)).Err == nil")
	}
	if rt.Try(directWorkspace(h, "/repo", "unknown", missing)).Err == nil {
		t.Fatal("assert failed: rt.Try(directWorkspace(h, \"/repo\", \"unknown\", missing)).Err == nil")
	}
	if rt.Try(directWorkspace(h, "", "glob", missing)).Err == nil {
		t.Fatal("assert failed: rt.Try(directWorkspace(h, \"\", \"glob\", missing)).Err == nil")
	}
}

func Test_DirectWorkspaceTests_WorkspaceExcerptsHonorByteBoundariesAndOutOfRangeLineNumbers(t *testing.T) {
	body := strings.Repeat("x", 32767)
	if directLines(body+"界", jsonx.Value{}) != body+"\n...[truncated]" {
		t.Fatal("assert failed: directLines(body + \"界\", jsonx.Value{}) != body + \"\\n...[truncated]\"")
	}
	v, err := jsonx.Parse("{\"start_line\":3}")
	if err != nil {
		t.Fatal(err)
	}
	if directLines("one\ntwo", v) != "" {
		t.Fatal("assert failed: directLines(\"one\\ntwo\", v) != \"\"")
	}
	v2, err := jsonx.Parse(`{"start_line":2,"end_line":1}`)
	if err != nil {
		t.Fatal(err)
	}
	if directLines("one\ntwo\n", v2) != "two\n" {
		t.Fatal("assert failed: directLines(\"one\\ntwo\\n\", v2) != \"two\\n\"")
	}
}

func Test_DirectWorkspaceTests_WorkspaceReplacementPreservesExistingExecutablePermissions(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := rvBlobWrite(h, "/repo/start", 493, []byte("before")); err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.Lstat("/repo/start")
	if err != nil {
		t.Fatal(err)
	}
	mode := v.Mode & 511
	write, err := jsonx.Parse(`{"path":"start","content":"after"}`)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := directWorkspace(h, "/repo", "write_file", write)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "OK: wrote start" {
		t.Fatal("assert failed: v2 != \"OK: wrote start\"")
	}
	v3, err := h.Fs.ReadText("/repo/start")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "after" {
		t.Fatal("assert failed: v3 != \"after\"")
	}
	if sys.Target() != sys.Windows {
		v4, err := h.Fs.Lstat("/repo/start")
		if err != nil {
			t.Fatal(err)
		}
		if v4.Mode&511 != mode {
			t.Fatal("assert failed: v4.Mode & 511 != mode")
		}
	}
}

func Test_DirectWorkspaceTests_WorkspaceTraversalRejectsEscapesAndBrokenLinksAndSkipsLinkedTrees(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	for _, dir := range []string{"/repo", "/repo/.git", "/repo/.venv", "/repo/node_modules", "/repo/src", "/other"} {
		if err := h.Fs.MakeDirAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.WriteText(dir+"/entry.rs", "word"); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Fs.Symlink("/other", "/repo/outer"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/repo/absent", "/repo/broken"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/repo/src", "/repo/alias"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../other/entry.rs", "/other/entry.rs", "outer/entry.rs", "broken/new.txt"} {
		input, err := jsonx.Parse("{\"path\":" + jsonx.Encode(name) + "}")
		if err != nil {
			t.Fatal(err)
		}
		if rt.Try(directWorkspace(h, "/repo", "write_file", input)).Err == nil {
			t.Fatal("assert failed: rt.Try(directWorkspace(h, \"/repo\", \"write_file\", input)).Err == nil")
		}
		if rt.Try(directWorkspace(h, "/repo", "read_file", input)).Err == nil {
			t.Fatal("assert failed: rt.Try(directWorkspace(h, \"/repo\", \"read_file\", input)).Err == nil")
		}
	}
	v, err := h.Fs.ReadText("/other/entry.rs")
	if err != nil {
		t.Fatal(err)
	}
	if v != "word" {
		t.Fatal("assert failed: v != \"word\"")
	}
	pattern, err := jsonx.Parse(`{"pattern":"*SRC*"}`)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := directWorkspace(h, "/repo", "glob", pattern)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "src/entry.rs" {
		t.Fatal("assert failed: v2 != \"src/entry.rs\"")
	}
	query, err := jsonx.Parse(`{"query":"word"}`)
	if err != nil {
		t.Fatal(err)
	}
	hits, err := directWorkspace(h, "/repo", "grep", query)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(rt.Lines(hits)) == 2 && strings.Contains(hits, "src/entry.rs:1:word")) {
		t.Fatal("assert failed: !(len(rt.Lines(hits)) == 2 && strings.Contains(hits, \"src/entry.rs:1:word\"))")
	}
}

func Test_DirectWorkspaceTests_WorkspaceSearchRespectsResultTraversalDepthAndFileSizeLimits(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/big", strings.Repeat("big", 180000)); err != nil {
		t.Fatal(err)
	}
	var nested strings.Builder
	nested.WriteString("/repo")
	for range 32 {
		nested.WriteString("/dir")
	}
	if err := h.Fs.MakeDirAll(nested.String()); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nested.String()+"/end", "big"); err != nil {
		t.Fatal(err)
	}
	v, err := jsonx.Parse(`{"query":"big"}`)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := directWorkspace(h, "/repo", "grep", v)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "" {
		t.Fatal("assert failed: v2 != \"\"")
	}
	for i := range 205 {
		if err := h.Fs.WriteText("/repo/file-"+strconv.Itoa(i), "  sample  \n"); err != nil {
			t.Fatal(err)
		}
	}
	v3, err := directWorkspace(h, "/repo", "glob", jsonx.Value{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rt.Lines(v3)) != 200 {
		t.Fatal("assert failed: len(rt.Lines(v3)) != 200")
	}
	v4, err := jsonx.Parse(`{"query":"sample"}`)
	if err != nil {
		t.Fatal(err)
	}
	hits, err := directWorkspace(h, "/repo", "grep", v4)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(rt.Lines(hits)) == 100 && strings.Contains(hits, ":1:sample")) {
		t.Fatal("assert failed: !(len(rt.Lines(hits)) == 100 && strings.Contains(hits, \":1:sample\"))")
	}
}
