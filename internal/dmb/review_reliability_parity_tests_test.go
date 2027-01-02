package dmb

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func rvFixturePacket(run jsonx.Value, expected []string, digest string) (jsonx.Value, error) {
	entry := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr("case")}, rt.Tuple2[string, jsonx.Value]{A: "kind", B: cockpitStr("bug")}, rt.Tuple2[string, jsonx.Value]{A: "expected_bugs", B: modelList(expected)}})
	corpus := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "cases", B: tourRows([]jsonx.Value{entry})}})
	record := tourPut(tourPut(run, "model_observed", tourRows([]jsonx.Value{})), "corpus_sha256", cockpitStr(reviewScoreDigest(corpus)))
	sheet, err := rvWorksheet(record, corpus, digest)
	if err != nil {
		return jsonx.Value{}, err
	}
	rows := rulesRows(rulesRows(sheet, "cases")[0], "findings")
	for i := range len(rows) {
		var choice string
		if i < 2 {
			choice = "true_positive"
		} else {
			choice = "false_positive"
		}
		item := tourPut(rows[i], "adjudication", cockpitStr(choice))
		if i < 2 {
			item = tourPut(item, "maps_to", cockpitStr("bug"))
		}
		rows[i] = tourPut(item, "rationale", cockpitStr("Observed transition"))
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "run", B: record}, rt.Tuple2[string, jsonx.Value]{A: "adjudication", B: rvScoringFindings(sheet, rows)}, rt.Tuple2[string, jsonx.Value]{A: "corpus", B: corpus}, rt.Tuple2[string, jsonx.Value]{A: "run_digest", B: cockpitStr(digest)}, rt.Tuple2[string, jsonx.Value]{A: "reproductions", B: tourRows([]jsonx.Value{})}}), nil
}

func Test_ReviewReliabilityParityTests_ReviewEvidenceReliabilityCountsDuplicateMappingsAndMissesWithNoReceipts(t *testing.T) {
	run, err := jsonx.Parse(`{"results":[{"case_id":"case","status":"valid","findings":[
        {"id":"F1","file":"value.json","severity":"P1","claim":"unsafe"},
        {"id":"F2","file":"value.json","severity":"P1","claim":"unsafe"},
        {"id":"F3","file":"value.json","severity":"P1","claim":"not a bug"}]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := rvFixturePacket(run, []string{"bug", "missed"}, "digest")
	if err != nil {
		t.Fatal(err)
	}
	metrics, err := rvReliabilityPacket(v)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := isumCount(metrics, "false_positives")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 2 {
		t.Fatal("assert failed: v2 != 2")
	}
	v3, err := isumCount(metrics, "missed_expected_bugs")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 1 {
		t.Fatal("assert failed: v3 != 1")
	}
	v4, err := isumCount(metrics, "verified_positive_findings")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 1 {
		t.Fatal("assert failed: v4 != 1")
	}
	v5, err := isumNumber(metrics, "reproducibility")
	if err != nil {
		t.Fatal(err)
	}
	if v5 != 0.0 {
		t.Fatal("assert failed: v5 != 0.0")
	}
}

func Test_ReviewReliabilityParityTests_ReviewEvidenceReliabilityReadsRawRunBytesAndRejectsATrailingNewlineAfterAdjudication(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Stdio = sys.CaptureStdio()
	h.Process = sys.TestProcess()
	h.Clock = sys.FixedClock()
	h.Env = sys.NewEnv()
	h.Random = sys.FixedRandom()
	root := "/repo"
	if err := h.Fs.MakeDirAll("/repo/.scratch"); err != nil {
		t.Fatal(err)
	}
	run, err := jsonx.Parse(`{"corpus_path":"corpus.json","results":[{"case_id":"case","status":"valid","findings":[]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	packet, err := rvFixturePacket(run, []string{"bug"}, "pending")
	if err != nil {
		t.Fatal(err)
	}
	v, ok := packet.Get("run")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	raw := prettyJSON(orderedJSON(v))
	hash := hex.EncodeToString(rt.SHA256([]byte(raw)))
	v2, ok2 := packet.Get("adjudication")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	sheet := tourPut(v2, "run_sha256", cockpitStr(hash))
	if err := wfDriftWrite(h, "/repo/run.json", raw); err != nil {
		t.Fatal(err)
	}
	v3, ok3 := packet.Get("corpus")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if err := wfDriftWrite(h, "/repo/corpus.json", v3.Encode()); err != nil {
		t.Fatal(err)
	}
	if err := wfDriftWrite(h, "/repo/adj.json", sheet.Encode()); err != nil {
		t.Fatal(err)
	}
	code, text, _ := rvCommand(h, root, "review-reliability", []string{"run.json", "adj.json", "--out", ".scratch/metrics.json"})
	report, err := jsonx.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	if code != 0 {
		t.Fatal("assert failed: code != 0")
	}
	v4, err := rvLoad(h, "/repo/.scratch/metrics.json")
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(v4, report) {
		t.Fatal("assert failed: !evalJSONEqual(v4, report)")
	}
	v5, err := isumCount(report, "missed_expected_bugs")
	if err != nil {
		t.Fatal(err)
	}
	if v5 != 1 {
		t.Fatal("assert failed: v5 != 1")
	}
	v6, ok4 := report.Get("reproduction_coverage")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if !v6.IsNull() {
		t.Fatal("assert failed: !v6.IsNull()")
	}
	if err := wfDriftWrite(h, "/repo/run.json", raw+"\n"); err != nil {
		t.Fatal(err)
	}
	stale, _, errValue := rvCommand(h, root, "review-reliability", []string{"run.json", "adj.json"})
	if !(stale == 2 && strings.Contains(errValue, "exact run")) {
		t.Fatal("assert failed: !(stale == 2 && strings.Contains(errValue, \"exact run\"))")
	}
}
