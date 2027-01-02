package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ChartFiles_StatechartDefaultAnswersPreserveActionAndStateOrder(t *testing.T) {
	graph, err := jsonx.Parse(`{"steps":[{"action":"Flip"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	walked, err := jsonx.Parse(`{"nameOf":["TRUE","FALSE"]}`)
	if err != nil {
		t.Fatal(err)
	}
	answers, err := chartDefaultAnswers(graph, walked)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := answers.Get("group")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v.Encode() != "[null,null]" {
		t.Fatal("assert failed: v.Encode() != \"[null,null]\"")
	}
	if cockpitStrings(answers, "labels")[0] != "Flip" {
		t.Fatal("assert failed: cockpitStrings(answers, \"labels\")[0] != \"Flip\"")
	}
	if cockpitStrings(rulesRows(answers, "shapes")[0], "")[0] != "TRUE" {
		t.Fatal("assert failed: cockpitStrings(rulesRows(answers, \"shapes\")[0], \"\")[0] != \"TRUE\"")
	}
}
