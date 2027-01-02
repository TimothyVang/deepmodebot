package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_PrVoice_PrThreadVoicesRequireAuthorizedCommentsAndParseReviewerSignatures(t *testing.T) {
	comment, err := jsonx.Parse("{\"id\":31,\"created_at\":\"2026-02-09T12:34:59Z\",\"body\":\"**dmb verifier 2 · tests · omp (model)** · head `12345`\\nChecked sum.\\n\"}")
	if err != nil {
		t.Fatal(err)
	}
	if ptVoice(comment, nil) != nil {
		t.Fatal("assert failed: ptVoice(comment, nil) != nil")
	}
	found := ptVoice(tourPut(comment, "author_association", cockpitStr("MEMBER")), nil)
	if found == nil {
		found = new(jsonx.Value{})
	}
	var voice jsonx.Value = *found
	if boardDisplay(voice, "kind", "") != "verifier" {
		t.Fatal("assert failed: boardDisplay(voice, \"kind\", \"\") != \"verifier\"")
	}
	v, _ := voice.Get("number")
	if !rt.Equal(v.AsInt(), new(2)) {
		t.Fatal("assert failed: !rt.Equal(v.AsInt(), new(2))")
	}
	if !(boardDisplay(voice, "agent", "") == "omp" && boardDisplay(voice, "model", "") == "model") {
		t.Fatal("assert failed: !(boardDisplay(voice, \"agent\", \"\") == \"omp\" && boardDisplay(voice, \"model\", \"\") == \"model\")")
	}
	if boardDisplay(voice, "lens", "") != "tests" {
		t.Fatal("assert failed: boardDisplay(voice, \"lens\", \"\") != \"tests\"")
	}
	digest := ptDigest([]jsonx.Value{voice}, true)
	if !(len(digest) == 2 && digest[0] == "\n12:34  verifier 2 · tests · omp (model)  @ 12345  (#31)") {
		t.Fatal("assert failed: !(len(digest) == 2 && digest[0] == \"\\n12:34  verifier 2 · tests · omp (model)  @ 12345  (#31)\")")
	}
	if digest[1] != "    Checked sum." {
		t.Fatal("assert failed: digest[1] != \"    Checked sum.\"")
	}
}

func Test_PrVoice_PrThreadPRReviewerGuidesRetainFirstLineAndTrunkChecksHaveNoNumber(t *testing.T) {
	comment, err := jsonx.Parse(`{"user":{"type":"Bot"},"body":"PR Reviewer Guide\nDetails"}`)
	if err != nil {
		t.Fatal(err)
	}
	found := ptVoice(comment, new(32))
	if found == nil {
		found = new(jsonx.Value{})
	}
	var voice jsonx.Value = *found
	if boardDisplay(voice, "kind", "") != "pr-agent" {
		t.Fatal("assert failed: boardDisplay(voice, \"kind\", \"\") != \"pr-agent\"")
	}
	digest := ptDigest([]jsonx.Value{voice}, true)
	if !(len(digest) == 3 && digest[1] == "    PR Reviewer Guide") {
		t.Fatal("assert failed: !(len(digest) == 3 && digest[1] == \"    PR Reviewer Guide\")")
	}
	found2 := ptSignature("**dmb trunk check · codex** · head x")
	if found2 == nil {
		found2 = new(jsonx.Value{})
	}
	var trunk jsonx.Value = *found2
	if boardDisplay(trunk, "kind", "") != "verifier" {
		t.Fatal("assert failed: boardDisplay(trunk, \"kind\", \"\") != \"verifier\"")
	}
	v, _ := trunk.Get("number")
	if !v.IsNull() {
		t.Fatal("assert failed: !v.IsNull()")
	}
	if ptSignature("**dmb verifier 12** · head x") != nil {
		t.Fatal("assert failed: ptSignature(\"**dmb verifier 12** · head x\") != nil")
	}
	if ptPrintable("a\r\n\tb") != "a\n\tb" {
		t.Fatal("assert failed: ptPrintable(\"a\\r\\n\\tb\") != \"a\\n\\tb\"")
	}
}
