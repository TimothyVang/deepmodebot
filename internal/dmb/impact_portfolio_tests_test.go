package dmb

import (
	"encoding/hex"
	"math"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func portfolioTestCycle(batch, image string) ([]ImpactTrial, error) {
	v, err := campaignTrialFixture("org/one", batch, "", image)
	if err != nil {
		return nil, err
	}
	v2, err := campaignTrialFixture("org/two", batch, "", image)
	if err != nil {
		return nil, err
	}
	return []ImpactTrial{v, v2}, nil
}

func Test_ImpactPortfolioTests_PortfolioRankingPoolsIndependentCyclesButRejectsReusedTasksAndDifferentRuntimes(t *testing.T) {
	first, err := portfolioTestCycle("c1-", "")
	if err != nil {
		t.Fatal(err)
	}
	last, err := portfolioTestCycle("c2-", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{6, 11, 16} {
		campaignFixtureFail(&first[1], "baseline", i, i+1)
	}
	campaignFixtureFail(&last[0], "baseline", 6, 7)
	profile := portfolioProfile(first[0].Settings)
	history := CampaignResult{Selected: "baseline", Groups: [][]ImpactTrial{rt.Clone(last)}}
	v, err := portfolioRank(history, "review", profile)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v[0], "model", "") != "org/two" {
		t.Fatal("assert failed: boardDisplay(v[0], \"model\", \"\") != \"org/two\"")
	}
	if !portfolioSameModels(first, last) {
		t.Fatal("assert failed: !portfolioSameModels(first, last)")
	}
	if portfolioSameModels(first, []ImpactTrial{rt.Clone(last[0])}) {
		t.Fatal("assert failed: portfolioSameModels(first, []ImpactTrial{rt.Clone(last[0])})")
	}
	history.Groups = [][]ImpactTrial{rt.Clone(first), last}
	ranks, err := portfolioRank(history, "review", profile)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(ranks[0], "model", "") != "org/one" {
		t.Fatal("assert failed: boardDisplay(ranks[0], \"model\", \"\") != \"org/one\"")
	}
	v2, err := isumCount(ranks[0], "assigned")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 36 {
		t.Fatal("assert failed: v2 != 36")
	}
	v3, err := isumNumber(ranks[0], "pass_rate")
	if err != nil {
		t.Fatal(err)
	}
	if !(math.Abs(v3-33.0/36.0) < 1e-12) {
		t.Fatal("assert failed: !(math.Abs(v3 - 33.0 / 36.0) < 1e-12)")
	}
	history.Groups[1] = first
	result := rt.Try(portfolioRank(history, "review", profile))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "historical task reused across cycles or campaigns") {
		t.Fatal("assert failed: !(ok && failure.Message == \"historical task reused across cycles or campaigns\")")
	}
	v4, err := portfolioTestCycle("c2-", "incompatible")
	if err != nil {
		t.Fatal(err)
	}
	history.Groups[1] = v4
	result2 := rt.Try(portfolioRank(history, "review", profile))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "history requires the same runtime, caps and skill variants") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"history requires the same runtime, caps and skill variants\")")
	}
}

