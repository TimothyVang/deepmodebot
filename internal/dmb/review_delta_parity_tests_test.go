package dmb

import (
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func rvFixtureFiles(h *Host, root string, previous, current jsonx.Value, findings []jsonx.Value) ([]string, error) {
	if err := wfDriftWrite(h, nativeJoin(root, "previous.json"), previous.Encode()); err != nil {
		return nil, err
	}
	if err := wfDriftWrite(h, nativeJoin(root, "current.json"), current.Encode()); err != nil {
		return nil, err
	}
	if err := wfDriftWrite(h, nativeJoin(root, "findings.json"), tourRows(findings).Encode()); err != nil {
		return nil, err
	}
	return []string{"--previous", "previous.json", "--binding", "current.json", "--findings", "findings.json"}, nil
}

func rvFixtureRound(before, after jsonx.Value, open, resolved []jsonx.Value) jsonx.Value {
	previous := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "binding", B: before}, rt.Tuple2[string, jsonx.Value]{A: "open_blockers", B: tourRows(open)}, rt.Tuple2[string, jsonx.Value]{A: "round", B: cockpitNum(1)}})
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "previous", B: previous}, rt.Tuple2[string, jsonx.Value]{A: "binding", B: after}, rt.Tuple2[string, jsonx.Value]{A: "findings", B: tourRows([]jsonx.Value{})}, rt.Tuple2[string, jsonx.Value]{A: "scope", B: modelList([]string{"consumer.py", "value.json"})}, rt.Tuple2[string, jsonx.Value]{A: "resolutions", B: tourRows(resolved)}})
}

func Test_ReviewDeltaParityTests_ReviewEvidenceUsesCommittedAttributesEvenWhenStagedAttributesDiffer(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	root, err := rvFixtureRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		f2pCleanup(h, root)
	}()
	pair, err := rvFixturePair(h, root)
	if err != nil {
		t.Fatal(err)
	}
	attrs := nativeJoin(pair.Repo, ".gitattributes")
	if err := wfDriftWrite(h, attrs, "*.json -diff\n"); err != nil {
		t.Fatal(err)
	}
	v, err := rvFixtureCommit(h, pair.Repo)
	if err != nil {
		t.Fatal(err)
	}
	pair.Head = v
	raw, err := rvGitBounded(h, pair.Repo, []string{"--attr-source=HEAD", "diff", "--binary", "--full-index", "--no-indent-heuristic", pair.Base, pair.Head, "--"}, 1000000, 30)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rt.Lossy(raw), "GIT binary patch") {
		t.Fatal("assert failed: !strings.Contains(rt.Lossy(raw), \"GIT binary patch\")")
	}
	if err := wfDriftWrite(h, attrs, "*.json diff\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := rvFixtureGit(h, pair.Repo, []string{"add", ".gitattributes"}); err != nil {
		t.Fatal(err)
	}
	v2, err := rvFixtureBind(h, pair, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v2, "patch_sha256", "") != hex.EncodeToString(rt.SHA256(raw)) {
		t.Fatal("assert failed: boardDisplay(v2, \"patch_sha256\", \"\") != hex.EncodeToString(rt.SHA256(raw))")
	}
}

