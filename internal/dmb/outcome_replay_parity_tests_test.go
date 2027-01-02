package dmb

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_OutcomeReplayParityTests_LegacyReplayReceiptsRetainFloatFormattingUnicodeCRLFAndCreateOnlyBehavior(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	expected := hex.EncodeToString(rt.SHA256([]byte(`"caf\u00e9 \ud83d\ude00\r\n"`)))
	canonical := `{"output":"`
	canonical += expected
	canonical += `","schema":1,"stdout":"caf\u00e9 \ud83d\ude00\r\n","verdict":{"elapsed":1e-07,"samples":[1e+20,-0.0,{"elapsed":1e-08}]}}`
	seal := hex.EncodeToString(rt.SHA256([]byte(canonical)))
	legacy := "{\n  \"seal\": \"" + seal + "\",\n  "
	legacy += canonical[1:]
	path := "/repo/receipt.json"
	if err := h.Fs.WriteText(path, legacy); err != nil {
		t.Fatal(err)
	}
	record, err := replayParse(canonical)
	if err != nil {
		t.Fatal(err)
	}
	v, err := replayReadReceipt(h, path)
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(v, record) {
		t.Fatal("assert failed: !evalJSONEqual(v, record)")
	}
	result := rt.TryUnit(replayWriteReceipt(h, path, record))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	errValue := result.Err.(UsageError)
	if !strings.Contains(errValue.Message, "exist") {
		t.Fatal("assert failed: !strings.Contains(errValue.Message, \"exist\")")
	}
	v2, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != legacy {
		t.Fatal("assert failed: v2 != legacy")
	}
	fresh := "/repo/native.json"
	if err := replayWriteReceipt(h, fresh, record); err != nil {
		t.Fatal(err)
	}
	v3, err := replayReadReceipt(h, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(v3, record) {
		t.Fatal("assert failed: !evalJSONEqual(v3, record)")
	}
	v4, err := h.Fs.ReadText(fresh)
	if err != nil {
		t.Fatal(err)
	}
	v5, err := replayParse(v4)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v5, "seal", "") != seal {
		t.Fatal("assert failed: boardDisplay(v5, \"seal\", \"\") != seal")
	}
}

func Test_OutcomeReplayParityTests_ReplayOutputDigestRemovesElapsedTimeOnlyOnLegacyMatchingLines(t *testing.T) {
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "", B: "\"\""}, rt.Tuple2[string, string]{A: "TAP version 13\n# duration_ms 5.2\n", B: `"TAP version 13\n# duration_ms <elapsed>"`}, rt.Tuple2[string, string]{A: "ok 1 - café 😀\r\n  duration_ms: 10.2\r\n# other 42\r\n", B: `"ok 1 - caf\u00e9 \ud83d\ude00\r\n  duration_ms: <elapsed>\n# other 42\r\n"`}, rt.Tuple2[string, string]{A: "\x1c# duration_ms\x1f3.5\n\n  duration_ms: 8.9\n", B: `"\u001c# duration_ms <elapsed>\n  duration_ms: <elapsed>"`}, rt.Tuple2[string, string]{A: "# duration_ms 1a\n# unrelated duration_ms 2\n", B: `"# duration_ms 1a\n# unrelated duration_ms 2\n"`}} {
		if replayHashOutput(item.A) != hex.EncodeToString(rt.SHA256([]byte(item.B))) {
			t.Fatal("assert failed: replayHashOutput(item.A) != hex.EncodeToString(rt.SHA256([]byte(item.B)))")
		}
	}
}

func Test_OutcomeReplayParityTests_ReplaySnapshotsPreserveOriginalOracleBytesRejectLinksAndRequireAPinnedImage(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Random = sys.FixedRandom()
	h.Process = sys.TestProcess()
	h.Clock = sys.FixedClock()
	root := "/repo"
	target := ".scratch/tmp/replay-copy/candidate"
	if err := h.Fs.MakeDirAll("/repo/.scratch/tmp/replay-copy"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/oracle/real"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/oracle/café-😀.mjs", "original"); err != nil {
		t.Fatal(err)
	}
	v, err := replayInventory(h, root, []string{"oracle", "oracle"})
	if err != nil {
		t.Fatal(err)
	}
	hashes, err := impactSummaryArray(v, "inventory")
	if err != nil {
		t.Fatal(err)
	}
	digest := replayDigest(hashes[0])
	if _, err := replayStage(h, root, []string{"oracle", target, "oracle", digest}); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/oracle/café-😀.mjs", "changed"); err != nil {
		t.Fatal(err)
	}
	v2, err := h.Fs.ReadText(nativeJoin(root, target+"/café-😀.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "original" {
		t.Fatal("assert failed: v2 != \"original\"")
	}
	if err := h.Fs.RemoveTree(nativeJoin(root, target)); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(replayStage(h, root, []string{"oracle", target, "oracle", digest}))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "replay source bytes differ from the binding") {
		t.Fatal("assert failed: !(ok && failure.Message == \"replay source bytes differ from the binding\")")
	}
	if err := h.Fs.Symlink("/repo/oracle/real", "/repo/oracle/link"); err != nil {
		t.Fatal(err)
	}
	result2 := rt.Try(replayInventory(h, root, []string{"oracle", "oracle"}))
	if result2.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	errValue := result2.Err.(UsageError)
	if !strings.Contains(errValue.Message, "nonregular replay input") {
		t.Fatal("assert failed: !strings.Contains(errValue.Message, \"nonregular replay input\")")
	}
	result3 := rt.Try(replayIsolated(h, root, []string{".", ".", "node:24-slim", "30"}))
	if result3.Err == nil {
		t.Fatal("assert failed: result3.Err == nil")
	}
	failure2, ok2 := result3.Err.(UsageError)
	if !(ok2 && failure2.Message == "a full local image ID and timeout between 1 and 600 are required") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"a full local image ID and timeout between 1 and 600 are required\")")
	}
}
