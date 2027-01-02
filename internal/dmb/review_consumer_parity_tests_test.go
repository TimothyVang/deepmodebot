package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func rvFixtureSeal(receipt jsonx.Value) jsonx.Value {
	fields := decisionFields(receipt)
	fields.Remove("receipt_sha256")
	return tourPut(receipt, "receipt_sha256", cockpitStr(reviewScoreDigest(rulesObj(fields))))
}

func Test_ReviewConsumerParityTests_ReviewEvidenceWideVerifierOutputMutationInvalidIdentityOutputBoundsAndTimeout(t *testing.T) {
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
	verifier, err := rvFixtureVerifier(h, pair)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"wide", "mutation", "mismatch", "oversize", "timeout", "constant"} {
		check := rt.Replace(rvFixConsumer, "reject-false", id)
		approved := tourPut(verifier, "test_id", cockpitStr(id))
		if id == "wide" {
			receipt, err := rvFixtureTrial(h, pair, check, "reproduced", approved, "30")
			if err != nil {
				t.Fatal(err)
			}
			if !mcpBool(receipt, "actionable") {
				t.Fatal("assert failed: !mcpBool(receipt, \"actionable\")")
			}
		} else if id == "constant" {
			receipt, err := rvFixtureTrial(h, pair, check+","+rvFixCheck, "inconclusive", approved, "30")
			if err != nil {
				t.Fatal(err)
			}
			v, ok := receipt.Get("base_outcomes")
			if !ok {
				t.Fatal(rt.NotFound{})
			}
			if v.Encode() != "[[true,true],[true,true]]" {
				t.Fatal("assert failed: v.Encode() != \"[[true,true],[true,true]]\"")
			}
			v2, ok2 := receipt.Get("head_outcomes")
			if !ok2 {
				t.Fatal(rt.NotFound{})
			}
			if v2.Encode() != "[[true,false],[true,false]]" {
				t.Fatal("assert failed: v2.Encode() != \"[[true,false],[true,false]]\"")
			}
			if mcpBool(receipt, "actionable") {
				t.Fatal("assert failed: mcpBool(receipt, \"actionable\")")
			}
		} else {
			var timeout string
			if id == "timeout" {
				timeout = "2"
			} else {
				timeout = "30"
			}
			receipt, err := rvFixtureTrial(h, pair, check, "blocked", approved, timeout)
			if err != nil {
				t.Fatal(err)
			}
			blocker, ok := receipt.Get("blocker")
			if !ok {
				t.Fatal(rt.NotFound{})
			}
			if !blocker.IsObject() {
				t.Fatal("assert failed: !blocker.IsObject()")
			}
			if id == "timeout" && boardDisplay(blocker, "kind", "") != "timeout" {
				t.Fatal("assert failed: boardDisplay(blocker, \"kind\", \"\") != \"timeout\"")
			}
		}
	}
}

func Test_ReviewConsumerParityTests_ReviewEvidenceOnlyAnAuthorizedBehavioralFixResolvesAnExactBlocker(t *testing.T) {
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
	previous, err := rvFixtureBind(h, pair, "", false)
	if err != nil {
		t.Fatal(err)
	}
	regression, err := rvFixtureTrial(h, pair, rvFixCheck, "inconclusive", jsonx.Value{}, "30")
	if err != nil {
		t.Fatal(err)
	}
	base := pair.Base
	pair.Base = pair.Head
	pair.Head = base
	current, err := rvFixtureBind(h, pair, "", false)
	if err != nil {
		t.Fatal(err)
	}
	observation, err := rvFixtureTrial(h, pair, rvFixCheck, "inconclusive", jsonx.Value{}, "30")
	if err != nil {
		t.Fatal(err)
	}
	open := []jsonx.Value{pair.Finding}
	rejected := rvFixtureRound(previous, current, open, []jsonx.Value{observation})
	result := rt.Try(rvConvergence(rejected))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "resolution must prove a fixed blocker between the previous and current heads") {
		t.Fatal("assert failed: !(ok && failure.Message == \"resolution must prove a fixed blocker between the previous and current heads\")")
	}
	forged := rvFixtureSeal(tourPut(observation, "status", cockpitStr("fixed")))
	result2 := rt.Try(rvConvergence(rvFixtureRound(previous, current, open, []jsonx.Value{forged})))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "reproduction status contradicts trial outcomes") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"reproduction status contradicts trial outcomes\")")
	}
	v, err := rvFixtureVerifier(h, pair)
	if err != nil {
		t.Fatal(err)
	}
	fixed, err := rvFixtureTrial(h, pair, rvFixConsumer, "fixed", v, "30")
	if err != nil {
		t.Fatal(err)
	}
	result3, err := rvConvergence(rvFixtureRound(previous, current, open, []jsonx.Value{fixed}))
	if err != nil {
		t.Fatal(err)
	}
	v2, ok3 := result3.Get("open_blockers")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !(v2.Encode() == "[]" && !mcpBool(result3, "converged")) {
		t.Fatal("assert failed: !(v2.Encode() == \"[]\" && !mcpBool(result3, \"converged\"))")
	}
	if rt.Try(rvConvergence(rvFixtureRound(previous, current, open, []jsonx.Value{regression}))).Err == nil {
		t.Fatal("assert failed: rt.Try(rvConvergence(rvFixtureRound(previous, current, open, []jsonx.Value{regression}))).Err == nil")
	}
}

