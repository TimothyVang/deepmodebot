package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_WorkflowPaths_WorkflowEvidencePathsExcludeParentComponentsAndFilesAreSingleUse(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/run"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(workflowInside(h, "/run", "one/../two")).Err == nil {
		t.Fatal("assert failed: rt.Try(workflowInside(h, \"/run\", \"one/../two\")).Err == nil")
	}
	if rt.Try(workflowInside(h, "/run", "/root")).Err == nil {
		t.Fatal("assert failed: rt.Try(workflowInside(h, \"/run\", \"/root\")).Err == nil")
	}
	path, err := workflowInside(h, "/run", "result")
	if err != nil {
		t.Fatal(err)
	}
	if err := workflowWriteNew(h, path, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(workflowWriteNew(h, path, []byte("second"))).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(workflowWriteNew(h, path, []byte(\"second\"))).Err == nil")
	}
	v, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if v != "first" {
		t.Fatal("assert failed: v != \"first\"")
	}
}

func Test_WorkflowPaths_OutcomeWhitespaceFollowsPythonTranscriptTrimming(t *testing.T) {
	if outcomeTrim(" \x1cdata\u00a0") != "data" {
		t.Fatal("assert failed: outcomeTrim(\" \\x1cdata\\u00a0\") != \"data\"")
	}
	if outcomeTrimEnd("  test\x1f") != "  test" {
		t.Fatal("assert failed: outcomeTrimEnd(\"  test\\x1f\") != \"  test\"")
	}
	if outcomeTrim("\x1e") != "" {
		t.Fatal("assert failed: outcomeTrim(\"\\x1e\") != \"\"")
	}
}
