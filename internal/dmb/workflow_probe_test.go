package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_WorkflowProbe_WorkflowProbeChecksImmutableBaselinesAndMissingArtifactsIndependently(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	scenario, err := jsonx.Parse(`{"artifacts":["docs/*.md"],"immutable":["a","b"]}`)
	if err != nil {
		scenario = jsonx.Value{}
	}
	var hashes rt.Map[string, string]
	hashes.Insert("a", "same")
	initial := rt.Clone(hashes)
	if rt.Try(wfProbeChecks(h, "project", hashes, scenario, initial)).Err == nil {
		t.Fatal("assert failed: rt.Try(wfProbeChecks(h, \"project\", hashes, scenario, initial)).Err == nil")
	}
	initial.Insert("b", "gone")
	checks, _ := wfProbeChecks(h, "project", hashes, scenario, initial)
	if checks.Len() != 3 {
		t.Fatal("assert failed: checks.Len() != 3")
	}
	v, _ := checks.Get("protected:a")
	if !v {
		t.Fatal("assert failed: !v")
	}
	v2, ok2 := checks.Get("protected:b")
	if !ok2 {
		v2 = true
	}
	if v2 {
		t.Fatal("assert failed: v2")
	}
	v3, ok3 := checks.Get("artifact:docs/*.md")
	if !ok3 {
		v3 = true
	}
	if v3 {
		t.Fatal("assert failed: v3")
	}
	if wfProbeAll(checks) {
		t.Fatal("assert failed: wfProbeAll(checks)")
	}
}
