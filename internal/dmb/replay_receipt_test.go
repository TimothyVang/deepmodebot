package dmb

import (
	"encoding/hex"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ReplayReceipt_ReplayCanonicalDigestUsesCompactSortedASCIIJSONIncludingSurrogatePairs(t *testing.T) {
	data, err := replayParse(`{"b":1e-7,"a":["é🙂","a: b"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if replayDigest(data) != hex.EncodeToString(rt.SHA256([]byte(`{"a":["\u00e9\ud83d\ude42","a: b"],"b":1e-07}`))) {
		t.Fatal("assert failed: replayDigest(data) != hex.EncodeToString(rt.SHA256([]byte(`{\"a\":[\"\\u00e9\\ud83d\\ude42\",\"a: b\"],\"b\":1e-07}`)))")
	}
}

func Test_ReplayReceipt_ReplayReceiptsAreCreateOnlyAndModifiedFieldsInvalidateTheSeal(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	record, err := replayParse(`{"schema":1,"stdout":"example","task":"task"}`)
	if err != nil {
		t.Fatal(err)
	}
	path := "/repo/receipt.json"
	if err := replayWriteReceipt(h, path, record); err != nil {
		t.Fatal(err)
	}
	saved, err := replayReadReceipt(h, path)
	if err != nil {
		t.Fatal(err)
	}
	v, err := replayText(saved, "output")
	if err != nil {
		t.Fatal(err)
	}
	if v != replayHashOutput("example") {
		t.Fatal("assert failed: v != replayHashOutput(\"example\")")
	}
	v2, v3 := saved.Get("seal")
	if rt.TryOK(v2, v3, rt.NotFound{}).Err == nil {
		t.Fatal("assert failed: rt.TryOK(v2, v3, rt.NotFound{}).Err == nil")
	}
	if rt.TryUnit(replayWriteReceipt(h, path, record)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(replayWriteReceipt(h, path, record)).Err == nil")
	}
	v4, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := rt.Replace(v4, "example", "other")
	if err := h.Fs.WriteText(path, changed); err != nil {
		t.Fatal(err)
	}
	if rt.Try(replayReadReceipt(h, path)).Err == nil {
		t.Fatal("assert failed: rt.Try(replayReadReceipt(h, path)).Err == nil")
	}
	if rt.Try(replayRelative(h, "/repo", "../other")).Err == nil {
		t.Fatal("assert failed: rt.Try(replayRelative(h, \"/repo\", \"../other\")).Err == nil")
	}
}

func Test_ReplayReceipt_SavedReplayVerdictSortsNamesOnlyForLegacyRuns(t *testing.T) {
	row, err := replayParse(`{"hidden":{"passing":["z","a"],"failed":[],"approved":true}}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := replaySavedVerdict(row, false)
	if err != nil {
		t.Fatal(err)
	}
	if orderedJSON(v) != `{"exit":null,"failed":[],"passed":null,"passing":["a","z"],"total":null}` {
		t.Fatal("assert failed: orderedJSON(v) != `{\"exit\":null,\"failed\":[],\"passed\":null,\"passing\":[\"a\",\"z\"],\"total\":null}`")
	}
	v2, err := replaySavedVerdict(row, true)
	if err != nil {
		t.Fatal(err)
	}
	v3, ok := row.Get("hidden")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2, v3) {
		t.Fatal("assert failed: !rt.Equal(v2, v3)")
	}
}
