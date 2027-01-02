package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_TournamentState_TournamentDrawsPreserveOrderedPodsAndAdvanceToASingleFinal(t *testing.T) {
	twelve, err := tourLenses(12)
	if err != nil {
		t.Fatal(err)
	}
	pods := tourBracket(twelve)
	if !(len(twelve) == 12 && len(pods) == 7) {
		t.Fatal("assert failed: !(len(twelve) == 12 && len(pods) == 7)")
	}
	if !rt.Equal(pods[3].Entrants, []string{"radical-simplifier", "scale-cost-analyst", "failure-security-redteam"}) {
		t.Fatal("assert failed: !rt.Equal(pods[3].Entrants, []string{\"radical-simplifier\", \"scale-cost-analyst\", \"failure-security-redteam\"})")
	}
	if !(rt.Equal(pods[3].NextMatch, new("sf-2")) && pods[6].Round == 3 && pods[6].NextMatch == nil) {
		t.Fatal("assert failed: !(rt.Equal(pods[3].NextMatch, new(\"sf-2\")) && pods[6].Round == 3 && pods[6].NextMatch == nil)")
	}
	eight, err := tourLenses(8)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(eight) == 8 && eight[7].Mandate == tourRecovery) {
		t.Fatal("assert failed: !(len(eight) == 8 && eight[7].Mandate == tourRecovery)")
	}
	quarters := tourBracket(eight)
	if !rt.Equal(quarters[1].Entrants, []string{"sota-paper-researcher", "oss-prior-art-hunter"}) {
		t.Fatal("assert failed: !rt.Equal(quarters[1].Entrants, []string{\"sota-paper-researcher\", \"oss-prior-art-hunter\"})")
	}
	v, err := tourLenses(4)
	if err != nil {
		t.Fatal(err)
	}
	four := tourBracket(v)
	if !(len(four) == 3 && four[0].ID == "sf-1" && four[2].Round == 2) {
		t.Fatal("assert failed: !(len(four) == 3 && four[0].ID == \"sf-1\" && four[2].Round == 2)")
	}
	if !rt.Equal(four[1].Entrants, []string{"premise-attacker", "radical-simplifier"}) {
		t.Fatal("assert failed: !rt.Equal(four[1].Entrants, []string{\"premise-attacker\", \"radical-simplifier\"})")
	}
	if rt.Try(tourLenses(6)).Err == nil {
		t.Fatal("assert failed: rt.Try(tourLenses(6)).Err == nil")
	}
}

func Test_TournamentState_TournamentStateBindsTheSlugAndRootAndPreservesASeedBlindPrompt(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	init, err := tourInit(h, "/repo", "notes-1", "\ufeff Build an app like Linear ", 4, false)
	if err != nil {
		t.Fatal(err)
	}
	dir := boardDisplay(init, "dir", "")
	root, path, state, err := tourLoad(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(state, "prompt", "") != "Build an app like Linear" {
		t.Fatal("assert failed: boardDisplay(state, \"prompt\", \"\") != \"Build an app like Linear\"")
	}
	if boardDisplay(init, "seed_blind_prompt", "") != "Build an app" {
		t.Fatal("assert failed: boardDisplay(init, \"seed_blind_prompt\", \"\") != \"Build an app\"")
	}
	if len(rulesRows(state, "matches")) != 3 {
		t.Fatal("assert failed: len(rulesRows(state, \"matches\")) != 3")
	}
	if rulesRows(state, "entrants")[0].Lookup("dropout_reason") != nil {
		t.Fatal("assert failed: rulesRows(state, \"entrants\")[0].Lookup(\"dropout_reason\") != nil")
	}
	if err := tourSave(h, path, root, state); err != nil {
		t.Fatal(err)
	}
	if rt.Try(tourInit(h, root, "notes-1", "another", 4, false)).Err == nil {
		t.Fatal("assert failed: rt.Try(tourInit(h, root, \"notes-1\", \"another\", 4, false)).Err == nil")
	}
	if rt.Try(tourInit(h, root, "../other", "another", 4, false)).Err == nil {
		t.Fatal("assert failed: rt.Try(tourInit(h, root, \"../other\", \"another\", 4, false)).Err == nil")
	}
	if rt.Try(tourInit(h, root, "fresh", " \n", 4, false)).Err == nil {
		t.Fatal("assert failed: rt.Try(tourInit(h, root, \"fresh\", \" \\n\", 4, false)).Err == nil")
	}
	if rt.TryUnit(tourSave(h, nativeJoin(dir, "other.json"), root, state)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(tourSave(h, nativeJoin(dir, \"other.json\"), root, state)).Err == nil")
	}
	fields := decisionFields(state)
	fields.Insert("slug", jsonx.String("relocated"))
	if err := h.Fs.WriteText(path, jsonx.Encode(fields)); err != nil {
		t.Fatal(err)
	}
	if rt.Try3(tourLoad(h, dir)).Err == nil {
		t.Fatal("assert failed: rt.Try3(tourLoad(h, dir)).Err == nil")
	}
	reset, err := tourInit(h, root, "notes-1", "another", 8, true)
	if err != nil {
		t.Fatal(err)
	}
	if cqAckNumber(reset, "entrant_count") != 8 {
		t.Fatal("assert failed: cqAckNumber(reset, \"entrant_count\") != 8")
	}
}

func Test_TournamentState_TournamentStateValidatesNestedTypesAndKeepsRustGraftKeys(t *testing.T) {
	graft, err := jsonx.Decode[TourStoredGraft](`{"from":"peer","match":"sf-1","insight":"evidence"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !(graft.Match == "sf-1" && graft.From == "peer") {
		t.Fatal("assert failed: !(graft.Match == \"sf-1\" && graft.From == \"peer\")")
	}
	bad := `{"slug":"goal","root":"/repo","prompt":"work","entrant_count":4,"entrants":[],"matches":[{"id":"final","round":"two","label":"Final","entrants":[]}]}`
	if rt.Try(tourDecodeState(bad)).Err == nil {
		t.Fatal("assert failed: rt.Try(tourDecodeState(bad)).Err == nil")
	}
}

func Test_TournamentState_OlderTournamentsRetainTheRecoveryReviewerIdAndReceiveTheCurrentMandate(t *testing.T) {
	entrants, err := tourLenses(8)
	if err != nil {
		t.Fatal(err)
	}
	entrants[7].Mandate = "legacy mandate"
	value, err := tourStateValue(TourStoredState{Slug: "review", Root: "/repo", Prompt: "test", EntrantCount: 8, Matches: tourBracket(entrants), Entrants: entrants})
	if err != nil {
		t.Fatal(err)
	}
	reviewer := tourEntrant(value, "failure-security-redteam")
	if boardDisplay(reviewer, "mandate", "") != tourRecovery {
		t.Fatal("assert failed: boardDisplay(reviewer, \"mandate\", \"\") != tourRecovery")
	}
}
