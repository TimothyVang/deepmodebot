package dmb

import (
	"strconv"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_RulesRender_RulesReviewCapsDiffsAtFortyLinesAndLabelsMemoryProposals(t *testing.T) {
	var diff []string
	for i := range 43 {
		diff = append(diff, "line "+strconv.Itoa(i))
	}
	raw := `{"item":"memory:style","id":"abc","kind":"proposal","reason":"clear","added":43,"diff":` + jsonx.Encode(diff) + "}"
	v, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	lines := rulesChangeLines(v)
	if len(lines) != 42 {
		t.Fatal("assert failed: len(lines) != 42")
	}
	if lines[0] != "[abc] memory convention style  proposal  +43 -0  by agent: clear" {
		t.Fatal("assert failed: lines[0] != \"[abc] memory convention style  proposal  +43 -0  by agent: clear\"")
	}
	if !(lines[40] == "    line 39" && lines[41] == "    ... 3 more lines") {
		t.Fatal("assert failed: !(lines[40] == \"    line 39\" && lines[41] == \"    ... 3 more lines\")")
	}
}

func Test_RulesRender_RulesStatusAndHistoryAlignFieldsAndRemoveDuplicateWarningPeriods(t *testing.T) {
	v, err := jsonx.Parse(`{"item":"guide","state":"changed","pending":2}`)
	if err != nil {
		t.Fatal(err)
	}
	if rulesStatusLine(v) != "  CHANGED   guide  2 unapproved change(s)" {
		t.Fatal("assert failed: rulesStatusLine(v) != \"  CHANGED   guide  2 unapproved change(s)\"")
	}
	v2, err := jsonx.Parse(`{"at":"today","action":"init","items":["a","b"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if rulesLogLine(v2) != "today  init    baseline of 2 rule(s)" {
		t.Fatal("assert failed: rulesLogLine(v2) != \"today  init    baseline of 2 rule(s)\"")
	}
	v3, err := jsonx.Parse(`{"at":"now","action":"approve","item":"a","change":"x","kind":"proposal","summary":"add"}`)
	if err != nil {
		t.Fatal(err)
	}
	if rulesLogLine(v3) != "now  approve a [x] proposal +0 -0 add (proposed by agent)" {
		t.Fatal("assert failed: rulesLogLine(v3) != \"now  approve a [x] proposal +0 -0 add (proposed by agent)\"")
	}
	if !strings.Contains(rulesWarningText("edited..."), "edited. Restore") {
		t.Fatal("assert failed: !strings.Contains(rulesWarningText(\"edited...\"), \"edited. Restore\")")
	}
}
