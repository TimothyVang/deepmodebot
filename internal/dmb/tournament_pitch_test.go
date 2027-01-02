package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_TournamentPitch_TournamentPitchValidatesEvidenceAndFreezesJudgedEntrants(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	state, err := jsonx.Parse(`{"entrants":[{"id":"A","status":"active","pitch":null}],"matches":[{"id":"M","entrants":["A"],"result":null}]}`)
	if err != nil {
		t.Fatal(err)
	}
	opts := TourPitch{
		Entrant:     "A",
		Title:       "  Design ",
		Thesis:      " Test ",
		GapKind:     "hybrid",
		Receipts:    []string{"cmd:probe -> yes"},
		CounterRisk: " Cost ",
	}
	if err := tourPitchFields(opts); err != nil {
		t.Fatal(err)
	}
	next, err := tourPitchChange(h, state, "/repo", opts)
	if err != nil {
		t.Fatal(err)
	}
	pitch, ok := tourEntrant(next, "A").Get("pitch")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !(boardDisplay(pitch, "title", "") == "Design" && boardDisplay(pitch, "counter_risk", "") == "Cost") {
		t.Fatal("assert failed: !(boardDisplay(pitch, \"title\", \"\") == \"Design\" && boardDisplay(pitch, \"counter_risk\", \"\") == \"Cost\")")
	}
	if boardDisplay(rulesRows(pitch, "receipts")[0], "kind", "") != "probe" {
		t.Fatal("assert failed: boardDisplay(rulesRows(pitch, \"receipts\")[0], \"kind\", \"\") != \"probe\"")
	}
	v2 := tourMatch(next, "M")
	v, err := jsonx.Parse("{}")
	if err != nil {
		t.Fatal(err)
	}
	judged := tourReplace(next, "matches", tourPut(v2, "result", v))
	opts.Receipts = []string{"bad"}
	result := rt.Try(tourPitchChange(h, judged, "/repo", opts))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok2 := result.Err.(DbError)
	if !(ok2 && failure.Message == "entrant A has an already judged match; its pitch is frozen") {
		t.Fatal("assert failed: !(ok2 && failure.Message == \"entrant A has an already judged match; its pitch is frozen\")")
	}
	if rt.Try(tourPitchChange(h, next, "/repo", opts)).Err == nil {
		t.Fatal("assert failed: rt.Try(tourPitchChange(h, next, \"/repo\", opts)).Err == nil")
	}
	opts.Receipts = []string{}
	result2 := rt.TryUnit(tourPitchFields(opts))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok3 := result2.Err.(DbError)
	if !(ok3 && failure2.Message == "at least one --receipt is required") {
		t.Fatal("assert failed: !(ok3 && failure2.Message == \"at least one --receipt is required\")")
	}
}

func Test_TournamentPitch_TournamentRebuttalsRequirePitchedOpponentsAndPreservePreviousSubmissions(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	state, err := jsonx.Parse(`{"entrants":[{"id":"A","status":"active","pitch":{}},{"id":"B","status":"active","pitch":null}],"matches":[{"id":"M","next_match":"final","entrants":["A","B"],"result":null,"rebuttals":[{"entrant":"B"}]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	opts := TourRebut{MatchID: "M", Entrant: "A", Target: "B", Attack: "  missing evidence ", Receipt: "cmd:probe -> observed"}
	result := rt.Try(tourRebutMatch(state, opts))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(DbError)
	if !(ok && failure.Message == "entrant B has not submitted a pitch yet") {
		t.Fatal("assert failed: !(ok && failure.Message == \"entrant B has not submitted a pitch yet\")")
	}
	v2 := tourEntrant(state, "B")
	v, err := jsonx.Parse("{}")
	if err != nil {
		t.Fatal(err)
	}
	active := tourReplace(state, "entrants", tourPut(v2, "pitch", v))
	updated, err := tourRebutChange(h, active, "/repo", opts)
	if err != nil {
		t.Fatal(err)
	}
	rows := rulesRows(tourMatch(updated, "M"), "rebuttals")
	if !(len(rows) == 2 && boardDisplay(rows[0], "entrant", "") == "B") {
		t.Fatal("assert failed: !(len(rows) == 2 && boardDisplay(rows[0], \"entrant\", \"\") == \"B\")")
	}
	if boardDisplay(rows[1], "attack", "") != "missing evidence" {
		t.Fatal("assert failed: boardDisplay(rows[1], \"attack\", \"\") != \"missing evidence\"")
	}
	opts.MatchID = "final"
	result2 := rt.Try(tourRebutMatch(state, opts))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(DbError)
	if !(ok2 && failure2.Message == "match final waits on feeder matches: M") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"match final waits on feeder matches: M\")")
	}
	opts.Target = "A"
	result3 := rt.TryUnit(tourRebut(h, "/repo", opts))
	if result3.Err == nil {
		t.Fatal("assert failed: result3.Err == nil")
	}
	failure3, ok3 := result3.Err.(DbError)
	if !(ok3 && failure3.Message == "--entrant and --target must differ") {
		t.Fatal("assert failed: !(ok3 && failure3.Message == \"--entrant and --target must differ\")")
	}
}
