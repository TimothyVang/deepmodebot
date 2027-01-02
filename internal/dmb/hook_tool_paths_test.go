package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HookToolPaths_HookEditsParseHashlineHeadersQuotedMovesAndLiteralBlockBodyRows(t *testing.T) {
	raw := `MV ignored
["src/a b"#ABC1]
+MV body
mv 'src/c d' trailing
@@:open src/new
\@@:open nope
@@:opened nope
@@:open src/new`
	if !rt.Equal(hookExtractOmpEditTargets(raw, false), []string{"src/a b", "src/c d", "src/new"}) {
		t.Fatal("assert failed: !rt.Equal(hookExtractOmpEditTargets(raw, false), []string{\"src/a b\", \"src/c d\", \"src/new\"})")
	}
	if !rt.Equal(hookExtractOmpEditTargets("MV \"open path\nmv end rest", true), []string{"open path", "end"}) {
		t.Fatal("assert failed: !rt.Equal(hookExtractOmpEditTargets(\"MV \\\"open path\\nmv end rest\", true), []string{\"open path\", \"end\"})")
	}
	if len(hookExtractOmpEditTargets("+[body#ABC1]\nmv ignored", false)) != 0 {
		t.Fatal("assert failed: len(hookExtractOmpEditTargets(\"+[body#ABC1]\\nmv ignored\", false)) != 0")
	}
}

func Test_HookToolPaths_HookToolVariantsPreserveTheOriginalAndStripSelectorsOnce(t *testing.T) {
	if !rt.Equal(hookToolVariants("a.rs:12-14,20"), []string{"a.rs:12-14,20", "a.rs"}) {
		t.Fatal("assert failed: !rt.Equal(hookToolVariants(\"a.rs:12-14,20\"), []string{\"a.rs:12-14,20\", \"a.rs\"})")
	}
	if !rt.Equal(hookToolVariants("[a.rs#AB12]"), []string{"[a.rs#AB12]", "a.rs"}) {
		t.Fatal("assert failed: !rt.Equal(hookToolVariants(\"[a.rs#AB12]\"), []string{\"[a.rs#AB12]\", \"a.rs\"})")
	}
	if !rt.Equal(hookToolVariants("C:\\docs\\file#1ABC"), []string{"C:\\docs\\file#1ABC", "C:\\docs\\file"}) {
		t.Fatal("assert failed: !rt.Equal(hookToolVariants(\"C:\\\\docs\\\\file#1ABC\"), []string{\"C:\\\\docs\\\\file#1ABC\", \"C:\\\\docs\\\\file\"})")
	}
}

func Test_HookToolPaths_HookPathsAcceptStringListsAndDistinguishGrepQueriesFromGlobPatterns(t *testing.T) {
	input, err := jsonx.Parse(`{"File_Path":["source",42,"docs"],"pattern":"text","input":"MV renamed"}`)
	if err != nil {
		t.Fatal(err)
	}
	paths, patterns := hookToolPathsAndPatterns("grep", input, true)
	if !(rt.Equal(paths, []string{"source", "docs"}) && len(patterns) == 0) {
		t.Fatal("assert failed: !(rt.Equal(paths, []string{\"source\", \"docs\"}) && len(patterns) == 0)")
	}
	_, glob := hookToolPathsAndPatterns("Glob", input, true)
	if !rt.Equal(glob, []string{"text"}) {
		t.Fatal("assert failed: !rt.Equal(glob, []string{\"text\"})")
	}
	edit, _ := hookToolPathsAndPatterns("omp_edit", input, false)
	if !rt.Equal(edit, []string{"source", "docs", "renamed"}) {
		t.Fatal("assert failed: !rt.Equal(edit, []string{\"source\", \"docs\", \"renamed\"})")
	}
}

func Test_HookToolPaths_HookToolChecksCoverJoinedPatternsAndSemicolonSeparatedPathsInMemory(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/project"); err != nil {
		t.Fatal(err)
	}
	joined, err := jsonx.Parse(`{"path":"demo.git/","glob":"logs/HEAD"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(hookHoldoutToolHit(h, "read", joined, "/project"), new("demo.git/logs/HEAD")) {
		t.Fatal("assert failed: !rt.Equal(hookHoldoutToolHit(h, \"read\", joined, \"/project\"), new(\"demo.git/logs/HEAD\"))")
	}
	paths, err := jsonx.Parse(`{"paths":"docs;demo.git/logs/HEAD"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(hookHoldoutToolHit(h, "read", paths, "/project"), new("demo.git/logs/HEAD")) {
		t.Fatal("assert failed: !rt.Equal(hookHoldoutToolHit(h, \"read\", paths, \"/project\"), new(\"demo.git/logs/HEAD\"))")
	}
	if hookHoldoutToolHit(h, "read", jsonx.Value{}, "/project") != nil {
		t.Fatal("assert failed: hookHoldoutToolHit(h, \"read\", jsonx.Value{}, \"/project\") != nil")
	}
}
