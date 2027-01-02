package dmb

import (
	"encoding/hex"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_WorkflowPrepare_WorkflowPreparationAcceptsEitherFlagOrderAndHashesSeededLocalText(t *testing.T) {
	v, err := wfPrepareArgs([]string{"demo", "--ref", "tag", "--id", "test"})
	if err != nil {
		t.Fatal(err)
	}
	if v.Reference != "tag" {
		t.Fatal("assert failed: v.Reference != \"tag\"")
	}
	v2, err := wfPrepareArgs([]string{"demo", "--id", "test", "--ref", "tag"})
	if err != nil {
		t.Fatal(err)
	}
	if v2.ID != "test" {
		t.Fatal("assert failed: v2.ID != \"test\"")
	}
	if rt.Try(wfPrepareArgs([]string{"demo", "--id", "test", "--id", "test"})).Err == nil {
		t.Fatal("assert failed: rt.Try(wfPrepareArgs([]string{\"demo\", \"--id\", \"test\", \"--id\", \"test\"})).Err == nil")
	}
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/project"); err != nil {
		t.Fatal(err)
	}
	seed, err := jsonx.Parse(`{"src/./a.txt":"sample\n","src/.scratch/log":"ignored"}`)
	if err != nil {
		t.Fatal(err)
	}
	hashes, err := wfPrepareSeed(h, "/project", seed)
	if err != nil {
		t.Fatal(err)
	}
	if hashes.Len() != 1 {
		t.Fatal("assert failed: hashes.Len() != 1")
	}
	v3, ok := hashes.Get("src/a.txt")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v3 != hex.EncodeToString(rt.SHA256([]byte(workflowLocalText("sample\n")))) {
		t.Fatal("assert failed: v3 != hex.EncodeToString(rt.SHA256([]byte(workflowLocalText(\"sample\\n\"))))")
	}
	v5 := wfDigest(wfSnapshotJSON(hashes))
	v4, err := wfSnapshot(h, "/project", nil)
	if err != nil {
		t.Fatal(err)
	}
	if v5 != wfDigest(wfSnapshotJSON(v4)) {
		t.Fatal("assert failed: v5 != wfDigest(wfSnapshotJSON(v4))")
	}
	if rt.Try(wfPrepareSeed(h, "/project", seed)).Err == nil {
		t.Fatal("assert failed: rt.Try(wfPrepareSeed(h, \"/project\", seed)).Err == nil")
	}
}
