package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_BoardInput_BoardInputsCombineFileStdinAndFlagsBeforeAttachingSubchecks(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Stdio = sys.CaptureStdio()
	if err := h.Fs.WriteText("/specs.json", `{"specs":[{"id":" A ","title":" Report ","proof_kind":"Artifact","proof":"doc.txt","subchecks":["file exists",{"id":"format","label":"formatted","passed":true}]}]}`); err != nil {
		t.Fatal(err)
	}
	h.Stdio.Feed(`[{"id":"B","title":"Review","proof_kind":"critic","check":"useful","gap_to_100":" issue ","next_action":" inspect " }]`)
	specs, err := boardInputs(h, []string{"--spec", "C | Third | critic: x|y:z", "--stdin", "--specs-json=/specs.json", "--spec=D|Fourth|artifact:path", "--subcheck=A|last|last check", "--subcheck", "C|c3|test output|cmd:git status --short"})
	if err != nil {
		t.Fatal(err)
	}
	if len(specs) != 4 {
		t.Fatal("assert failed: len(specs) != 4")
	}
	if !(specs[0].ID == "A" && specs[0].ProofKind == "artifact" && specs[0].ProofCmd == "doc.txt") {
		t.Fatal("assert failed: !(specs[0].ID == \"A\" && specs[0].ProofKind == \"artifact\" && specs[0].ProofCmd == \"doc.txt\")")
	}
	if !(len(specs[0].Subchecks) == 3 && specs[0].Subchecks[0].ID == "c1") {
		t.Fatal("assert failed: !(len(specs[0].Subchecks) == 3 && specs[0].Subchecks[0].ID == \"c1\")")
	}
	if !(!specs[0].Subchecks[1].Passed && specs[0].Subchecks[2].ID == "last") {
		t.Fatal("assert failed: !(!specs[0].Subchecks[1].Passed && specs[0].Subchecks[2].ID == \"last\")")
	}
	if specs[0].NextAction != "Implement A (Report) and run verify" {
		t.Fatal("assert failed: specs[0].NextAction != \"Implement A (Report) and run verify\"")
	}
	if !(specs[1].ID == "B" && specs[1].GapTo100 == "issue" && specs[1].NextAction == "inspect") {
		t.Fatal("assert failed: !(specs[1].ID == \"B\" && specs[1].GapTo100 == \"issue\" && specs[1].NextAction == \"inspect\")")
	}
	if !(specs[2].ID == "C" && specs[2].ProofCmd == "x|y:z") {
		t.Fatal("assert failed: !(specs[2].ID == \"C\" && specs[2].ProofCmd == \"x|y:z\")")
	}
	if specs[2].Subchecks[0].ProofCmd != "git status --short" {
		t.Fatal("assert failed: specs[2].Subchecks[0].ProofCmd != \"git status --short\"")
	}
	if specs[3].NextAction != "Implement D (Fourth) and verify with artifact:path" {
		t.Fatal("assert failed: specs[3].NextAction != \"Implement D (Fourth) and verify with artifact:path\"")
	}
}

func Test_BoardInput_BoardInputsRejectDuplicateIdsInvalidProofsAndUnknownParents(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Stdio = sys.NullStdio()
	one := "--spec=S1|Report|artifact:out"
	if rt.Try(boardInputs(h, []string{one, one})).Err == nil {
		t.Fatal("assert failed: rt.Try(boardInputs(h, []string{one, one})).Err == nil")
	}
	if rt.Try(boardInputs(h, []string{one, "--subcheck=S1|x|first", "--subcheck=S1|x|second"})).Err == nil {
		t.Fatal("assert failed: rt.Try(boardInputs(h, []string{one, \"--subcheck=S1|x|first\", \"--subcheck=S1|x|second\"})).Err == nil")
	}
	if rt.Try(boardInputs(h, []string{one, "--subcheck=MISSING|x|first"})).Err == nil {
		t.Fatal("assert failed: rt.Try(boardInputs(h, []string{one, \"--subcheck=MISSING|x|first\"})).Err == nil")
	}
	if rt.Try(boardInputs(h, []string{one, "--subcheck=S1|x|first|artifact:out"})).Err == nil {
		t.Fatal("assert failed: rt.Try(boardInputs(h, []string{one, \"--subcheck=S1|x|first|artifact:out\"})).Err == nil")
	}
	if rt.Try(boardParseSpec("_id|Report|critic:check")).Err == nil {
		t.Fatal("assert failed: rt.Try(boardParseSpec(\"_id|Report|critic:check\")).Err == nil")
	}
	if rt.Try(boardParseSpec("S1|Report|artifact: ")).Err == nil {
		t.Fatal("assert failed: rt.Try(boardParseSpec(\"S1|Report|artifact: \")).Err == nil")
	}
	if rt.Try(boardParseSpec("S1|Report|invalid:value")).Err == nil {
		t.Fatal("assert failed: rt.Try(boardParseSpec(\"S1|Report|invalid:value\")).Err == nil")
	}
	if rt.Try(boardInputs(h, []string{})).Err == nil {
		t.Fatal("assert failed: rt.Try(boardInputs(h, []string{})).Err == nil")
	}
}
