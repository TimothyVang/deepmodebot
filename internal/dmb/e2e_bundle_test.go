package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_E2eBundle_E2EBundlePinsItsScenarioPreservesAPriorSealAndDistinguishesAFailedCapture(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/evidence"); err != nil {
		t.Fatal(err)
	}
	scenario := `{"schema_version":1,"intent":"Review","allowed_origins":["https://example.org"],"steps":[{"id":"step","action":{"type":"open","url":"https://example.org/"},"expected":{"url":"https://example.org/"}}]}`
	if err := h.Fs.WriteText("/evidence/scenario.json", scenario); err != nil {
		t.Fatal(err)
	}
	desc, err := e2eDescriptor(h, "/evidence", "scenario.json")
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"schema_version":1,"intent":"Review","state":"failed","limitations":[],"scenario":DESCRIPTOR,"capture_tool":{"browser_version":"1","sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"steps":[],"frames":[],"sampling":{"method":"uniform","coverage":"incomplete","max_frames":1,"duration_ms":0,"interval_ms":50}}`
	manifest, err := jsonx.Parse(rt.Replace(raw, "DESCRIPTOR", desc.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	digest, err := e2eSeal(h, "/evidence", manifest)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(e2eSeal(h, "/evidence", jsonx.Value{})).Err == nil {
		t.Fatal("assert failed: rt.Try(e2eSeal(h, \"/evidence\", jsonx.Value{})).Err == nil")
	}
	loaded, seal, err := e2eLoad(h, "/evidence", false)
	if err != nil {
		t.Fatal(err)
	}
	if !(seal == digest && sameJSON(loaded, manifest)) {
		t.Fatal("assert failed: !(seal == digest && sameJSON(loaded, manifest))")
	}
	result := rt.Try2(e2eLoad(h, "/evidence", true))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(DbError)
	if !(ok && failure.Message == "capture did not pass: failed") {
		t.Fatal("assert failed: !(ok && failure.Message == \"capture did not pass: failed\")")
	}
	if err := h.Fs.WriteText("/evidence/scenario.json", "{}"); err != nil {
		t.Fatal(err)
	}
	result2 := rt.Try2(e2eLoad(h, "/evidence", false))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(DbError)
	if !(ok2 && failure2.Message == "artifact hash mismatch: scenario.json") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"artifact hash mismatch: scenario.json\")")
	}
}

func Test_E2eBundle_E2EArtifactPathsRejectReservedNamesAndTraversal(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	for _, path := range []string{"../file", "a//file", "C:/x", "dir\\file", "a/./b", "file.", "a%2fb", "aux.txt", "a/COM1.png", "/file"} {
		if rt.Try(e2ePath(h, "/bundle", path)).Err == nil {
			t.Fatal("assert failed: rt.Try(e2ePath(h, \"/bundle\", path)).Err == nil")
		}
	}
	if e2eHex64("ABC") {
		t.Fatal("assert failed: e2eHex64(\"ABC\")")
	}
	if !e2ePng([]byte{137, 80, 78, 71, 13, 10, 26, 10}) {
		t.Fatal("assert failed: !e2ePng([]byte{137, 80, 78, 71, 13, 10, 26, 10})")
	}
	if e2ePng([]byte{137, 80, 78, 71}) {
		t.Fatal("assert failed: e2ePng([]byte{137, 80, 78, 71})")
	}
}

func Test_E2eBundle_E2EUniformSamplingRequiresTheExactIntervalScheduleAndVideo(t *testing.T) {
	sampling, err := jsonx.Parse(`{"method":"uniform","coverage":"complete","max_frames":3,"duration_ms":25,"interval_ms":10}`)
	if err != nil {
		t.Fatal(err)
	}
	params, err := e2eSampling(sampling)
	if err != nil {
		t.Fatal(err)
	}
	v, err := e2eSchedule([]int64{0, 10, 20}, params, true)
	if err != nil {
		t.Fatal(err)
	}
	if !v {
		t.Fatal("assert failed: !v")
	}
	result := rt.Try(e2eSchedule([]int64{0, 10, 10}, params, true))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(DbError)
	if !(ok && failure.Message == "duplicate or excessive frames") {
		t.Fatal("assert failed: !(ok && failure.Message == \"duplicate or excessive frames\")")
	}
	result2 := rt.Try(e2eSchedule([]int64{0, 10, 22}, params, true))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(DbError)
	if !(ok2 && failure2.Message == "incomplete timeline sampling") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"incomplete timeline sampling\")")
	}
	if rt.Try(e2eSchedule([]int64{0, 10, 20}, params, false)).Err == nil {
		t.Fatal("assert failed: rt.Try(e2eSchedule([]int64{0, 10, 20}, params, false)).Err == nil")
	}
}

func Test_E2eBundle_E2EPassedObservationsRequireActualResultsFromTheRecordedTargetAndAllowedOrigin(t *testing.T) {
	expected, err := jsonx.Parse(`{"url":"https://example.org/"}`)
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"target_id":"tab-1","url":"https://example.org/","assertions":[{"expected":{"equals":"https://example.org/","kind":"url"},"passed":true,"actual":"https://example.org/"}]}`
	obs, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := e2eObservations(obs, expected, "tab-1", []string{"https://example.org"}); err != nil {
		t.Fatal(err)
	}
	result := rt.TryUnit(e2eObservations(obs, expected, "tab-2", []string{"https://example.org"}))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(DbError)
	if !(ok && failure.Message == "step differs from recorded tab") {
		t.Fatal("assert failed: !(ok && failure.Message == \"step differs from recorded tab\")")
	}
	result2 := rt.TryUnit(e2eObservations(obs, expected, "tab-1", []string{"https://example.net"}))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(DbError)
	if !(ok2 && failure2.Message == "passed step has errors or disallowed URL") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"passed step has errors or disallowed URL\")")
	}
	stale, err := jsonx.Parse(rt.Replace(raw, `"actual":"https://example.org/"`, `"actual":"old"`))
	if err != nil {
		t.Fatal(err)
	}
	result3 := rt.TryUnit(e2eObservations(stale, expected, "tab-1", []string{"https://example.org"}))
	if result3.Err == nil {
		t.Fatal("assert failed: result3.Err == nil")
	}
	failure3, ok3 := result3.Err.(DbError)
	if !(ok3 && failure3.Message == "passed step contains a failed assertion") {
		t.Fatal("assert failed: !(ok3 && failure3.Message == \"passed step contains a failed assertion\")")
	}
}