func Test_ImpactPortfolioTests_PortfolioConfidenceComesFromASingleFinalMarkerInTheLastNonblankResponse(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/run"); err != nil {
		t.Fatal(err)
	}
	cases := []rt.Tuple2[string, *float64]{rt.Tuple2[string, *float64]{A: "0.25", B: new(float64(0.25))}, rt.Tuple2[string, *float64]{A: "0.٢𝟝", B: new(float64(0.25))}, rt.Tuple2[string, *float64]{A: "1.00", B: new(float64(1.0))}, rt.Tuple2[string, *float64]{A: "1.٠", B: nil}, rt.Tuple2[string, *float64]{A: "1.1", B: nil}, rt.Tuple2[string, *float64]{A: "-0.1", B: nil}, rt.Tuple2[string, *float64]{A: "nan", B: nil}, rt.Tuple2[string, *float64]{A: "0.3\nDMB_CONFIDENCE=1", B: nil}, rt.Tuple2[string, *float64]{A: "0.4\nunrelated", B: nil}, rt.Tuple2[string, *float64]{A: "0.𑽙  ", B: new(float64(0.9))}, rt.Tuple2[string, *float64]{A: "0.٢x", B: nil}, rt.Tuple2[string, *float64]{A: "0.²", B: nil}, rt.Tuple2[string, *float64]{A: "0.5\x1f", B: new(float64(0.5))}}
	event := `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":TEXT}]}}`
	blank := rt.Replace(event, "TEXT", jsonx.Encode("\x1c\x1f"))
	for _, item := range cases {
		text := jsonx.Encode("Finished.\u2028DMB_CONFIDENCE=" + item.A)
		if err := h.Fs.WriteText("/repo/run/events.jsonl", rt.Replace(event, "TEXT", text)+"\n"+blank); err != nil {
			t.Fatal(err)
		}
		v, err := impactTrace(h, "/repo", []string{"run"})
		if err != nil {
			t.Fatal(err)
		}
		confidence, ok := v.At(5)
		if !ok {
			t.Fatal(rt.NotFound{})
		}
		if item.B != nil {
			if !rt.Equal(confidence.AsFloat(), new(*item.B)) {
				t.Fatal("assert failed: !rt.Equal(confidence.AsFloat(), new(*item.B))")
			}
		} else if !confidence.IsNull() {
			t.Fatal("assert failed: !confidence.IsNull()")
		}
	}
}

func Test_ImpactPortfolioTests_PortfolioCalibrationScoresFailuresAndLeavesUnobservedResultsUnscored(t *testing.T) {
	rows, err := jsonx.Parse(`[{"status":"failed","confidence":0.9},{"status":"passed","confidence":0.8},{"status":"blocked","confidence":1},{"status":"passed"}]`)
	if err != nil {
		t.Fatal(err)
	}
	result, err := impactCalibrationPacket(rows)
	if err != nil {
		t.Fatal(err)
	}
	v, err := isumCount(result, "assigned")
	if err != nil {
		t.Fatal(err)
	}
	if v != 4 {
		t.Fatal("assert failed: v != 4")
	}
	v2, err := isumCount(result, "covered")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 2 {
		t.Fatal("assert failed: v2 != 2")
	}
	v3, err := isumNumber(result, "brier")
	if err != nil {
		t.Fatal(err)
	}
	if !(math.Abs(v3-0.425) < 1e-12) {
		t.Fatal("assert failed: !(math.Abs(v3 - 0.425) < 1e-12)")
	}
	v4, err := isumNumber(result, "expected_calibration_error")
	if err != nil {
		t.Fatal(err)
	}
	if !(math.Abs(v4-0.55) < 1e-12) {
		t.Fatal("assert failed: !(math.Abs(v4 - 0.55) < 1e-12)")
	}
	v5, ok := rows.At(2)
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	v6, ok2 := rows.At(3)
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v7, err := impactCalibration([]jsonx.Value{v5, v6})
	if err != nil {
		t.Fatal(err)
	}
	v8, ok3 := v7.Get("brier")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !v8.IsNull() {
		t.Fatal("assert failed: !v8.IsNull()")
	}
	v9, ok4 := rows.At(0)
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	invalid := tourPut(v9, "confidence", jsonx.Bool(true))
	result2 := rt.Try(impactCalibration([]jsonx.Value{invalid}))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure, ok5 := result2.Err.(UsageError)
	if !(ok5 && failure.Message == "confidence must be a probability") {
		t.Fatal("assert failed: !(ok5 && failure.Message == \"confidence must be a probability\")")
	}
}