func Test_ReviewDeltaParityTests_ReviewEvidenceCarriesOnlyDiagnosticsAcrossUnrelatedCommitsIncludingFileInput(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	root, err := rvFixtureRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		f2pCleanup(h, root)
	}()
	pair, err := rvFixturePair(h, root)
	if err != nil {
		t.Fatal(err)
	}
	files := "{\"value.json\":[]}"
	previous, err := rvFixtureBind(h, pair, files, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := wfDriftWrite(h, nativeJoin(pair.Repo, "unrelated.txt"), "unrelated"); err != nil {
		t.Fatal(err)
	}
	pair.Base = pair.Head
	v, err := rvFixtureCommit(h, pair.Repo)
	if err != nil {
		t.Fatal(err)
	}
	pair.Head = v
	current, err := rvFixtureBind(h, pair, files, false)
	if err != nil {
		t.Fatal(err)
	}
	item := tourPut(tourPut(pair.Finding, "votes", modelList([]string{"approved"})), "approval", jsonx.Bool(true))
	result, err := rvIncrementalReview(previous, current, []jsonx.Value{item})
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(result, "mode", "") != "delta" {
		t.Fatal("assert failed: boardDisplay(result, \"mode\", \"\") != \"delta\"")
	}
	v2, ok := result.Get("review_paths")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v2.Encode() != "[\"unrelated.txt\"]" {
		t.Fatal("assert failed: v2.Encode() != \"[\\\"unrelated.txt\\\"]\"")
	}
	var carried jsonx.Value = rulesRows(result, "carry_forward")[0]
	v3, ok2 := carried.Get("finding")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !evalJSONEqual(v3, pair.Finding) {
		t.Fatal("assert failed: !evalJSONEqual(v3, pair.Finding)")
	}
	v4, ok3 := result.Get("carry_approval")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v4.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v4.AsBool(), new(false))")
	}
	v5, ok4 := result.Get("carry_votes")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v5.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v5.AsBool(), new(false))")
	}
	v6, ok5 := carried.Get("approval")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v6.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v6.AsBool(), new(false))")
	}
	args, err := rvFixtureFiles(h, root, previous, current, []jsonx.Value{item})
	if err != nil {
		t.Fatal(err)
	}
	code, out, err := rvOutput(h, root, "review-incremental", args)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := jsonx.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if !(code == 0 && evalJSONEqual(saved, result)) {
		t.Fatal("assert failed: !(code == 0 && evalJSONEqual(saved, result))")
	}
	if boardDisplay(rulesRows(saved, "carry_forward")[0], "target_head", "") != pair.Head {
		t.Fatal("assert failed: boardDisplay(rulesRows(saved, \"carry_forward\")[0], \"target_head\", \"\") != pair.Head")
	}
}

