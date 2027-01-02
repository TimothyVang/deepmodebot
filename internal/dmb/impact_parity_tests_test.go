package dmb

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ImpactParityTests_CampaignAttemptsAreUniqueAcrossAllCyclesAndRejectMalformedIdentities(t *testing.T) {
	cfg := CampaignConfig{
		Plan:   ImpactPlanOptions{ID: "repeat", Image: "node:24-slim", Seed: cockpitNum(7), Limit: 180},
		Cycles: 3,
		Models: []string{"org/one", "org/two"},
		Family: 1,
	}
	var seen rt.Set[string]
	v, err := campaignGroups(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, group := range v {
		for _, id := range group {
			if !seen.Insert(id) {
				t.Fatal("assert failed: !seen.Insert(id)")
			}
		}
	}
	if seen.Len() != 6 {
		t.Fatal("assert failed: seen.Len() != 6")
	}
	cfg.Cycles = 0
	if rt.Try(campaignGroups(cfg)).Err == nil {
		t.Fatal("assert failed: rt.Try(campaignGroups(cfg)).Err == nil")
	}
	cfg.Cycles = 1
	cfg.Models = []string{}
	if rt.Try(campaignGroups(cfg)).Err == nil {
		t.Fatal("assert failed: rt.Try(campaignGroups(cfg)).Err == nil")
	}
	cfg.Models = []string{"one"}
	if rt.Try(campaignGroups(cfg)).Err == nil {
		t.Fatal("assert failed: rt.Try(campaignGroups(cfg)).Err == nil")
	}
	cfg.Models = []string{"org/x", "org/x"}
	if rt.Try(campaignGroups(cfg)).Err == nil {
		t.Fatal("assert failed: rt.Try(campaignGroups(cfg)).Err == nil")
	}
}

func Test_ImpactParityTests_CampaignRequiresEveryModelToClearItsCorrectedThreshold(t *testing.T) {
	a, err := campaignTrialFixture("provider/one", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := campaignTrialFixture("provider/two", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	campaignFixtureFail(&a, "baseline", 0, 5)
	campaignFixtureFail(&b, "baseline", 0, 5)
	v, err := campaignEvaluate([]ImpactTrial{rt.Clone(a)}, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v, "selected", "") != "candidate" {
		t.Fatal("assert failed: boardDisplay(v, \"selected\", \"\") != \"candidate\"")
	}
	v2, err := campaignEvaluate([]ImpactTrial{rt.Clone(a), rt.Clone(b)}, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v2, "selected", "") != "baseline" {
		t.Fatal("assert failed: boardDisplay(v2, \"selected\", \"\") != \"baseline\"")
	}
	campaignFixtureFail(&a, "baseline", 5, 15)
	v3, err := campaignEvaluate([]ImpactTrial{rt.Clone(a), rt.Clone(b)}, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v3, "selected", "") != "baseline" {
		t.Fatal("assert failed: boardDisplay(v3, \"selected\", \"\") != \"baseline\"")
	}
	campaignFixtureFail(&b, "baseline", 5, 15)
	v4, err := campaignEvaluate([]ImpactTrial{a, rt.Clone(b)}, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v4, "selected", "") != "candidate" {
		t.Fatal("assert failed: boardDisplay(v4, \"selected\", \"\") != \"candidate\"")
	}
	b.Rows[0] = tourPut(b.Rows[0], "manifest", cockpitStr("stale"))
	result := rt.Try(isumIndexes(b.Frozen.Plan, b.Rows, b.Frozen.Digest))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	failure, ok := result.Err.(UsageError)
	if !ok {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !strings.Contains(failure.Message, "unbound") {
		t.Fatal("assert failed: !strings.Contains(failure.Message, \"unbound\")")
	}
}

func Test_ImpactParityTests_CampaignRankingFollowsEachLaneAndExcludesModelsWithMissingAttempts(t *testing.T) {
	a, err := campaignTrialFixture("provider/one", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := campaignTrialFixture("provider/two", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	campaignFixtureFail(&a, "baseline", 6, 7)
	campaignFixtureFail(&b, "baseline", 14, 15)
	v, err := strategyLeaderboard([]ImpactTrial{rt.Clone(a), rt.Clone(b)}, "review", "baseline")
	if err != nil {
		t.Fatal(err)
	}
	review, err := impactSummaryArray(v, "review")
	if err != nil {
		t.Fatal(err)
	}
	v2, err := strategyLeaderboard([]ImpactTrial{rt.Clone(a), rt.Clone(b)}, "ui", "baseline")
	if err != nil {
		t.Fatal(err)
	}
	ui, err := impactSummaryArray(v2, "ui")
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(review[0], "model", "") != b.Model {
		t.Fatal("assert failed: boardDisplay(review[0], \"model\", \"\") != b.Model")
	}
	if boardDisplay(ui[0], "model", "") != a.Model {
		t.Fatal("assert failed: boardDisplay(ui[0], \"model\", \"\") != a.Model")
	}
	b.Indexes.Remove("1-0")
	v3, err := strategyLeaderboard([]ImpactTrial{rt.Clone(a), rt.Clone(b)}, "review", "baseline")
	if err != nil {
		t.Fatal(err)
	}
	ranked, err := impactSummaryArray(v3, "review")
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(ranked[0], "model", "") != a.Model {
		t.Fatal("assert failed: boardDisplay(ranked[0], \"model\", \"\") != a.Model")
	}
	v4, _ := ranked[1].Get("routable")
	if !rt.Equal(v4.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v4.AsBool(), new(false))")
	}
	v5, _ := ranked[1].Get("statuses")
	v6, err := isumCount(v5, "missing")
	if err != nil {
		t.Fatal(err)
	}
	if v6 != 1 {
		t.Fatal("assert failed: v6 != 1")
	}
	if rt.Try(strategyLeaderboard([]ImpactTrial{rt.Clone(a), rt.Clone(a)}, "ui", "baseline")).Err == nil {
		t.Fatal("assert failed: rt.Try(strategyLeaderboard([]ImpactTrial{rt.Clone(a), rt.Clone(a)}, \"ui\", \"baseline\")).Err == nil")
	}
	b.Cohort = "different-seed"
	if rt.Try(strategyLeaderboard([]ImpactTrial{a, b}, "ui", "baseline")).Err == nil {
		t.Fatal("assert failed: rt.Try(strategyLeaderboard([]ImpactTrial{a, b}, \"ui\", \"baseline\")).Err == nil")
	}
}

func Test_ImpactParityTests_CampaignRepetitionIsNotIndependentEvidenceAndALosingLaneVetoesAWin(t *testing.T) {
	trial, err := campaignTrialFixture("provider/one", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	campaignFixtureFail(&trial, "baseline", 0, 4)
	weak, err := promotionDecision(trial, false, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	v, err := isumNumber(weak, "one_sided_sign_p")
	if err != nil {
		t.Fatal(err)
	}
	if !(v == 0.0625 && !mcpBool(weak, "eligible")) {
		t.Fatal("assert failed: !(v == 0.0625 && !mcpBool(weak, \"eligible\"))")
	}
	for lane := range 4 {
		for task := 1; task < 5; task++ {
			i := task*5 + lane
			campaignFixtureFail(&trial, "baseline", i, i+1)
		}
	}
	v2, err := promotionDecision(trial, false, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	if !mcpBool(v2, "eligible") {
		t.Fatal("assert failed: !mcpBool(v2, \"eligible\")")
	}
	campaignFixtureFail(&trial, "candidate", 4, 5)
	v3, err := promotionDecision(trial, false, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	if mcpBool(v3, "eligible") {
		t.Fatal("assert failed: mcpBool(v3, \"eligible\")")
	}
	for _, status := range []string{"blocked", "model_drift"} {
		trial.Rows[0] = tourPut(trial.Rows[0], "status", cockpitStr(status))
		result := rt.Try(promotionDecision(trial, false, 0.05))
		if result.Err == nil {
			t.Fatal("assert failed: result.Err == nil")
		}
		failure, ok := result.Err.(UsageError)
		if !(ok && failure.Message == "promotion requires independent, clean, completed task pairs") {
			t.Fatal("assert failed: !(ok && failure.Message == \"promotion requires independent, clean, completed task pairs\")")
		}
	}
	trial.Rows[0] = tourPut(trial.Rows[0], "status", cockpitStr("failed"))
	last, ok := rt.Pop(&trial.Rows)
	if !ok {
		last = jsonx.Value{}
	}
	if rt.Try(promotionDecision(trial, false, 0.05)).Err == nil {
		t.Fatal("assert failed: rt.Try(promotionDecision(trial, false, 0.05)).Err == nil")
	}
	trial.Rows = append(trial.Rows, last)
	trial.Rows = append(trial.Rows, last)
	if rt.Try(promotionDecision(trial, false, 0.05)).Err == nil {
		t.Fatal("assert failed: rt.Try(promotionDecision(trial, false, 0.05)).Err == nil")
	}
}

func Test_ImpactParityTests_CampaignRetirementRejectsFlatSpendingMissingCostsAndSavingsFromFailedWork(t *testing.T) {
	trial, err := campaignTrialFixture("provider/one", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	for i := range len(trial.Rows) {
		trial.Rows[i] = tourPut(trial.Rows[i], "tokens", cockpitNum(100))
	}
	v, err := promotionDecision(trial, true, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	if mcpBool(v, "eligible") {
		t.Fatal("assert failed: mcpBool(v, \"eligible\")")
	}
	cheaper, err := campaignTrialFixture("provider/one", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	campaignFixtureFail(&cheaper, "candidate", 0, 1)
	v2, err := promotionDecision(cheaper, true, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	if mcpBool(v2, "eligible") {
		t.Fatal("assert failed: mcpBool(v2, \"eligible\")")
	}
	campaignFixtureFail(&cheaper, "candidate", 1, 29)
	campaignFixtureFail(&cheaper, "baseline", 0, 29)
	v3, err := promotionDecision(cheaper, true, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	if mcpBool(v3, "eligible") {
		t.Fatal("assert failed: mcpBool(v3, \"eligible\")")
	}
	row := decisionFields(cheaper.Rows[0])
	row.Remove("tokens")
	cheaper.Rows[0] = rulesObj(row)
	result := rt.Try(promotionDecision(cheaper, true, 0.05))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "skill ablation requires complete token evidence") {
		t.Fatal("assert failed: !(ok && failure.Message == \"skill ablation requires complete token evidence\")")
	}
}

func Test_ImpactParityTests_SchedulerReservesEveryModelAndRepetitionBeforeAnyProviderOrLease(t *testing.T) {
	request, err := jsonx.Parse(`{"model":["org/one","org/two"],"max_cost":0.1,"max_time":"5m","baseline":"HEAD~1","candidate":"HEAD","pool":"pool","history":"history.db"}`)
	if err != nil {
		t.Fatal(err)
	}
	limits, err := jsonx.Parse(`{"max_attempts":720,"budget":72}`)
	if err != nil {
		t.Fatal(err)
	}
	short := tourPut(limits, "budget", outcomeJudgeReal(71.99))
	result := rt.Try3(schedulerRequest(request, 2, short))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "total reserved cost or attempts exceed authorized limits") {
		t.Fatal("assert failed: !(ok && failure.Message == \"total reserved cost or attempts exceed authorized limits\")")
	}
	if rt.Try3(schedulerRequest(request, 2, tourPut(limits, "max_attempts", cockpitNum(719)))).Err == nil {
		t.Fatal("assert failed: rt.Try3(schedulerRequest(request, 2, tourPut(limits, \"max_attempts\", cockpitNum(719)))).Err == nil")
	}
	frozen, attemptsValue, cost, err := schedulerRequest(request, 2, limits)
	if err != nil {
		t.Fatal(err)
	}
	if !(attemptsValue == 720 && cost == "72.0") {
		t.Fatal("assert failed: !(attemptsValue == 720 && cost == \"72.0\")")
	}
	v, err := isumCount(frozen, "family_size")
	if err != nil {
		t.Fatal(err)
	}
	if v != 2 {
		t.Fatal("assert failed: v != 2")
	}
	if boardDisplay(frozen, "mode", "") != "campaign" {
		t.Fatal("assert failed: boardDisplay(frozen, \"mode\", \"\") != \"campaign\"")
	}
}

func Test_ImpactParityTests_SchedulerRejectsControlOverbookingAndCommandInjection(t *testing.T) {
	limits, err := jsonx.Parse(`{"max_attempts":4,"budget":0}`)
	if err != nil {
		t.Fatal(err)
	}
	request, err := jsonx.Parse(`{"mode":"controls","limit":2}`)
	if err != nil {
		t.Fatal(err)
	}
	_, attemptsValue, cost, err := schedulerRequest(request, 2, limits)
	if err != nil {
		t.Fatal(err)
	}
	if !(attemptsValue == 4 && cost == "0") {
		t.Fatal("assert failed: !(attemptsValue == 4 && cost == \"0\")")
	}
	if rt.Try3(schedulerRequest(tourPut(request, "limit", cockpitNum(3)), 2, limits)).Err == nil {
		t.Fatal("assert failed: rt.Try3(schedulerRequest(tourPut(request, \"limit\", cockpitNum(3)), 2, limits)).Err == nil")
	}
	extra := tourPut(request, "command", cockpitStr("echo unsafe"))
	result := rt.Try3(schedulerRequest(extra, 2, limits))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "unsupported schedule field command") {
		t.Fatal("assert failed: !(ok && failure.Message == \"unsupported schedule field command\")")
	}
	timing, err := jsonx.Parse(`{"count":2,"interval":120,"wall_seconds":120,"max_attempts":4,"min_free_mib":1,"delay":0,"budget":0}`)
	if err != nil {
		t.Fatal(err)
	}
	result2 := rt.Try(impactValidateLimits(timing))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "schedule cannot fit inside wall deadline") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"schedule cannot fit inside wall deadline\")")
	}
	v, err := impactValidateLimits(tourPut(timing, "interval", cockpitNum(119)))
	if err != nil {
		t.Fatal(err)
	}
	if v.Count != 2 {
		t.Fatal("assert failed: v.Count != 2")
	}
}

func Test_ImpactParityTests_SchedulerRefusesChangedBytesAndUnrunnableApprovedPlansWithoutPublishingClaims(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	root := "/repo"
	dir := nativeJoin(root, ".scratch/impact/schedules/run")
	if err := h.Fs.MakeDirAll(dir); err != nil {
		t.Fatal(err)
	}
	base := `{"id":"run","request":{"mode":"controls"},"jobs":[{"id":"run-job-1"}],"deadline":9999999999}`
	scenarios := []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: base, B: "\n", C: "schedule plan changed before claim"}, rt.Tuple3[string, string, string]{A: rt.Replace(base, "run-job-1", "foreign-job-1"), B: "", C: "schedule plan has an invalid job ID"}, rt.Tuple3[string, string, string]{A: rt.Replace(base, "controls", "unknown"), B: "", C: "invalid schedule mode"}}
	for _, item := range scenarios {
		v, err := jsonx.Parse(item.A)
		if err != nil {
			t.Fatal(err)
		}
		approval := reviewScoreDigest(v)
		packet := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr("run")}, rt.Tuple2[string, jsonx.Value]{A: "approval", B: cockpitStr(approval)}, rt.Tuple2[string, jsonx.Value]{A: "snapshot", B: cockpitStr(hex.EncodeToString(rt.SHA256([]byte(item.A))))}, rt.Tuple2[string, jsonx.Value]{A: "allow_model_runs", B: jsonx.Bool(false)}})
		if err := h.Fs.WriteText(nativeJoin(dir, "plan.json"), item.A+item.B); err != nil {
			t.Fatal(err)
		}
		result := rt.TryUnit(impactClaim(h, root, packet))
		if result.Err == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			continue
		}
		failure, ok := result.Err.(UsageError)
		if !ok {
			if !false {
				t.Fatal("assert failed: !false")
			}
			continue
		}
		if failure.Message != item.C {
			t.Fatal("assert failed: failure.Message != item.C")
		}
		result2 := rt.Try(h.Fs.Lstat(nativeJoin(dir, "claimed.json")))
		if result2.Err == nil {
			t.Fatal("assert failed: result2.Err == nil")
		}
		failure2, ok2 := result2.Err.(sys.IoError)
		if !(ok2 && failure2.Kind == sys.NotFound) {
			t.Fatal("assert failed: !(ok2 && failure2.Kind == sys.NotFound)")
		}
	}
}

func Test_ImpactParityTests_SchedulerRefusesApprovalDriftAndCancelledJobsBeforeDispatch(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	h.Process = sys.TestProcess()
	root := "/repo"
	dir := nativeJoin(root, ".scratch/impact/schedules/run")
	if err := h.Fs.MakeDirAll(dir); err != nil {
		t.Fatal(err)
	}
	now, _, err := impactScheduleTime(h)
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"id":"run","request":{"mode":"controls"},"jobs":[{"id":"run-job-1"},{"id":"run-job-2"}],"min_free_mib":1}`
	v, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	plan := tourPut(v, "deadline", cockpitNum(now+120))
	if err := h.Fs.WriteText(nativeJoin(dir, "plan.json"), orderedJSON(plan)); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(scheduleLaunch(h, root, []string{"--id", "run", "--approve", strings.Repeat("0", 64)}))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "approval is not bound to this schedule") {
		t.Fatal("assert failed: !(ok && failure.Message == \"approval is not bound to this schedule\")")
	}
	cancel, err := impactScheduleControl(h, root, "cancel", "run")
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(cancel, "state", "") != "cancel_requested" {
		t.Fatal("assert failed: boardDisplay(cancel, \"state\", \"\") != \"cancel_requested\"")
	}
	v2, ok2 := cancel.Get("started")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2.AsInt(), new(0)) {
		t.Fatal("assert failed: !rt.Equal(v2.AsInt(), new(0))")
	}
	result2 := rt.Try(scheduleLaunch(h, root, []string{"--id", "run", "--approve", reviewScoreDigest(plan)}))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok3 := result2.Err.(UsageError)
	if !(ok3 && failure2.Message == "schedule cancelled") {
		t.Fatal("assert failed: !(ok3 && failure2.Message == \"schedule cancelled\")")
	}
	result3 := rt.Try(h.Fs.Lstat(nativeJoin(dir, "claimed.json")))
	if result3.Err == nil {
		t.Fatal("assert failed: result3.Err == nil")
	}
	failure3, ok4 := result3.Err.(sys.IoError)
	if !(ok4 && failure3.Kind == sys.NotFound) {
		t.Fatal("assert failed: !(ok4 && failure3.Kind == sys.NotFound)")
	}
}

func Test_ImpactParityTests_SchedulerStopsBeforeDispatchOnExpiredDeadlinesAndInsufficientDiskSpace(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Clock = sys.FixedClock()
	folder, err := localRepoRoot(h, "")
	if err != nil {
		t.Fatal(err)
	}
	now := h.Clock.Now()
	expired := ScheduleWindow{Folder: folder, Deadline: now, Free: 1}
	result := rt.TryUnit(scheduleCheck(h, expired))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "wall deadline exceeded") {
		t.Fatal("assert failed: !(ok && failure.Message == \"wall deadline exceeded\")")
	}
	full := ScheduleWindow{Folder: folder, Deadline: now + 10000000000, Free: 1152921504606846976}
	result2 := rt.TryUnit(scheduleCheck(h, full))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "insufficient free storage") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"insufficient free storage\")")
	}
}

func Test_ImpactParityTests_CompressionCannotRetireADependencyInANestedReferenceOrExplicitPath(t *testing.T) {
	names := []string{"a", "b", "c", "deepmodebot"}
	var nested []string
	var explicit []string
	impactFindRefs("Use skill://b/guide", "a/references/details.md", names, &nested)
	impactFindRefs("See .omp/skills/a/SKILL.md", "c/SKILL.md", names, &explicit)
	var graph rt.Map[string, []string]
	graph.Insert("a", nested)
	graph.Insert("b", []string{})
	graph.Insert("c", explicit)
	graph.Insert("deepmodebot", []string{})
	result := rt.TryUnit(impactRetirement(graph, "b"))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "skill is required: a -> b") {
		t.Fatal("assert failed: !(ok && failure.Message == \"skill is required: a -> b\")")
	}
	result2 := rt.TryUnit(impactRetirement(graph, "a"))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "skill is required: c -> a") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"skill is required: c -> a\")")
	}
	result3 := rt.TryUnit(impactRetirement(graph, "deepmodebot"))
	if result3.Err == nil {
		t.Fatal("assert failed: result3.Err == nil")
	}
	failure3, ok3 := result3.Err.(UsageError)
	if !(ok3 && failure3.Message == "deepmodebot is required and cannot be retired") {
		t.Fatal("assert failed: !(ok3 && failure3.Message == \"deepmodebot is required and cannot be retired\")")
	}
}

func Test_ImpactParityTests_CompressionReceiptsRestoreReferenceTablesAndPreserveFencedAndGuardedLines(t *testing.T) {
	reference := "| Heading | Value |\n| --- | --- |\n| Before | After |\n\n```\n| Example | Value |\n```\n\n| Never | change |\n"
	if !impactCompressible("alpha/references/table.md", "alpha") {
		t.Fatal("assert failed: !impactCompressible(\"alpha/references/table.md\", \"alpha\")")
	}
	if impactCompressible("alpha/assets/example.md", "alpha") {
		t.Fatal("assert failed: impactCompressible(\"alpha/assets/example.md\", \"alpha\")")
	}
	result := impactCompact(reference)
	if !strings.Contains(result.Text, "| Heading|Value |") {
		t.Fatal("assert failed: !strings.Contains(result.Text, \"| Heading|Value |\")")
	}
	if !(strings.Contains(result.Text, "| Example | Value |") && strings.Contains(result.Text, "| Never | change |")) {
		t.Fatal("assert failed: !(strings.Contains(result.Text, \"| Example | Value |\") && strings.Contains(result.Text, \"| Never | change |\"))")
	}
	lines := impactCompactLines(result.Text)
	for _, edit := range result.Replacements {
		v, err := isumCount(edit, "line")
		if err != nil {
			t.Fatal(err)
		}
		i := v - 1
		if lines[i] != boardDisplay(edit, "after", "") {
			t.Fatal("assert failed: lines[i] != boardDisplay(edit, \"after\", \"\")")
		}
		lines[i] = boardDisplay(edit, "before", "")
	}
	if strings.Join(lines, "") != reference {
		t.Fatal("assert failed: strings.Join(lines, \"\") != reference")
	}
}

func Test_ImpactParityTests_CompressionRemovesOnlyUnguardedRepetitionAndRecordsTheOriginalLine(t *testing.T) {
	prefixValue := `---
name: alpha
---

Explain the evidence.

`
	suffix := "\nNever remove this guard.\n\nNever remove this guard.\n\n```\nrepeat\n\nrepeat\n```\n\n[link](skill://beta)\n\n[link](skill://beta)\n"
	original := prefixValue + "Explain the evidence.\n" + suffix
	result := impactCompact(original)
	if !(result.Text == prefixValue+suffix && len(result.Removed) == 1) {
		t.Fatal("assert failed: !(result.Text == prefixValue + suffix && len(result.Removed) == 1)")
	}
	v, err := isumCount(result.Removed[0], "line")
	if err != nil {
		t.Fatal(err)
	}
	if v != 7 {
		t.Fatal("assert failed: v != 7")
	}
	if prefixValue+boardDisplay(result.Removed[0], "text", "")+suffix != original {
		t.Fatal("assert failed: prefixValue + boardDisplay(result.Removed[0], \"text\", \"\") + suffix != original")
	}
	if impactCompact(result.Text).Text != result.Text {
		t.Fatal("assert failed: impactCompact(result.Text).Text != result.Text")
	}
}
