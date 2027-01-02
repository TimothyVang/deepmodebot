package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_SimRender_SIMEmptyPromptAndMarkdownMatchTheFirstRunInstructions(t *testing.T) {
	value := simEmpty(jsonx.Value{})
	prompt := simPrompt(value, "proposer")
	if !strings.HasPrefix(prompt, "<self-improvement-memory role=\"proposer\"") {
		t.Fatal("assert failed: !strings.HasPrefix(prompt, \"<self-improvement-memory role=\\\"proposer\\\"\")")
	}
	if !strings.Contains(prompt, "Problems: none recorded yet; the first accepted harness edit opens P1.") {
		t.Fatal("assert failed: !strings.Contains(prompt, \"Problems: none recorded yet; the first accepted harness edit opens P1.\")")
	}
	if !strings.HasSuffix(prompt, "</self-improvement-memory>") {
		t.Fatal("assert failed: !strings.HasSuffix(prompt, \"</self-improvement-memory>\")")
	}
	if !(!strings.Contains(prompt, "Carried from:") && !strings.Contains(prompt, "Merged problem aliases:")) {
		t.Fatal("assert failed: !(!strings.Contains(prompt, \"Carried from:\") && !strings.Contains(prompt, \"Merged problem aliases:\"))")
	}
	if simMarkdown(value) != "# Self-Improvement Memory: 0 problem(s)\n" {
		t.Fatal("assert failed: simMarkdown(value) != \"# Self-Improvement Memory: 0 problem(s)\\n\"")
	}
}

func Test_SimRender_SIMPromptsAndMarkdownRetainMissesAndOrderedProvenance(t *testing.T) {
	value, err := jsonx.Parse(`{"aliases":{"P3":"P1"},"carried_from":{"into":"new","arm":"base"},"problems":[{"id":"P1","name":"branch","opened_round":3,"attempts":[{"round":4,"sample":"s1","domain":"d","benchmark":"b","policy":"p","passed":1,"total":2,"what":"change","files":["a"],"predicted":["x","y"],"fixed":["x"],"missed":["y"]}]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	prompt := simPrompt(value, "selector")
	if !strings.Contains(prompt, `Carried from: {"arm":"base","into":"new"}`) {
		t.Fatal("assert failed: !strings.Contains(prompt, `Carried from: {\"arm\":\"base\",\"into\":\"new\"}`)")
	}
	if !strings.Contains(prompt, `Merged problem aliases: {"P3":"P1"}`) {
		t.Fatal("assert failed: !strings.Contains(prompt, `Merged problem aliases: {\"P3\":\"P1\"}`)")
	}
	if !strings.Contains(prompt, "Problems (1), every attempt kept, misses included:") {
		t.Fatal("assert failed: !strings.Contains(prompt, \"Problems (1), every attempt kept, misses included:\")")
	}
	if simMarkdown(value) != `# Self-Improvement Memory: 1 problem(s)

## P1: branch (opened round 3)
- round 4 s1 [d / b / p] 1/2: change
  files ["a"]; predicted ["x","y"]; fixed ["x"]; missed ["y"]
` {
		t.Fatal("assert failed: simMarkdown(value) != `# Self-Improvement Memory: 1 problem(s)\n\n## P1: branch (opened round 3)\n- round 4 s1 [d / b / p] 1/2: change\n  files [\"a\"]; predicted [\"x\",\"y\"]; fixed [\"x\"]; missed [\"y\"]\n`")
	}
}

