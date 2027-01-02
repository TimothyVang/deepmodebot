package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_RelayAdapter_AdapterRejectsStaleAndForeignActionsAndResetsTheFormOnRefill(t *testing.T) {
	app := RelayDemo{Revision: 1}
	target := relayDemoTargets("demo")[0].ID
	first, err := relayDemoObserve(app, target, false)
	if err != nil {
		t.Fatal(err)
	}
	if !(first.Text == nil && first.Elements[1].States[0] == "disabled") {
		t.Fatal("assert failed: !(first.Text == nil && first.Elements[1].States[0] == \"disabled\")")
	}
	fill := RelayAction{Target: target, Revision: first.Revision, ID: 1, Op: "fill", Value: "one"}
	v, err := relayDemoApply(&app, fill)
	if err != nil {
		t.Fatal(err)
	}
	if v != 2 {
		t.Fatal("assert failed: v != 2")
	}
	if rt.Try(relayDemoApply(&app, fill)).Err == nil {
		t.Fatal("assert failed: rt.Try(relayDemoApply(&app, fill)).Err == nil")
	}
	submit := RelayAction{Target: "other", Revision: 2, ID: 2, Op: "invoke"}
	if rt.Try(relayDemoApply(&app, submit)).Err == nil {
		t.Fatal("assert failed: rt.Try(relayDemoApply(&app, submit)).Err == nil")
	}
	submit.Target = target
	v2, err := relayDemoApply(&app, submit)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 3 {
		t.Fatal("assert failed: v2 != 3")
	}
	matched, revision, err := relayDemoSample(app, target, "Submitted: one")
	if err != nil {
		t.Fatal(err)
	}
	if !(matched && revision == 3) {
		t.Fatal("assert failed: !(matched && revision == 3)")
	}
	fill.Revision = revision
	fill.Value = "two"
	v3, err := relayDemoApply(&app, fill)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 4 {
		t.Fatal("assert failed: v3 != 4")
	}
	last, err := relayDemoObserve(app, target, true)
	if err != nil {
		t.Fatal(err)
	}
	if !(rt.Equal(last.Text, new("Ready")) && len(last.Elements) == 2) {
		t.Fatal("assert failed: !(rt.Equal(last.Text, new(\"Ready\")) && len(last.Elements) == 2)")
	}
	text, ok := last.Elements[0].Value.(RelayValueText)
	if !(ok && text.Value == "two") {
		t.Fatal("assert failed: !(ok && text.Value == \"two\")")
	}
}
