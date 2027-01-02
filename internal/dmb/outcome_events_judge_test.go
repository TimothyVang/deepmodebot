package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_OutcomeEventsJudge_JudgeObservationsValidateBothPacksBeforeSavingAndReparseKeepsExistingReplies(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	runs := "/repo/.scratch/demo-runs"
	for _, dir := range []string{"judge-1", "judge-2"} {
		if err := h.Fs.MakeDirAll(runs + "/" + dir); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Fs.WriteText(runs+"/judge-models.json", `["a","b"]`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(runs+"/judge-1/meta.json", `{"pack":"one"}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(runs+"/judge-2/meta.json", "{}"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(outcomeJudgeInputs(h, "/repo", []string{"demo"})).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeJudgeInputs(h, \"/repo\", []string{\"demo\"})).Err == nil")
	}
	v, err := h.Fs.Exists(runs + "/judge-1/reply.md")
	if err != nil {
		t.Fatal(err)
	}
	if v {
		t.Fatal("assert failed: v")
	}
	if err := h.Fs.WriteText(runs+"/judge-2/meta.json", `{"pack":"two"}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(runs+"/judge-1/reply.md", "  a\r\nb\r  "); err != nil {
		t.Fatal(err)
	}
	obs, err := outcomeLoadJudgeObservations(h, "/repo", "demo", true)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(obs) == 2 && obs[0].B.Reply == "a\nb") {
		t.Fatal("assert failed: !(len(obs) == 2 && obs[0].B.Reply == \"a\\nb\")")
	}
	v2, err := h.Fs.ReadText(runs + "/judge-1/reply.md")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "  a\r\nb\r  " {
		t.Fatal("assert failed: v2 != \"  a\\r\\nb\\r  \"")
	}
	v3, err := h.Fs.ReadText(runs + "/judge-2/reply.md")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != workflowLocalText("\n") {
		t.Fatal("assert failed: v3 != workflowLocalText(\"\\n\")")
	}
}
