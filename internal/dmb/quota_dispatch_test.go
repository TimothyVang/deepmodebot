package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_QuotaDispatch_QuotaCheckpointRecordsListsSeparatelyAndDetectsChangesToProjectFiles(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.TestProcess()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	if err := h.Fs.MakeDirAll("/project"); err != nil {
		t.Fatal(err)
	}
	save, err := quotaSaveArgs([]string{"save", "--root", "/project", "--slug", "work", "--done", "a", "b", "--finding", "x", "--done", "c", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if !(len(save.Checkpoint.DoneSteps) == 3 && len(save.Checkpoint.OpenFindings) == 1) {
		t.Fatal("assert failed: !(len(save.Checkpoint.DoneSteps) == 3 && len(save.Checkpoint.OpenFindings) == 1)")
	}
	if _, err := quotaCheckpoint(h, save); err != nil {
		t.Fatal(err)
	}
	load, err := quotaSaveArgs([]string{"load", "--root", "/project", "--slug", "work", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	v, err := quotaCheckpoint(h, load)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := jsonx.Parse(v)
	if err != nil {
		t.Fatal(err)
	}
	v3, ok := v2.Get("stale_tree")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v3.AsBool(), new(false))")
	}
	if err := h.Fs.WriteText("/project/change.md", "changed"); err != nil {
		t.Fatal(err)
	}
	v4, err := quotaCheckpoint(h, load)
	if err != nil {
		t.Fatal(err)
	}
	v5, err := jsonx.Parse(v4)
	if err != nil {
		t.Fatal(err)
	}
	v6, ok2 := v5.Get("stale_tree")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v6.AsBool(), new(true)) {
		t.Fatal("assert failed: !rt.Equal(v6.AsBool(), new(true))")
	}
	if rt.Try(quotaSaveArgs([]string{"load", "--slug", "work"})).Err == nil {
		t.Fatal("assert failed: rt.Try(quotaSaveArgs([]string{\"load\", \"--slug\", \"work\"})).Err == nil")
	}
}
