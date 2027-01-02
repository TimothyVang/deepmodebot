package dmb

import (
	"encoding/hex"
	"math"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ImpactSchedule_ScheduleIdentifierAvoidsReservedDeviceNamesAndRemainsPortable(t *testing.T) {
	for _, invalid := range []string{"", "A", "a_b", "a.b", "-a", "1a", "com9", "lpt1", "aux", "nul", "prn", "con", "../job"} {
		if impactValidID(invalid) {
			t.Fatal("assert failed: impactValidID(invalid)")
		}
	}
	if !(impactValidID("com0") && impactValidID("lpt10") && impactValidID("abc-0")) {
		t.Fatal("assert failed: !(impactValidID(\"com0\") && impactValidID(\"lpt10\") && impactValidID(\"abc-0\"))")
	}
	if !(impactValidID(strings.Repeat("a", 80)) && !impactValidID(strings.Repeat("a", 81))) {
		t.Fatal("assert failed: !(impactValidID(strings.Repeat(\"a\", 80)) && !impactValidID(strings.Repeat(\"a\", 81)))")
	}
}

func Test_ImpactSchedule_ScheduleLimitsExcludeEqualDeadlineAndOverflowingIntervals(t *testing.T) {
	limits, err := jsonx.Parse(`{"count":2,"wall_seconds":120,"max_attempts":4,"min_free_mib":1,"interval":119,"delay":0,"budget":0}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := impactValidateLimits(limits)
	if err != nil {
		t.Fatal(err)
	}
	if v.Interval != 119 {
		t.Fatal("assert failed: v.Interval != 119")
	}
	large := []int{120, math.MaxInt}
	for _, n := range large {
		bad := tourPut(limits, "interval", cockpitNum(n))
		result := rt.Try(impactValidateLimits(bad))
		if result.Err == nil {
			t.Fatal("assert failed: result.Err == nil")
		}
		failure, ok := result.Err.(UsageError)
		if !(ok && failure.Message == "schedule cannot fit inside wall deadline") {
			t.Fatal("assert failed: !(ok && failure.Message == \"schedule cannot fit inside wall deadline\")")
		}
	}
	wrong := tourPut(limits, "count", jsonx.Bool(true))
	result := rt.Try(impactValidateLimits(wrong))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "invalid count") {
		t.Fatal("assert failed: !(ok && failure.Message == \"invalid count\")")
	}
	if rt.Try(impactValidateLimits(tourPut(limits, "budget", dlReal(-0.5)))).Err == nil {
		t.Fatal("assert failed: rt.Try(impactValidateLimits(tourPut(limits, \"budget\", dlReal(-0.5)))).Err == nil")
	}
}

func Test_ImpactSchedule_SchedulePlansPreserveOrderedJobsAndDetectSeedAndDeadlineOverflow(t *testing.T) {
	timing := ImpactTiming{Count: 2, Wall: 10, Interval: 4, Delay: 3}
	v, err := jsonx.Parse("-1")
	if err != nil {
		t.Fatal(err)
	}
	planned, err := impactPlanJobs(timing, "run", v, 10)
	if err != nil {
		t.Fatal(err)
	}
	if orderedJSON(planned) != `{"deadline":20,"jobs":[{"due":13,"id":"run-job-1","seed":-1},{"due":17,"id":"run-job-2","seed":0}]}` {
		t.Fatal("assert failed: orderedJSON(planned) != `{\"deadline\":20,\"jobs\":[{\"due\":13,\"id\":\"run-job-1\",\"seed\":-1},{\"due\":17,\"id\":\"run-job-2\",\"seed\":0}]}`")
	}
	result := rt.Try(impactPlanJobs(timing, "run", cockpitNum(math.MaxInt), 10))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "schedule seed overflow") {
		t.Fatal("assert failed: !(ok && failure.Message == \"schedule seed overflow\")")
	}
	if rt.Try(impactPlanJobs(timing, strings.Repeat("a", 80), cockpitNum(7), 10)).Err == nil {
		t.Fatal("assert failed: rt.Try(impactPlanJobs(timing, strings.Repeat(\"a\", 80), cockpitNum(7), 10)).Err == nil")
	}
	if rt.Try(impactPlanJobs(timing, "run", cockpitNum(7), math.MaxInt)).Err == nil {
		t.Fatal("assert failed: rt.Try(impactPlanJobs(timing, \"run\", cockpitNum(7), math.MaxInt)).Err == nil")
	}
	if rt.Try(impactJobIds("other", planned)).Err == nil {
		t.Fatal("assert failed: rt.Try(impactJobIds(\"other\", planned)).Err == nil")
	}
}