func Test_ImpactPortfolioTests_PortfolioCalibrationPreservesAdjacentDecimalsAndBatchErrorsIdentifyTheFirstInvalidCohort(t *testing.T) {
	rows, err := jsonx.Parse(`[{"status":"passed","confidence":0.09999999999999999},{"status":"failed","confidence":0.1},{"status":"blocked","confidence":"NaN"}]`)
	if err != nil {
		t.Fatal(err)
	}
	result, err := impactCalibrationPacket(rows)
	if err != nil {
		t.Fatal(err)
	}
	v, err := isumCount(result, "assigned")
	if err != nil {
		t.Fatal(err)
	}
	if v != 3 {
		t.Fatal("assert failed: v != 3")
	}
	v2, err := isumCount(result, "covered")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 2 {
		t.Fatal("assert failed: v2 != 2")
	}
	bins := rulesRows(result, "bins")
	if len(bins) != 2 {
		t.Fatal("assert failed: len(bins) != 2")
	}
	v3, err := isumNumber(bins[0], "lower")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 0.0 {
		t.Fatal("assert failed: v3 != 0.0")
	}
	v4, err := isumNumber(bins[1], "lower")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 0.1 {
		t.Fatal("assert failed: v4 != 0.1")
	}
	v5, err := isumNumber(result, "expected_calibration_error")
	if err != nil {
		t.Fatal(err)
	}
	if !(math.Abs(v5-0.5) < 1e-12) {
		t.Fatal("assert failed: !(math.Abs(v5 - 0.5) < 1e-12)")
	}
	v6, ok := rows.At(1)
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	repeated := rt.Filled[jsonx.Value](10, v6)
	one, err := impactCalibration(repeated)
	if err != nil {
		t.Fatal(err)
	}
	v7, err := isumNumber(rulesRows(one, "bins")[0], "predicted")
	if err != nil {
		t.Fatal(err)
	}
	if v7 != 0.1 {
		t.Fatal("assert failed: v7 != 0.1")
	}
	packet := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "cohorts", B: tourRows([]jsonx.Value{tourRows(repeated), tourRows([]jsonx.Value{})})}})
	empty, err := jsonx.Parse(`{"assigned":0,"bins":[],"brier":null,"covered":0,"expected_calibration_error":null}`)
	if err != nil {
		t.Fatal(err)
	}
	v8, err := impactCalibrationPacket(packet)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v8, tourRows([]jsonx.Value{one, empty})) {
		t.Fatal("assert failed: !rt.Equal(v8, tourRows([]jsonx.Value{one, empty}))")
	}
	bad, err := jsonx.Parse(`{"cohorts":[[],[{"status":"failed","confidence":2}],[{"confidence":0.4}]]}`)
	if err != nil {
		t.Fatal(err)
	}
	result2 := rt.Try(impactCalibrationPacket(bad))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure.Message == "cohort 2: confidence must be a probability") {
		t.Fatal("assert failed: !(ok2 && failure.Message == \"cohort 2: confidence must be a probability\")")
	}
	missing, err := jsonx.Parse(`{"cohorts":[[],[{"confidence":0.4}]]}`)
	if err != nil {
		t.Fatal(err)
	}
	result3 := rt.Try(impactCalibrationPacket(missing))
	if result3.Err == nil {
		t.Fatal("assert failed: result3.Err == nil")
	}
	failure2, ok3 := result3.Err.(UsageError)
	if !(ok3 && failure2.Message == "cohort 2: missing calibration status") {
		t.Fatal("assert failed: !(ok3 && failure2.Message == \"cohort 2: missing calibration status\")")
	}
}

