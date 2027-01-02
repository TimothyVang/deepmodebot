package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_PrBattle_ThreadTurnsRetainTheFirstVoteAndFoldAllMessages(t *testing.T) {
	speaker, err := jsonx.Parse(`{"role":"author","kind":"author","head":"abcdef01"}`)
	if err != nil {
		t.Fatal(err)
	}
	turn := ptTurnText(ptBattleRules(), speaker, []string{"vote: FAIL — retry", "VERDICT: DONE", "focus: café", "no findings", "P0: blocked"}, false, "abcdef0")
	if !rt.Equal(turn.Vote, new("FAIL")) {
		t.Fatal("assert failed: !rt.Equal(turn.Vote, new(\"FAIL\"))")
	}
	if !(turn.Lines[0] == "AUTHOR returns!" && turn.Lines[1] == "AUTHOR voted FAIL!") {
		t.Fatal("assert failed: !(turn.Lines[0] == \"AUTHOR returns!\" && turn.Lines[1] == \"AUTHOR voted FAIL!\")")
	}
	if !(turn.Lines[2] == "retry" && turn.Lines[3] == "AUTHOR's verdict: DONE!") {
		t.Fatal("assert failed: !(turn.Lines[2] == \"retry\" && turn.Lines[3] == \"AUTHOR's verdict: DONE!\")")
	}
	if !(turn.Lines[4] == "It points at: cafe" && turn.Lines[5] == "It found no findings!") {
		t.Fatal("assert failed: !(turn.Lines[4] == \"It points at: cafe\" && turn.Lines[5] == \"It found no findings!\")")
	}
	if turn.Lines[7] != "A critical hit!" {
		t.Fatal("assert failed: turn.Lines[7] != \"A critical hit!\"")
	}
}

func Test_PrBattle_ThreadBattleFoldsTypographyControlCharactersAndAccents(t *testing.T) {
	if ptFold(" `Café`\t— piñata…  →  déjà vu ✓ ") != "Cafe - pinata... -> deja vu v" {
		t.Fatal("assert failed: ptFold(\" `Café`\\t— piñata…  →  déjà vu ✓ \") != \"Cafe - pinata... -> deja vu v\"")
	}
	if ptFold("ÀçÇ Éë Ïü Ø×2 ≤ ≥ ≠ 30°") != "AcC Ee Iu x2 <= >= != 30o" {
		t.Fatal("assert failed: ptFold(\"ÀçÇ Éë Ïü Ø×2 ≤ ≥ ≠ 30°\") != \"AcC Ee Iu x2 <= >= != 30o\"")
	}
	if ptLabel("issue", 23) != "Issue #23" {
		t.Fatal("assert failed: ptLabel(\"issue\", 23) != \"Issue #23\"")
	}
}