func Test_ReviewDeltaParityTests_ReviewEvidenceRequiresAnotherReviewForModeChangesOrChangedOrUnknownDependencies(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	root, err := rvFixtureRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		f2pCleanup(h, root)
	}()
	pair, err := rvFixturePair(h, root)
	if err != nil {
		t.Fatal(err)
	}
	files := `{"value.json":["consumer.py"]}`
	previous, err := rvFixtureBind(h, pair, files, false)
	if err != nil {
		t.Fatal(err)
	}
	unknown, err := rvFixtureBind(h, pair, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := wfDriftWrite(h, nativeJoin(pair.Repo, "consumer.py"), "def allowed(value):\n    return False\n"); err != nil {
		t.Fatal(err)
	}
	pair.Base = pair.Head
	v, err := rvFixtureCommit(h, pair.Repo)
	if err != nil {
		t.Fatal(err)
	}
	pair.Head = v
	current, err := rvFixtureBind(h, pair, files, false)
	if err != nil {
		t.Fatal(err)
	}
	delta, err := rvIncrementalReview(previous, current, []jsonx.Value{pair.Finding})
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(delta, "mode", "") != "delta" {
		t.Fatal("assert failed: boardDisplay(delta, \"mode\", \"\") != \"delta\"")
	}
	v2, ok := delta.Get("carry_forward")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !(v2.Encode() == "[]" && slices.Contains(cockpitStrings(delta, "review_paths"), "value.json")) {
		t.Fatal("assert failed: !(v2.Encode() == \"[]\" && slices.Contains(cockpitStrings(delta, \"review_paths\"), \"value.json\"))")
	}
	v3, err := rvFixtureBind(h, pair, "", false)
	if err != nil {
		t.Fatal(err)
	}
	incomplete, err := rvIncrementalReview(unknown, v3, []jsonx.Value{pair.Finding})
	if err != nil {
		t.Fatal(err)
	}
	v4, ok2 := incomplete.Get("carry_forward")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v4.Encode() != "[]" {
		t.Fatal("assert failed: v4.Encode() != \"[]\"")
	}
	declared := "{\"value.json\":[]}"
	baseline, err := rvFixtureBind(h, pair, declared, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rvFixtureGit(h, pair.Repo, []string{"update-index", "--chmod=+x", "value.json"}); err != nil {
		t.Fatal(err)
	}
	if _, err := rvFixtureGit(h, pair.Repo, []string{"commit", "-qm", "executable mode"}); err != nil {
		t.Fatal(err)
	}
	pair.Base = pair.Head
	v5, err := rvFixtureGit(h, pair.Repo, []string{"rev-parse", "HEAD"})
	if err != nil {
		t.Fatal(err)
	}
	pair.Head = v5
	mode, err := rvFixtureBind(h, pair, declared, false)
	if err != nil {
		t.Fatal(err)
	}
	v6, ok3 := mode.Get("changed_paths")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v6.Encode() != "[\"value.json\"]" {
		t.Fatal("assert failed: v6.Encode() != \"[\\\"value.json\\\"]\"")
	}
	changed, err := rvIncrementalReview(baseline, mode, []jsonx.Value{pair.Finding})
	if err != nil {
		t.Fatal(err)
	}
	v7, ok4 := changed.Get("carry_forward")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if v7.Encode() != "[]" {
		t.Fatal("assert failed: v7.Encode() != \"[]\"")
	}
	v8, ok5 := changed.Get("review_paths")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if v8.Encode() != "[\"value.json\"]" {
		t.Fatal("assert failed: v8.Encode() != \"[\\\"value.json\\\"]\"")
	}
}

func Test_ReviewDeltaParityTests_ReviewEvidenceConvergenceChecksScopeStaleBindingsRoundLimitsAndExclusiveOutput(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	root, err := rvFixtureRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		f2pCleanup(h, root)
	}()
	pair, err := rvFixturePair(h, root)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := rvFixtureBind(h, pair, "", false)
	if err != nil {
		t.Fatal(err)
	}
	clean := rvFixtureRound(binding, binding, []jsonx.Value{}, []jsonx.Value{})
	h.Stdio.Feed(clean.Encode())
	code, out, _ := rvCommand(h, root, "review-rereview", []string{"--stdin"})
	if code != 0 {
		t.Fatal("assert failed: code != 0")
	}
	v, err := jsonx.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if !mcpBool(v, "converged") {
		t.Fatal("assert failed: !mcpBool(v, \"converged\")")
	}
	stale := tourPut(binding, "dependencies", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "runtime", B: cockpitStr("different")}}))
	v2, err := rvConvergence(tourPut(clean, "binding", stale))
	if err != nil {
		t.Fatal(err)
	}
	if mcpBool(v2, "converged") {
		t.Fatal("assert failed: mcpBool(v2, \"converged\")")
	}
	open := tourRows([]jsonx.Value{pair.Finding})
	v3, err := rvConvergence(tourPut(clean, "findings", open))
	if err != nil {
		t.Fatal(err)
	}
	if mcpBool(v3, "converged") {
		t.Fatal("assert failed: mcpBool(v3, \"converged\")")
	}
	packet := rvFixtureRound(binding, binding, []jsonx.Value{pair.Finding}, []jsonx.Value{})
	creep, err := rvConvergence(tourPut(packet, "scope", modelList([]string{"other.json"})))
	if err != nil {
		t.Fatal(err)
	}
	v4, ok := creep.Get("open_blockers")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !(evalJSONEqual(v4, open) && boardDisplay(creep, "status", "") == "scope_creep") {
		t.Fatal("assert failed: !(evalJSONEqual(v4, open) && boardDisplay(creep, \"status\", \"\") == \"scope_creep\")")
	}
	exhausted, err := rvConvergence(tourPut(packet, "max_rounds", cockpitNum(1)))
	if err != nil {
		t.Fatal(err)
	}
	if !(!mcpBool(exhausted, "converged") && boardDisplay(exhausted, "status", "") == "exhausted") {
		t.Fatal("assert failed: !(!mcpBool(exhausted, \"converged\") && boardDisplay(exhausted, \"status\", \"\") == \"exhausted\")")
	}
	v5, ok2 := packet.Get("previous")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	args, err := rvFixtureFiles(h, root, v5, binding, []jsonx.Value{})
	if err != nil {
		t.Fatal(err)
	}
	for _, opt := range []string{"--scope", "consumer.py", "--scope", "value.json", "--out", ".scratch/review.json"} {
		args = append(args, opt)
	}
	rc, text, _ := rvCommand(h, root, "review-rereview", args)
	path := nativeJoin(root, ".scratch/review.json")
	saved, err := rvLoad(h, path)
	if err != nil {
		t.Fatal(err)
	}
	if rc != 1 {
		t.Fatal("assert failed: rc != 1")
	}
	v6, err := jsonx.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(saved, v6) {
		t.Fatal("assert failed: !evalJSONEqual(saved, v6)")
	}
	v7, ok3 := saved.Get("open_blockers")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !evalJSONEqual(v7, open) {
		t.Fatal("assert failed: !evalJSONEqual(v7, open)")
	}
	again, _, _ := rvCommand(h, root, "review-rereview", args)
	if again != 2 {
		t.Fatal("assert failed: again != 2")
	}
	v8, err := rvLoad(h, path)
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(saved, v8) {
		t.Fatal("assert failed: !evalJSONEqual(saved, v8)")
	}
}