func Test_ImpactPortfolioTests_PortfolioShadowNeverCreditsTheProposalOrMixesProductionAttempts(t *testing.T) {
	delivered, err := jsonx.Parse(`{"lane":"review","model":"org/one","ref":"one","profile":"same","arm":"baseline","confidence":0.8}`)
	if err != nil {
		t.Fatal(err)
	}
	proposal := tourPut(tourPut(delivered, "model", cockpitStr("org/two")), "confidence", dlReal(0.85))
	result, err := jsonx.Parse(`{"ok":true,"run_id":"x","model":"org/one","status":"success","gate_verdicts":[{"run_id":"x","ok":true,"attempt":1,"exit_code":0}]}`)
	if err != nil {
		t.Fatal(err)
	}
	packet := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "delivered", B: delivered}, rt.Tuple2[string, jsonx.Value]{A: "proposal", B: proposal}, rt.Tuple2[string, jsonx.Value]{A: "result", B: result}, rt.Tuple2[string, jsonx.Value]{A: "exit_code", B: cockpitNum(0)}})
	before := reviewScoreDigest(packet)
	report, err := impactShadow(packet)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(report, "production_status", "") != "passed" {
		t.Fatal("assert failed: boardDisplay(report, \"production_status\", \"\") != \"passed\"")
	}
	v, ok := report.Get("shadow_status")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !v.IsNull() {
		t.Fatal("assert failed: !v.IsNull()")
	}
	v2, ok2 := report.Get("shadow_executed")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v2.AsBool(), new(false))")
	}
	v3, ok3 := report.Get("same_decision")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v3.AsBool(), new(false))")
	}
	v4, err := isumNumber(report, "historical_probability_delta")
	if err != nil {
		t.Fatal(err)
	}
	if !(math.Abs(v4-0.05) < 1e-12) {
		t.Fatal("assert failed: !(math.Abs(v4 - 0.05) < 1e-12)")
	}
	if reviewScoreDigest(packet) != before {
		t.Fatal("assert failed: reviewScoreDigest(packet) != before")
	}
	failed := tourPut(rulesRows(result, "gate_verdicts")[0], "ok", jsonx.Bool(false))
	result = tourPut(result, "gate_verdicts", tourRows([]jsonx.Value{failed}))
	if !rt.Equal(impactProductionStatus(result, "org/one", 1), new("failed")) {
		t.Fatal("assert failed: !rt.Equal(impactProductionStatus(result, \"org/one\", 1), new(\"failed\"))")
	}
	result = tourPut(result, "gate_verdicts", tourRows([]jsonx.Value{tourPut(failed, "run_id", cockpitStr("another"))}))
	if impactProductionStatus(result, "org/one", 0) != nil {
		t.Fatal("assert failed: impactProductionStatus(result, \"org/one\", 0) != nil")
	}
	v5, err := jsonx.Parse(`{"ok":true,"run_id":"x","provider":"org","model":"one","status":"success","gate_verdicts":[{"run_id":"x","attempt":2,"ok":true,"exit_code":0},{"run_id":"x","attempt":1,"ok":false},{"run_id":"other","attempt":3,"ok":false},{"run_id":"x","attempt":2.5,"ok":false}]}`)
	if err != nil {
		t.Fatal(err)
	}
	result = v5
	if !rt.Equal(impactProductionStatus(result, "org/one", 0), new("passed")) {
		t.Fatal("assert failed: !rt.Equal(impactProductionStatus(result, \"org/one\", 0), new(\"passed\"))")
	}
	gates := rulesRows(result, "gate_verdicts")
	gates = append(gates, tourPut(failed, "attempt", cockpitNum(2)))
	if !rt.Equal(impactProductionStatus(tourPut(result, "gate_verdicts", tourRows(gates)), "org/one", 0), new("failed")) {
		t.Fatal("assert failed: !rt.Equal(impactProductionStatus(tourPut(result, \"gate_verdicts\", tourRows(gates)), \"org/one\", 0), new(\"failed\"))")
	}
}

func Test_ImpactPortfolioTests_PortfolioShadowRejectsDryRunsAndModifiedDeliveriesBeforeLoadingACampaign(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	dir := nativeJoin("/repo", ".scratch/impact/dispatch/demo")
	if err := h.Fs.MakeDirAll(dir); err != nil {
		t.Fatal(err)
	}
	path := nativeJoin(dir, "selection.json")
	if err := h.Fs.WriteText(path, "{\"dry_run\":true}"); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(portfolioReplay(h, "/repo", "demo", "absent", []string{"org/one"}))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "dry run is not delivery evidence") {
		t.Fatal("assert failed: !(ok && failure.Message == \"dry run is not delivery evidence\")")
	}
	selected, err := jsonx.Parse("{\"dry_run\":false}")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(path, selected.Encode()); err != nil {
		t.Fatal(err)
	}
	outcome := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "selection", B: cockpitStr(reviewScoreDigest(selected))}, rt.Tuple2[string, jsonx.Value]{A: "exit", B: cockpitNum(0)}, rt.Tuple2[string, jsonx.Value]{A: "output", B: cockpitStr(hex.EncodeToString(rt.SHA256([]byte("original"))))}})
	if err := h.Fs.WriteText(nativeJoin(dir, "outcome.json"), outcome.Encode()); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(dir, "delivery.json"), "changed"); err != nil {
		t.Fatal(err)
	}
	result2 := rt.Try(portfolioReplay(h, "/repo", "demo", "absent", []string{"org/one"}))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "production evidence changed") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"production evidence changed\")")
	}
}

