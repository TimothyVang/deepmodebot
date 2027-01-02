package dmb

import (
	"encoding/hex"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_RulesDecide_RuleTargetsRejectEscapesAndSymlinkAncestorsWithoutFollowingAFinalLink(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/other"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/other/AGENTS.md", "original"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/other", "/repo/alias"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(rulesSafeTarget(h, "/repo", "../AGENTS.md", false)).Err == nil {
		t.Fatal("assert failed: rt.Try(rulesSafeTarget(h, \"/repo\", \"../AGENTS.md\", false)).Err == nil")
	}
	if rt.Try(rulesSafeTarget(h, "/repo", "C:\\outside", false)).Err == nil {
		t.Fatal("assert failed: rt.Try(rulesSafeTarget(h, \"/repo\", \"C:\\\\outside\", false)).Err == nil")
	}
	if rt.TryUnit(rulesSafeWrite(h, "/repo", "alias/AGENTS.md", rulesBytes("new"))).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(rulesSafeWrite(h, \"/repo\", \"alias/AGENTS.md\", rulesBytes(\"new\"))).Err == nil")
	}
	if rt.TryUnit(rulesUnlink(h, "/repo", "alias/AGENTS.md")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(rulesUnlink(h, \"/repo\", \"alias/AGENTS.md\")).Err == nil")
	}
	if err := h.Fs.Symlink("/other/AGENTS.md", "/repo/AGENTS.md"); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(rulesSafeWrite(h, "/repo", "AGENTS.md", rulesBytes("new"))).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(rulesSafeWrite(h, \"/repo\", \"AGENTS.md\", rulesBytes(\"new\"))).Err == nil")
	}
	if err := rulesUnlink(h, "/repo", "AGENTS.md"); err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.ReadText("/other/AGENTS.md")
	if err != nil {
		t.Fatal(err)
	}
	if v != "original" {
		t.Fatal("assert failed: v != \"original\"")
	}
	v2, err := h.Fs.Exists("/repo/AGENTS.md")
	if err != nil {
		t.Fatal(err)
	}
	if v2 {
		t.Fatal("assert failed: v2")
	}
}

func Test_RulesDecide_RuleDecisionsCheckStaleAndDuplicateProposalsBeforeUpdatingAnyItems(t *testing.T) {
	state := RuleState{Current: rt.Map[string, []byte]{}, Kept: rt.Map[string, []byte]{}}
	proposal, err := jsonx.Parse(`{"kind":"proposal","item":"AGENTS.md","id":"p1234567","base_sha256":null}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := rulesGroup([]jsonx.Value{proposal}, state, true)
	if err != nil {
		t.Fatal(err)
	}
	if v.Len() != 1 {
		t.Fatal("assert failed: v.Len() != 1")
	}
	if rt.Try(rulesGroup([]jsonx.Value{proposal, proposal}, state, true)).Err == nil {
		t.Fatal("assert failed: rt.Try(rulesGroup([]jsonx.Value{proposal, proposal}, state, true)).Err == nil")
	}
	state.Current.Insert("AGENTS.md", rulesBytes("different"))
	if rt.Try(rulesGroup([]jsonx.Value{proposal}, state, true)).Err == nil {
		t.Fatal("assert failed: rt.Try(rulesGroup([]jsonx.Value{proposal}, state, true)).Err == nil")
	}
	v2, err := rulesGroup([]jsonx.Value{proposal}, state, false)
	if err != nil {
		t.Fatal(err)
	}
	if v2.Len() != 1 {
		t.Fatal("assert failed: v2.Len() != 1")
	}
}

func Test_RulesDecide_RuleLedgerPreservesExtensionFieldsAndRetainsOnlyReferencedBlobs(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	data, err := jsonx.Parse(`{"version":1,"owner":"old","signature":"old","approved":{},"history":[],"custom":7}`)
	if err != nil {
		t.Fatal(err)
	}
	edits := rulesEdits(data)
	if err := rulesApproveData(h, "/repo", &edits, "AGENTS.md", rulesBytes("old"), true); err != nil {
		t.Fatal(err)
	}
	if err := rulesApproveData(h, "/repo", &edits, "AGENTS.md", rulesBytes("new"), false); err != nil {
		t.Fatal(err)
	}
	saved, err := rulesSave(h, "/repo", &edits)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := saved.Get("version")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsInt(), new(2)) {
		t.Fatal("assert failed: !rt.Equal(v.AsInt(), new(2))")
	}
	v2, ok2 := saved.Get("custom")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2.AsInt(), new(7)) {
		t.Fatal("assert failed: !rt.Equal(v2.AsInt(), new(7))")
	}
	if !(saved.Lookup("owner") == nil && saved.Lookup("signature") == nil && saved.Lookup("links") == nil) {
		t.Fatal("assert failed: !(saved.Lookup(\"owner\") == nil && saved.Lookup(\"signature\") == nil && saved.Lookup(\"links\") == nil)")
	}
	folder := nativeJoin("/repo", rulesBlobs)
	v3, err := h.Fs.List(folder)
	if err != nil {
		t.Fatal(err)
	}
	if len(v3) != 1 {
		t.Fatal("assert failed: len(v3) != 1")
	}
	v4, err := h.Fs.ReadText(nativeJoin(folder, hex.EncodeToString(rt.SHA256([]byte("new")))))
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "new" {
		t.Fatal("assert failed: v4 != \"new\"")
	}
}

func Test_RulesDecide_RuleInitAndOwnerDecisionsPreserveUnselectedBlocksAndVerifyProposalBases(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.SystemProcess()
	h.Clock = sys.FixedClock()
	root := "/.scratch/repo"
	h.Env.Set("HOME", "/home")
	if err := h.Fs.MakeDirAll("/home"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(root); err != nil {
		t.Fatal(err)
	}
	path := nativeJoin(root, "AGENTS.md")
	if err := h.Fs.WriteText(path, "one\nmiddle\ntwo\n"); err != nil {
		t.Fatal(err)
	}
	ledger, err := rulesInit(h, root, true)
	if err != nil {
		t.Fatal(err)
	}
	if !(rulesApproved(ledger).Len() == 1 && len(rulesRegistered(h)) == 1) {
		t.Fatal("assert failed: !(rulesApproved(ledger).Len() == 1 && len(rulesRegistered(h)) == 1)")
	}
	if rt.Try(rulesInit(h, root, true)).Err == nil {
		t.Fatal("assert failed: rt.Try(rulesInit(h, root, true)).Err == nil")
	}
	if err := h.Fs.WriteText(path, "ONE\nmiddle\nTWO\n"); err != nil {
		t.Fatal(err)
	}
	changes, err := rulesPending(h, root, false, ledger, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 2 {
		t.Fatal("assert failed: len(changes) != 2")
	}
	first := boardDisplay(changes[0], "id", "")
	v, err := rulesDecide(h, root, []string{first}, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 1 {
		t.Fatal("assert failed: len(v) != 1")
	}
	v2, err := rulesDecide(h, root, []string{}, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(v2) != 1 {
		t.Fatal("assert failed: len(v2) != 1")
	}
	v3, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "ONE\nmiddle\ntwo\n" {
		t.Fatal("assert failed: v3 != \"ONE\\nmiddle\\ntwo\\n\"")
	}
	prop, err := rulesPropose(h, root, "AGENTS.md", rulesBytes("proposal\n"), "improve example", "")
	if err != nil {
		t.Fatal(err)
	}
	if !(boardDisplay(prop, "by", "") == "agent" && len(rulesProposals(h, root)) == 1) {
		t.Fatal("assert failed: !(boardDisplay(prop, \"by\", \"\") == \"agent\" && len(rulesProposals(h, root)) == 1)")
	}
	v4, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "ONE\nmiddle\ntwo\n" {
		t.Fatal("assert failed: v4 != \"ONE\\nmiddle\\ntwo\\n\"")
	}
	id := boardDisplay(prop, "id", "")
	v5, err := rulesDecide(h, root, []string{id}, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(v5) != 1 {
		t.Fatal("assert failed: len(v5) != 1")
	}
	v6, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if !(v6 == "proposal\n" && len(rulesProposals(h, root)) == 0) {
		t.Fatal("assert failed: !(v6 == \"proposal\\n\" && len(rulesProposals(h, root)) == 0)")
	}
	finalLedger, err := rulesRequire(h, root)
	if err != nil {
		t.Fatal(err)
	}
	v7, err := rulesPending(h, root, false, finalLedger, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(v7) != 0 {
		t.Fatal("assert failed: len(v7) != 0")
	}
	v8, ok := finalLedger.Get("history")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	v9, ok2 := v8.At(3)
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v9, "reason", "") != "improve example" {
		t.Fatal("assert failed: boardDisplay(v9, \"reason\", \"\") != \"improve example\"")
	}
}
