package dmb

import (
	"encoding/hex"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_WorkflowPrepareSnapshot_WorkflowSnapshotsHashExactBytesOmitRuntimePathsAndRefuseOverwrites(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	project := "/repo"
	if err := h.Fs.MakeDirAll(nativeJoin(project, "src/.scratch")); err != nil {
		t.Fatal(err)
	}
	path := nativeJoin(project, "src/a")
	if err := h.Fs.WriteText(path, "hello\r\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(project, "src/.scratch/temp"), "ignored"); err != nil {
		t.Fatal(err)
	}
	hashes, err := wfSnapshot(h, project, new("/artifacts"))
	if err != nil {
		t.Fatal(err)
	}
	if hashes.Len() != 1 {
		t.Fatal("assert failed: hashes.Len() != 1")
	}
	v, ok := hashes.Get("src/a")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != hex.EncodeToString(rt.SHA256([]byte("hello\r\n"))) {
		t.Fatal("assert failed: v != hex.EncodeToString(rt.SHA256([]byte(\"hello\\r\\n\")))")
	}
	v2, err := h.Fs.ReadText(nativeJoin("/artifacts", "src/a"))
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "hello\r\n" {
		t.Fatal("assert failed: v2 != \"hello\\r\\n\"")
	}
	if rt.Try(wfSnapshot(h, project, new("/artifacts"))).Err == nil {
		t.Fatal("assert failed: rt.Try(wfSnapshot(h, project, new(\"/artifacts\"))).Err == nil")
	}
	result := rt.Try(wfSnapshotBytes(h, path, 6))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok2 := result.Err.(UsageError)
	if !(ok2 && failure.Message == "project capture exceeds 10 MB") {
		t.Fatal("assert failed: !(ok2 && failure.Message == \"project capture exceeds 10 MB\")")
	}
	v3, err := wfSnapshot(h, "/absent", nil)
	if err != nil {
		t.Fatal(err)
	}
	if v3.Len() != 0 {
		t.Fatal("assert failed: v3.Len() != 0")
	}
}
