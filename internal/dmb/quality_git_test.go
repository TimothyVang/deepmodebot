package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_QualityGit_QualityGitKeepsExplicitFileNamesSortedAndUnique(t *testing.T) {
	h := &Host{}
	h.Process = sys.SystemProcess()
	h.Env = sys.NewEnv()
	paths := cqChanged(h, "/repo", nil, false, []string{" ./z.rs ", "b\\file.py", "././z.rs", " "})
	if !(len(paths) == 2 && paths[0] == "b/file.py" && paths[1] == "z.rs") {
		t.Fatal("assert failed: !(len(paths) == 2 && paths[0] == \"b/file.py\" && paths[1] == \"z.rs\")")
	}
}

func Test_QualityGit_QualityGitSeparatesMissingObjectsFromOversizedBlobs(t *testing.T) {
	if cqBlobHeader("HEAD:my file missing") != nil {
		t.Fatal("assert failed: cqBlobHeader(\"HEAD:my file missing\") != nil")
	}
	if !rt.Equal(cqBlobHeader("ab34 blob 2097152"), new(rt.Tuple2[bool, int]{A: true, B: 2097152})) {
		t.Fatal("assert failed: !rt.Equal(cqBlobHeader(\"ab34 blob 2097152\"), new(rt.Tuple2[bool, int]{A: true, B: 2097152}))")
	}
	if !rt.Equal(cqBlobHeader("ab34 blob 2097153"), new(rt.Tuple2[bool, int]{A: false, B: 2097153})) {
		t.Fatal("assert failed: !rt.Equal(cqBlobHeader(\"ab34 blob 2097153\"), new(rt.Tuple2[bool, int]{A: false, B: 2097153}))")
	}
	if !rt.Equal(cqBlobHeader("ab34 tree 100"), new(rt.Tuple2[bool, int]{A: false, B: 100})) {
		t.Fatal("assert failed: !rt.Equal(cqBlobHeader(\"ab34 tree 100\"), new(rt.Tuple2[bool, int]{A: false, B: 100}))")
	}
}

func Test_QualityGit_QualityTreeHashesNormalizeLineEndingsAndDetectChanges(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/a.rs", "x\r\n"); err != nil {
		t.Fatal(err)
	}
	hash := cqTreeSha(h, "/repo", nil, []string{"b.py", "a.rs"}, false)
	if err := h.Fs.WriteText("/repo/a.rs", "x\n"); err != nil {
		t.Fatal(err)
	}
	if hash != cqTreeSha(h, "/repo", nil, []string{"a.rs", "b.py"}, false) {
		t.Fatal("assert failed: hash != cqTreeSha(h, \"/repo\", nil, []string{\"a.rs\", \"b.py\"}, false)")
	}
	if err := h.Fs.WriteText("/repo/b.py", ""); err != nil {
		t.Fatal(err)
	}
	if hash == cqTreeSha(h, "/repo", nil, []string{"a.rs", "b.py"}, false) {
		t.Fatal("assert failed: hash == cqTreeSha(h, \"/repo\", nil, []string{\"a.rs\", \"b.py\"}, false)")
	}
}