func Test_ImpactSchedule_ScheduleStatePriorityAndScheduledArtifactCounts(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	root := "/repo"
	dir := nativeJoin(root, ".scratch/impact/schedules/check")
	if err := h.Fs.MakeDirAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(dir, "plan.json"), `{"id":"check","jobs":[{"id":"check-job-1"},{"id":"check-job-2"}]}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(dir, "check-job-1.started.json"), "{}"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(dir, "unrelated.started.json"), "{}"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(nativeJoin(dir, "check-job-2.result.json")); err != nil {
		t.Fatal(err)
	}
	summary, err := impactScheduleControl(h, root, "status", "check")
	if err != nil {
		t.Fatal(err)
	}
	if orderedJSON(summary) != `{"id":"check","results":0,"scheduled":2,"started":1,"state":"prepared"}` {
		t.Fatal("assert failed: orderedJSON(summary) != `{\"id\":\"check\",\"results\":0,\"scheduled\":2,\"started\":1,\"state\":\"prepared\"}`")
	}
	if err := h.Fs.WriteText(nativeJoin(dir, "claimed.json"), "{}"); err != nil {
		t.Fatal(err)
	}
	if impactScheduleState(h, dir) != "claimed" {
		t.Fatal("assert failed: impactScheduleState(h, dir) != \"claimed\"")
	}
	if err := h.Fs.WriteText(nativeJoin(dir, "cancel"), "{}"); err != nil {
		t.Fatal(err)
	}
	if impactScheduleState(h, dir) != "cancel_requested" {
		t.Fatal("assert failed: impactScheduleState(h, dir) != \"cancel_requested\"")
	}
	if err := h.Fs.WriteText(nativeJoin(dir, "stopped.json"), "{}"); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(impactScheduleControl(h, root, "cancel", "check"))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "schedule already stopped") {
		t.Fatal("assert failed: !(ok && failure.Message == \"schedule already stopped\")")
	}
	if err := h.Fs.WriteText(nativeJoin(dir, "completed.json"), "{}"); err != nil {
		t.Fatal(err)
	}
	result2 := rt.Try(impactScheduleControl(h, root, "cancel", "check"))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "schedule already completed") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"schedule already completed\")")
	}
}

func Test_ImpactSchedule_ScheduleClaimsRequireAnUnchangedPlanExplicitCampaignConsentAndNoCancellation(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	root := "/repo"
	dir := nativeJoin(root, ".scratch/impact/schedules/run")
	if err := h.Fs.MakeDirAll(dir); err != nil {
		t.Fatal(err)
	}
	raw := `{"id":"run","request":{"mode":"campaign"},"jobs":[{"id":"run-job-1"}],"deadline":9999999999}`
	if err := h.Fs.WriteText(nativeJoin(dir, "plan.json"), raw); err != nil {
		t.Fatal(err)
	}
	packet, err := jsonx.Parse(`{"id":"run","approval":"fixture"}`)
	if err != nil {
		t.Fatal(err)
	}
	result := rt.TryUnit(impactClaim(h, root, packet))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "schedule plan changed before claim") {
		t.Fatal("assert failed: !(ok && failure.Message == \"schedule plan changed before claim\")")
	}
	current := tourPut(packet, "snapshot", cockpitStr(hex.EncodeToString(rt.SHA256([]byte(raw)))))
	result2 := rt.TryUnit(impactClaim(h, root, current))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "model schedule requires explicit --allow-model-runs") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"model schedule requires explicit --allow-model-runs\")")
	}
	allowed := tourPut(current, "allow_model_runs", jsonx.Bool(true))
	if err := h.Fs.WriteText(nativeJoin(dir, "cancel"), "{}"); err != nil {
		t.Fatal(err)
	}
	result3 := rt.TryUnit(impactClaim(h, root, allowed))
	if result3.Err == nil {
		t.Fatal("assert failed: result3.Err == nil")
	}
	failure3, ok3 := result3.Err.(UsageError)
	if !(ok3 && failure3.Message == "schedule cancelled") {
		t.Fatal("assert failed: !(ok3 && failure3.Message == \"schedule cancelled\")")
	}
	if fileExists(h, nativeJoin(dir, "claimed.json")) {
		t.Fatal("assert failed: fileExists(h, nativeJoin(dir, \"claimed.json\"))")
	}
}
