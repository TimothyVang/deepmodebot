package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_TournamentMatch_TournamentForfeitsCascadeThroughEmptyDownstreamMatchesInAnyBracketOrder(t *testing.T) {
	data, err := jsonx.Parse(`{"entrants":[{"id":"a","status":"dropout"}],"matches":[{"id":"final","entrants":[]},{"id":"semi","entrants":["a"],"next_match":"final"},{"id":"empty","entrants":[]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	next := tourForfeits(data)
	v, ok := tourMatch(next, "final").Get("result")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !mcpBool(v, "forfeit") {
		t.Fatal("assert failed: !mcpBool(v, \"forfeit\")")
	}
	v2, ok2 := tourMatch(next, "semi").Get("result")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !mcpBool(v2, "forfeit") {
		t.Fatal("assert failed: !mcpBool(v2, \"forfeit\")")
	}
	v3, _ := tourMatch(next, "empty").Get("result")
	if !v3.IsNull() {
		t.Fatal("assert failed: !v3.IsNull()")
	}
	if tourReady(next, tourMatch(next, "final")) {
		t.Fatal("assert failed: tourReady(next, tourMatch(next, \"final\"))")
	}
}

func Test_TournamentMatch_TournamentJudgeRequiresPitchesRecordsGraftsWaitsOnFeedersAndSelectsAPitchedRunnerUp(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	init, err := tourInit(h, "/repo", "match-test", "Compare designs", 4, false)
	if err != nil {
		t.Fatal(err)
	}
	dir := boardDisplay(init, "dir", "")
	a := "seam-archaeologist"
	b := "sota-paper-researcher"
	receipt := "cmd:check -> ok"
	semifinal := TourJudge{
		MatchID:         "sf-1",
		Winner:          a,
		JudgeModel:      "judge",
		VerifiedReceipt: receipt,
		Rationale:       "wins",
		GraftFrom:       b,
		GraftInsight:    "keep evidence",
	}
	if rt.Try(tourJudge(h, dir, semifinal)).Err == nil {
		t.Fatal("assert failed: rt.Try(tourJudge(h, dir, semifinal)).Err == nil")
	}
	for _, id := range []string{a, b} {
		if _, err := tourPitch(h, dir, TourPitch{Entrant: id, Title: "proposal", Thesis: "inspect changes", GapKind: "hybrid", Receipts: []string{receipt}}); err != nil {
			t.Fatal(err)
		}
	}
	invalid := semifinal
	invalid.GraftFrom = a
	if rt.Try(tourJudge(h, dir, invalid)).Err == nil {
		t.Fatal("assert failed: rt.Try(tourJudge(h, dir, invalid)).Err == nil")
	}
	v, err := tourJudge(h, dir, semifinal)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v, new("final")) {
		t.Fatal("assert failed: !rt.Equal(v, new(\"final\"))")
	}
	_, _, mid, err := tourLoad(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	if tourEntrantStatus(mid, b) != "eliminated" {
		t.Fatal("assert failed: tourEntrantStatus(mid, b) != \"eliminated\"")
	}
	grafts := rulesRows(tourEntrant(mid, a), "grafts")
	if !(len(grafts) == 1 && boardDisplay(grafts[0], "match", "") == "sf-1") {
		t.Fatal("assert failed: !(len(grafts) == 1 && boardDisplay(grafts[0], \"match\", \"\") == \"sf-1\")")
	}
	last := TourJudge{MatchID: "final", Winner: a, JudgeModel: "judge", VerifiedReceipt: receipt, Rationale: "best remaining"}
	if tourReady(mid, tourMatch(mid, "final")) {
		t.Fatal("assert failed: tourReady(mid, tourMatch(mid, \"final\"))")
	}
	if rt.Try(tourJudge(h, dir, last)).Err == nil {
		t.Fatal("assert failed: rt.Try(tourJudge(h, dir, last)).Err == nil")
	}
	if err := tourDropout(h, dir, "premise-attacker", " unavailable "); err != nil {
		t.Fatal(err)
	}
	if err := tourDropout(h, dir, "radical-simplifier", "unavailable"); err != nil {
		t.Fatal(err)
	}
	_, _, ready, err := tourLoad(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !tourReady(ready, tourMatch(ready, "final")) {
		t.Fatal("assert failed: !tourReady(ready, tourMatch(ready, \"final\"))")
	}
	v2, err := tourJudge(h, dir, last)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != nil {
		t.Fatal("assert failed: v2 != nil")
	}
	_, _, ended, err := tourLoad(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !(boardDisplay(ended, "champion", "") == a && boardDisplay(ended, "runner_up", "") == b) {
		t.Fatal("assert failed: !(boardDisplay(ended, \"champion\", \"\") == a && boardDisplay(ended, \"runner_up\", \"\") == b)")
	}
	if rt.TryUnit(tourDropout(h, dir, a, "too late")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(tourDropout(h, dir, a, \"too late\")).Err == nil")
	}
}