func Test_PrBattle_ThreadBattleUpdatesReportsResolvesAnswersAndAnnouncesAMergeOnce(t *testing.T) {
	meta, err := jsonx.Parse(`{"kind":"pr","number":9,"state":"merged","title":"Add x"}`)
	if err != nil {
		t.Fatal(err)
	}
	voices, err := jsonx.Parse(`{"rows":[
        {"role":"reviewer","kind":"reviewer","head":"aaaaaaa","findings":{"F2":"Empty pane after reload","F1":"Encoding crash"},"gist":["P1: Encoding crash","P2: Empty pane after reload"]},
        {"role":"author","kind":"author","head":"bbbbbbb","gist":["fixed Empty pane — reload keeps it"]},
        {"role":"reviewer","kind":"reviewer","head":"bbbbbbb9","findings":{"F3":"Label","F4":"Counter"},"gist":[]},
        {"role":"author","kind":"author","head":"ccccccc","gist":["fixed F3 — renamed","fixed F4 — counted"]},
        {"role":"bot","kind":"coordinator","gist":["Merged change"]},
        {"role":"bot","kind":"coordinator","head":"merge note","gist":[]}
    ]}`)
	if err != nil {
		t.Fatal(err)
	}
	battle := ptBattle(meta, rulesRows(voices, "rows"))
	turns := rulesRows(battle, "turns")
	if len(turns) != 6 {
		t.Fatal("assert failed: len(turns) != 6")
	}
	counts := []int{2, 1, 2, 0, 0, 0}
	for i := range len(turns) {
		after, _ := turns[i].Get("after")
		v, _ := after.Get("open")
		if !rt.Equal(v.AsInt(), new(counts[i])) {
			t.Fatal("assert failed: !rt.Equal(v.AsInt(), new(counts[i]))")
		}
		v2, _ := after.Get("peak")
		if !rt.Equal(v2.AsInt(), new(2)) {
			t.Fatal("assert failed: !rt.Equal(v2.AsInt(), new(2))")
		}
		if mcpBool(after, "merged") != (i >= 4) {
			t.Fatal("assert failed: mcpBool(after, \"merged\") != (i >= 4)")
		}
	}
	if len(visualStrings(turns[2], "lines")) != 1 {
		t.Fatal("assert failed: len(visualStrings(turns[2], \"lines\")) != 1")
	}
	if visualStrings(turns[3], "lines")[2] != "AUTHOR used FIX! x2 (in ccccccc)" {
		t.Fatal("assert failed: visualStrings(turns[3], \"lines\")[2] != \"AUTHOR used FIX! x2 (in ccccccc)\"")
	}
	if !slices.Contains(visualStrings(turns[4], "lines"), "PR #9 was merged!") {
		t.Fatal("assert failed: !slices.Contains(visualStrings(turns[4], \"lines\"), \"PR #9 was merged!\")")
	}
	if slices.Contains(visualStrings(turns[5], "lines"), "PR #9 was merged!") {
		t.Fatal("assert failed: slices.Contains(visualStrings(turns[5], \"lines\"), \"PR #9 was merged!\")")
	}
	if len(visualStrings(battle, "outro")) != 0 {
		t.Fatal("assert failed: len(visualStrings(battle, \"outro\")) != 0")
	}
}

func Test_PrBattle_ThreadBattleResetsVotesAfterAPanelAndRetainsHistoricalScores(t *testing.T) {
	voices, err := jsonx.Parse(`{"rows":[
        {"role":"one","kind":"verifier","number":1,"gist":["vote: PASS — fine"]},
        {"role":"panel","kind":"panel","gist":["2/3 PASS"]},
        {"role":"two","kind":"verifier","number":2,"gist":["VERDICT: NOT DONE"]}
    ]}`)
	if err != nil {
		t.Fatal(err)
	}
	meta, err := jsonx.Parse(`{"kind":"issue","number":3,"state":"closed","title":"Review"}`)
	if err != nil {
		t.Fatal(err)
	}
	battle := ptBattle(meta, rulesRows(voices, "rows"))
	turns := rulesRows(battle, "turns")
	if visualStrings(turns[1], "lines")[1] != "The panel: 2/3 PASS." {
		t.Fatal("assert failed: visualStrings(turns[1], \"lines\")[1] != \"The panel: 2/3 PASS.\"")
	}
	v, _ := turns[1].Get("after")
	v2, _ := v.Get("votes")
	if v2.Encode() != "[\"PASS\",null,null]" {
		t.Fatal("assert failed: v2.Encode() != \"[\\\"PASS\\\",null,null]\"")
	}
	v3, _ := turns[2].Get("after")
	v4, _ := v3.Get("votes")
	if v4.Encode() != "[null,\"FAIL\",null]" {
		t.Fatal("assert failed: v4.Encode() != \"[null,\\\"FAIL\\\",null]\"")
	}
	if visualStrings(battle, "outro")[0] != "Issue #3 was closed." {
		t.Fatal("assert failed: visualStrings(battle, \"outro\")[0] != \"Issue #3 was closed.\"")
	}
}
