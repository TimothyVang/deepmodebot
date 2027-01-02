package dmb

import (
	"encoding/hex"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ReplayReceiptBinding_ReplayPatchCapturesAdditionsChangesAndDeletionsAndOmitsUnchangedFiles(t *testing.T) {
	var files rt.Map[string, string]
	files.Insert("project/keep", "a")
	files.Insert("project/edit", "b")
	files.Insert("project/remove", "c")
	files.Insert("hidden/check.mjs", "d")
	var candidate rt.Map[string, string]
	candidate.Insert("keep", "a")
	candidate.Insert("edit", "e")
	candidate.Insert("add", "f")
	if orderedJSON(replayPatch(replaySubtree(files, "project/"), candidate)) != `{"add":[null,"f"],"edit":["b","e"],"remove":["c",null]}` {
		t.Fatal("assert failed: orderedJSON(replayPatch(replaySubtree(files, \"project/\"), candidate)) != `{\"add\":[null,\"f\"],\"edit\":[\"b\",\"e\"],\"remove\":[\"c\",null]}`")
	}
	hidden := replaySubtree(files, "hidden/")
	if !replayMatchesHidden(files, hidden) {
		t.Fatal("assert failed: !replayMatchesHidden(files, hidden)")
	}
	hidden.Insert("check.mjs", "other")
	if replayMatchesHidden(files, hidden) {
		t.Fatal("assert failed: replayMatchesHidden(files, hidden)")
	}
}

func Test_ReplayReceiptBinding_ReplayRejectsSavedApprovalsWithoutTheOriginalOracle(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	row, err := replayParse(`{"hidden":{"approved":false}}`)
	if err != nil {
		t.Fatal(err)
	}
	var hidden rt.Map[string, string]
	if rt.Try(replayOracleCheck(h, jsonx.Value{}, row, "/task/hidden", hidden)).Err == nil {
		t.Fatal("assert failed: rt.Try(replayOracleCheck(h, jsonx.Value{}, row, \"/task/hidden\", hidden)).Err == nil")
	}
	v, err := replayOracleCheck(h, jsonx.Value{}, jsonx.Value{}, "/task/hidden", hidden)
	if err != nil {
		t.Fatal(err)
	}
	if !v.IsNull() {
		t.Fatal("assert failed: !v.IsNull()")
	}
}

func Test_ReplayReceiptBinding_ReplayChecksNormalizedFrozenSourcesAgainstRawSnapshotHashes(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/hidden"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/hidden/check.mjs", "check\r\n"); err != nil {
		t.Fatal(err)
	}
	var hidden rt.Map[string, string]
	hidden.Insert("check.mjs", hex.EncodeToString(rt.SHA256([]byte("check\r\n"))))
	oracle, err := replayParse(`{"checks":{"check.mjs":"check\n"},"specs":{"z":"","a":""}}`)
	if err != nil {
		t.Fatal(err)
	}
	fields := decisionFields(oracle)
	v, err := outcomeDigest(oracle)
	if err != nil {
		t.Fatal(err)
	}
	fields.Insert("digest", cockpitStr(v))
	frozen := rulesObj(fields)
	baseline, err := replayOracleCheck(h, frozen, jsonx.Value{}, "/hidden", hidden)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(baseline, cockpitStr(replayDigest(outcomeModelList([]string{"a", "z"})))) {
		t.Fatal("assert failed: !rt.Equal(baseline, cockpitStr(replayDigest(outcomeModelList([]string{\"a\", \"z\"}))))")
	}
	if err := h.Fs.WriteText("/hidden/check.mjs", "check\n"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(replayOracleCheck(h, frozen, jsonx.Value{}, "/hidden", hidden)).Err == nil {
		t.Fatal("assert failed: rt.Try(replayOracleCheck(h, frozen, jsonx.Value{}, \"/hidden\", hidden)).Err == nil")
	}
}
