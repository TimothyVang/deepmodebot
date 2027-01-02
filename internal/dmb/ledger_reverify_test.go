package dmb

import (
	"encoding/hex"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LedgerReverify_ReverificationEnforcesSignerPriorityAndProducerMembership(t *testing.T) {
	var keys rt.Map[string, string]
	keys.Insert("worker", "w")
	keys.Insert("other", "o")
	ctx := LedgerContext{
		Root:      "/repo",
		Sdir:      "/state",
		Slug:      "sample",
		Refs:      rt.Map[string, string]{},
		Producers: []string{"worker", "dgx-spark"},
		Keys:      rt.Clone(keys),
	}
	if ledgerJudgeKey(ctx, false, "worker") != "" {
		t.Fatal("assert failed: ledgerJudgeKey(ctx, false, \"worker\") != \"\"")
	}
	if ledgerJudgeKey(ctx, false, "dgx-spark") != "" {
		t.Fatal("assert failed: ledgerJudgeKey(ctx, false, \"dgx-spark\") != \"\"")
	}
	if ledgerJudgeKey(ctx, true, "worker") != "w" {
		t.Fatal("assert failed: ledgerJudgeKey(ctx, true, \"worker\") != \"w\"")
	}
	if ledgerJudgeKey(ctx, true, "other") != "" {
		t.Fatal("assert failed: ledgerJudgeKey(ctx, true, \"other\") != \"\"")
	}
	ctx.Keys.Insert("dgx-spark", "d")
	ctx.Keys.Insert("supervisor", "s")
	if ledgerJudgeKey(ctx, true, "supervisor") != "s" {
		t.Fatal("assert failed: ledgerJudgeKey(ctx, true, \"supervisor\") != \"s\"")
	}
	ctx.Keys.Insert("loop-supervisor", "l")
	if ledgerJudgeKey(ctx, true, "supervisor") != "" {
		t.Fatal("assert failed: ledgerJudgeKey(ctx, true, \"supervisor\") != \"\"")
	}
	if ledgerJudgeKey(ctx, true, "loop-supervisor") != "l" {
		t.Fatal("assert failed: ledgerJudgeKey(ctx, true, \"loop-supervisor\") != \"l\"")
	}
	if ledgerJudgeKey(ctx, false, "loop-supervisor") != "" {
		t.Fatal("assert failed: ledgerJudgeKey(ctx, false, \"loop-supervisor\") != \"\"")
	}
	if ledgerJudgeKey(ctx, false, "dgx-spark") != "d" {
		t.Fatal("assert failed: ledgerJudgeKey(ctx, false, \"dgx-spark\") != \"d\"")
	}
}

func Test_LedgerReverify_ReverificationRejectsPartialOrMalformedComparedReferences(t *testing.T) {
	var refs rt.Map[string, string]
	if !ledgerComparedRefs("malformed", refs) {
		t.Fatal("assert failed: !ledgerComparedRefs(\"malformed\", refs)")
	}
	refs.Insert("a", "expected")
	if ledgerComparedRefs("{}", refs) {
		t.Fatal("assert failed: ledgerComparedRefs(\"{}\", refs)")
	}
	if ledgerComparedRefs(`{"a":"expected","b":1}`, refs) {
		t.Fatal("assert failed: ledgerComparedRefs(`{\"a\":\"expected\",\"b\":1}`, refs)")
	}
	if ledgerComparedRefs(`{"a":"old"}`, refs) {
		t.Fatal("assert failed: ledgerComparedRefs(`{\"a\":\"old\"}`, refs)")
	}
	if !ledgerComparedRefs(`{"a":"expected","b":"extra"}`, refs) {
		t.Fatal("assert failed: !ledgerComparedRefs(`{\"a\":\"expected\",\"b\":\"extra\"}`, refs)")
	}
	if ledgerStrMap("[]") != nil {
		t.Fatal("assert failed: ledgerStrMap(\"[]\") != nil")
	}
}

func Test_LedgerReverify_MeshJudgeEvidenceRequiresOwnedStateRendersWithUnchangedBytes(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	ctx := LedgerContext{
		Root:      "/repo",
		Sdir:      "/repo/state",
		Slug:      "sample",
		Refs:      rt.Map[string, string]{},
		Producers: []string{},
		Keys:      rt.Map[string, string]{},
	}
	if err := h.Fs.MakeDirAll("/repo/state/judge"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/state/judge/owned_front.png", "sample"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/state/judge/other.png", "sample"); err != nil {
		t.Fatal(err)
	}
	sha := hex.EncodeToString(rt.SHA256([]byte("sample")))
	var renders rt.Map[string, string]
	renders.Insert("state:judge/owned_front.png", sha)
	if !rt.Equal(ledgerRenderNames(h, ctx, "model.GLB", renders), []string{"owned_front.png"}) {
		t.Fatal("assert failed: !rt.Equal(ledgerRenderNames(h, ctx, \"model.GLB\", renders), []string{\"owned_front.png\"})")
	}
	renders.Insert("state:judge/other.png", sha)
	if len(ledgerRenderNames(h, ctx, "model.GLB", renders)) != 0 {
		t.Fatal("assert failed: len(ledgerRenderNames(h, ctx, \"model.GLB\", renders)) != 0")
	}
	if !rt.Equal(ledgerRenderNames(h, ctx, "cover.png", renders), []string{"other.png", "owned_front.png"}) {
		t.Fatal("assert failed: !rt.Equal(ledgerRenderNames(h, ctx, \"cover.png\", renders), []string{\"other.png\", \"owned_front.png\"})")
	}
	if err := h.Fs.WriteText("/repo/state/judge/owned_front.png", "changed"); err != nil {
		t.Fatal(err)
	}
	if len(ledgerRenderNames(h, ctx, "cover.png", renders)) != 0 {
		t.Fatal("assert failed: len(ledgerRenderNames(h, ctx, \"cover.png\", renders)) != 0")
	}
}