func Test_SimRender_SIMTransferPreservesProvenanceInFullProblemOnlyAndEmptyModes(t *testing.T) {
	v, err := jsonx.Parse(`{"next_id":7,"aliases":{"P3":"P1"},"problems":[{"id":"P1","name":"branch","attempts":[{"what":"change"}]}],"extra":"keep"}`)
	if err != nil {
		t.Fatal(err)
	}
	src := SimStore{Sha: "source-sha", Value: v}
	full, err := simTransferValue(src, SimArgs{
		SourceArm: "base",
		Into:      "test",
		Cmd:       "check",
		Root:      ".",
		Role:      "proposer",
		Fmt:       "prompt",
		RoundNum:  1,
		Sample:    "s1",
		Split:     "evolve",
		Accepted:  true,
		Mode:      "full",
	})
	if err != nil {
		t.Fatal(err)
	}
	if simRenderText(full, "extra") != "keep" {
		t.Fatal("assert failed: simRenderText(full, \"extra\") != \"keep\"")
	}
	v2, ok := full.Get("carried_from")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if simRenderText(v2, "arm") != "base" {
		t.Fatal("assert failed: simRenderText(v2, \"arm\") != \"base\"")
	}
	v3, ok2 := full.Get("problems")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v4, ok3 := v3.At(0)
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	v5, ok4 := v4.Get("attempts")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if v5.Len() != 1 {
		t.Fatal("assert failed: v5.Len() != 1")
	}
	problems, err := simTransferValue(src, SimArgs{
		Mode:     "problem-only",
		Cmd:      "check",
		Root:     ".",
		Role:     "proposer",
		Fmt:      "prompt",
		RoundNum: 1,
		Sample:   "s1",
		Split:    "evolve",
		Accepted: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if simRenderNum(problems, "next_id") != 7 {
		t.Fatal("assert failed: simRenderNum(problems, \"next_id\") != 7")
	}
	v6, ok5 := problems.Get("aliases")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if v6.Len() != 1 {
		t.Fatal("assert failed: v6.Len() != 1")
	}
	v7, ok6 := problems.Get("problems")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	p, ok7 := v7.At(0)
	if !ok7 {
		t.Fatal(rt.NotFound{})
	}
	v8, ok8 := p.Get("attempts")
	if !ok8 {
		t.Fatal(rt.NotFound{})
	}
	if v8.Len() != 0 {
		t.Fatal("assert failed: v8.Len() != 0")
	}
	v9, ok9 := p.Get("opened_round")
	if !ok9 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v9.AsInt64(), new(int64(0))) {
		t.Fatal("assert failed: !rt.Equal(v9.AsInt64(), new(int64(0)))")
	}
	empty, err := simTransferValue(src, SimArgs{
		Mode:     "none",
		Cmd:      "check",
		Root:     ".",
		Role:     "proposer",
		Fmt:      "prompt",
		RoundNum: 1,
		Sample:   "s1",
		Split:    "evolve",
		Accepted: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !(simRenderCount(empty, "problems") == 0 && simRenderNum(empty, "next_id") == 1) {
		t.Fatal("assert failed: !(simRenderCount(empty, \"problems\") == 0 && simRenderNum(empty, \"next_id\") == 1)")
	}
	v10, ok10 := empty.Get("carried_from")
	if !ok10 {
		t.Fatal(rt.NotFound{})
	}
	if simRenderText(v10, "source_sha256") != "source-sha" {
		t.Fatal("assert failed: simRenderText(v10, \"source_sha256\") != \"source-sha\"")
	}
	v11, ok11 := empty.Get("carried_from")
	if !ok11 {
		t.Fatal(rt.NotFound{})
	}
	if simRenderText(v11, "arm") != "source" {
		t.Fatal("assert failed: simRenderText(v11, \"arm\") != \"source\"")
	}
}

func Test_SimRender_SIMInitIsIdempotentAndTransferAcceptsAStandaloneSourceFile(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.TestProcess()
	h.Clock = sys.FixedClock()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	first, err := simInit(h, "/repo", false)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := first.Get("created")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsBool(), new(true)) {
		t.Fatal("assert failed: !rt.Equal(v.AsBool(), new(true))")
	}
	again, err := simInit(h, "/repo", false)
	if err != nil {
		t.Fatal(err)
	}
	v2, ok2 := again.Get("created")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v2.AsBool(), new(false))")
	}
	if simRenderText(again, "sha256") != simRenderText(first, "sha256") {
		t.Fatal("assert failed: simRenderText(again, \"sha256\") != simRenderText(first, \"sha256\")")
	}
	path := "/repo/standalone.json"
	report, err := simTransfer(h, SimArgs{
		Source:   new(simRenderText(first, "path")),
		Dest:     new(path),
		Mode:     "none",
		Cmd:      "check",
		Root:     ".",
		Role:     "proposer",
		Fmt:      "prompt",
		RoundNum: 1,
		Sample:   "s1",
		Split:    "evolve",
		Accepted: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	store, err := simTransferSource(h, path)
	if err != nil {
		t.Fatal(err)
	}
	if store.Sha != simRenderText(report, "sha256") {
		t.Fatal("assert failed: store.Sha != simRenderText(report, \"sha256\")")
	}
	v3, ok3 := store.Value.Get("carried_from")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if simRenderText(v3, "mode") != "none" {
		t.Fatal("assert failed: simRenderText(v3, \"mode\") != \"none\"")
	}
}