func Test_ReviewConsumerParityTests_ReviewEvidenceReliabilityRequiresBoundScoresAndMatchingVerifiedBehavioralReceipts(t *testing.T) {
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
	verifier, err := rvFixtureVerifier(h, pair)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := rvFixtureTrial(h, pair, rvFixConsumer, "reproduced", verifier, "30")
	if err != nil {
		t.Fatal(err)
	}
	if !mcpBool(receipt, "actionable") {
		t.Fatal("assert failed: !mcpBool(receipt, \"actionable\")")
	}
	packet, err := rvFixturePacket(rvFixtureRecord(pair), []string{"bug"}, boardDisplay(receipt, "run_sha256", ""))
	if err != nil {
		t.Fatal(err)
	}
	request := tourPut(packet, "reproductions", tourRows([]jsonx.Value{receipt}))
	metrics, err := rvReliabilityPacket(request)
	if err != nil {
		t.Fatal(err)
	}
	v, err := isumNumber(metrics, "reproducibility")
	if err != nil {
		t.Fatal(err)
	}
	if v != 1.0 {
		t.Fatal("assert failed: v != 1.0")
	}
	v2, err := isumCount(metrics, "missed_expected_bugs")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 0 {
		t.Fatal("assert failed: v2 != 0")
	}
	for _, binding := range rvFixtureBadBindings(pair) {
		v3, ok := packet.Get("run")
		if !ok {
			t.Fatal(rt.NotFound{})
		}
		run := tourPut(v3, "context_bindings", binding)
		result := rt.Try(rvReliabilityPacket(tourPut(request, "run", run)))
		if result.Err == nil {
			t.Fatal("assert failed: result.Err == nil")
		}
		failure, ok2 := result.Err.(UsageError)
		if !(ok2 && failure.Message == "reproduction must match the pinned review context binding") {
			t.Fatal("assert failed: !(ok2 && failure.Message == \"reproduction must match the pinned review context binding\")")
		}
	}
	observation, err := rvFixtureTrial(h, pair, rvFixCheck, "inconclusive", jsonx.Value{}, "30")
	if err != nil {
		t.Fatal(err)
	}
	staticMetrics, err := rvReliabilityPacket(tourPut(packet, "reproductions", tourRows([]jsonx.Value{observation})))
	if err != nil {
		t.Fatal(err)
	}
	v3, err := isumCount(staticMetrics, "reproduced_positive_findings")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 0 {
		t.Fatal("assert failed: v3 != 0")
	}
	v4, err := isumNumber(staticMetrics, "reproducibility")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 0.0 {
		t.Fatal("assert failed: v4 != 0.0")
	}
	v5, ok := packet.Get("adjudication")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	stale := tourPut(v5, "run_sha256", cockpitStr("other"))
	if rt.Try(rvReliabilityPacket(tourPut(request, "adjudication", stale))).Err == nil {
		t.Fatal("assert failed: rt.Try(rvReliabilityPacket(tourPut(request, \"adjudication\", stale))).Err == nil")
	}
	unknown := tourPut(receipt, "finding_sha256", cockpitStr("unknown"))
	if rt.Try(rvReliabilityPacket(tourPut(packet, "reproductions", tourRows([]jsonx.Value{unknown})))).Err == nil {
		t.Fatal("assert failed: rt.Try(rvReliabilityPacket(tourPut(packet, \"reproductions\", tourRows([]jsonx.Value{unknown})))).Err == nil")
	}
	altered := tourPut(verifier, "finding_sha256", cockpitStr(strings.Repeat("0", 64)))
	forged := tourPut(tourPut(receipt, "verifier", altered), "verifier_approval_sha256", cockpitStr(reviewScoreDigest(altered)))
	binding2, err := rvFixtureBind(h, pair, "", false)
	if err != nil {
		t.Fatal(err)
	}
	resolution := rvFixtureRound(binding2, binding2, []jsonx.Value{}, []jsonx.Value{rvFixtureSeal(forged)})
	result := rt.Try(rvConvergence(resolution))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok2 := result.Err.(UsageError)
	if !(ok2 && failure.Message == "consumer execution requires matching independent verifier approval") {
		t.Fatal("assert failed: !(ok2 && failure.Message == \"consumer execution requires matching independent verifier approval\")")
	}
}