func Test_ImpactPortfolioTests_PortfolioActivatesCompressionOnlyWithMeasuredTokenSavingsAndNoQualityLoss(t *testing.T) {
	trial, err := campaignTrialFixture("org/one", "", "optional", "")
	if err != nil {
		t.Fatal(err)
	}
	flat := rt.Clone(trial)
	for i := range len(flat.Rows) {
		flat.Rows[i] = tourPut(flat.Rows[i], "tokens", cockpitNum(100))
	}
	v, err := campaignEvaluate([]ImpactTrial{flat}, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v, "selected", "") != "baseline" {
		t.Fatal("assert failed: boardDisplay(v, \"selected\", \"\") != \"baseline\"")
	}
	v2, err := campaignEvaluate([]ImpactTrial{rt.Clone(trial)}, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v2, "selected", "") != "candidate" {
		t.Fatal("assert failed: boardDisplay(v2, \"selected\", \"\") != \"candidate\"")
	}
	campaignFixtureFail(&trial, "candidate", 4, 5)
	v3, err := campaignEvaluate([]ImpactTrial{trial}, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v3, "selected", "") != "baseline" {
		t.Fatal("assert failed: boardDisplay(v3, \"selected\", \"\") != \"baseline\"")
	}
}

func Test_ImpactPortfolioTests_PortfolioCompressionReplaysPinnedSkillBytesAndRejectsAChangedArchiveDigest(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.NewEnv()
	root, err := localRepoRoot(h, "")
	if err != nil {
		t.Fatal(err)
	}
	skill := "app-automation-relay"
	source, err := outcomeSnapshot(h, root, "HEAD", true)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := impactCandidateHash(source, skill)
	if err != nil {
		t.Fatal(err)
	}
	settings := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "compress_skill", B: cockpitStr(skill)}, rt.Tuple2[string, jsonx.Value]{A: "candidate_sha256", B: cockpitStr(digest)}})
	v, err := outcomeSnapshot(h, root, source.Commit, true)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := impactCompression(v, skill)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := isumCount(replay, "bytes_saved")
	if err != nil {
		t.Fatal(err)
	}
	if !(v2 > 0 && boardDisplay(replay, "archive_sha256", "") == digest) {
		t.Fatal("assert failed: !(v2 > 0 && boardDisplay(replay, \"archive_sha256\", \"\") == digest)")
	}
	_, _, compressed, err := impactPinnedSnapshot(h, root, source.Commit, true, settings)
	if err != nil {
		t.Fatal(err)
	}
	if compressed != skill {
		t.Fatal("assert failed: compressed != skill")
	}
	changed := tourPut(settings, "candidate_sha256", cockpitStr("0000000000000000000000000000000000000000000000000000000000000000"))
	result := rt.Try3(impactPinnedSnapshot(h, root, source.Commit, true, changed))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "candidate skill bytes changed after planning") {
		t.Fatal("assert failed: !(ok && failure.Message == \"candidate skill bytes changed after planning\")")
	}
}

func Test_ImpactPortfolioTests_PortfolioCannotRetireTheOrchestratorInAnActualSkillSnapshot(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.NewEnv()
	root, err := localRepoRoot(h, "")
	if err != nil {
		t.Fatal(err)
	}
	source, err := outcomeSnapshot(h, root, "HEAD", false)
	if err != nil {
		t.Fatal(err)
	}
	settings := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "retire_skill", B: cockpitStr("deepmodebot")}})
	result := rt.Try3(impactPinnedSnapshot(h, root, source.Commit, true, settings))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "deepmodebot is required and cannot be retired") {
		t.Fatal("assert failed: !(ok && failure.Message == \"deepmodebot is required and cannot be retired\")")
	}
}
