package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_RelayDemo_RelayDemoObservesTheCurrentRevisionAndOnlySubmitsEnabledQueries(t *testing.T) {
	app := RelayDemo{Revision: 1}
	target := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "targetId", B: cockpitStr("win-1")}})
	before, err := relayDispatch(&app, "observe", target)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := before.Get("text")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsString(), new("Ready")) {
		t.Fatal("assert failed: !rt.Equal(v.AsString(), new(\"Ready\"))")
	}
	if cockpitStrings(rulesRows(before, "elements")[1], "states")[0] != "disabled" {
		t.Fatal("assert failed: cockpitStrings(rulesRows(before, \"elements\")[1], \"states\")[0] != \"disabled\"")
	}
	click, err := jsonx.Parse(`{"targetId":"win-1","op":"click","id":2,"revision":1}`)
	if err != nil {
		t.Fatal(err)
	}
	disabled := rt.Try(relayDispatch(&app, "act", click))
	if disabled.Err == nil {
		t.Fatal("assert failed: disabled.Err == nil")
	}
	e := disabled.Err.(UsageError)
	if !(true && e.Message == "Submit is disabled") {
		t.Fatal("assert failed: !(true && e.Message == \"Submit is disabled\")")
	}
	fill, err := jsonx.Parse(`{"targetId":"win-1","op":"fill","id":1.0,"revision":1,"value":"hello"}`)
	if err != nil {
		t.Fatal(err)
	}
	filled, err := relayDispatch(&app, "act", fill)
	if err != nil {
		t.Fatal(err)
	}
	v2, ok2 := filled.Get("revision")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2.AsInt(), new(2)) {
		t.Fatal("assert failed: !rt.Equal(v2.AsInt(), new(2))")
	}
	stale := rt.Try(relayDispatch(&app, "act", click))
	if stale.Err == nil {
		t.Fatal("assert failed: stale.Err == nil")
	}
	e2 := stale.Err.(UsageError)
	if !(true && e2.Message == "STALE_REVISION: expected 2, got 1 — re-observe first") {
		t.Fatal("assert failed: !(true && e2.Message == \"STALE_REVISION: expected 2, got 1 — re-observe first\")")
	}
	wait := tourPut(target, "textContains", cockpitStr("hello"))
	v3, err := relayDispatch(&app, "waitFor", wait)
	if err != nil {
		t.Fatal(err)
	}
	v4, ok3 := v3.Get("matched")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v4.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v4.AsBool(), new(false))")
	}
	submit := tourPut(click, "revision", cockpitNum(2))
	v5, err := relayDispatch(&app, "act", submit)
	if err != nil {
		t.Fatal(err)
	}
	v6, ok4 := v5.Get("ok")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v6.AsBool(), new(true)) {
		t.Fatal("assert failed: !rt.Equal(v6.AsBool(), new(true))")
	}
	v7, err := relayDispatch(&app, "waitFor", wait)
	if err != nil {
		t.Fatal(err)
	}
	v8, ok5 := v7.Get("matched")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v8.AsBool(), new(true)) {
		t.Fatal("assert failed: !rt.Equal(v8.AsBool(), new(true))")
	}
	after, err := relayDispatch(&app, "observe", tourPut(target, "includeText", jsonx.Bool(false)))
	if err != nil {
		t.Fatal(err)
	}
	v9, v10 := after.Get("text")
	if rt.TryOK(v9, v10, rt.NotFound{}).Err == nil {
		t.Fatal("assert failed: rt.TryOK(v9, v10, rt.NotFound{}).Err == nil")
	}
	v11, ok6 := rulesRows(after, "elements")[2].Get("name")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v11.AsString(), new("Submitted: hello")) {
		t.Fatal("assert failed: !rt.Equal(v11.AsString(), new(\"Submitted: hello\"))")
	}
	if app.Revision != 3 {
		t.Fatal("assert failed: app.Revision != 3")
	}
}

func Test_RelayDemo_RelayDemoFiltersTargetsAndRejectsInvalidArgumentsWithoutChangingRevision(t *testing.T) {
	app := RelayDemo{Revision: 1}
	filter := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "filter", B: cockpitStr("MO a")}})
	v, err := relayDispatch(&app, "targets", filter)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v.Encode(), "win-1") {
		t.Fatal("assert failed: !strings.Contains(v.Encode(), \"win-1\")")
	}
	v2, err := relayDispatch(&app, "targets", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "filter", B: cockpitStr("other")}}))
	if err != nil {
		t.Fatal(err)
	}
	if v2.Encode() != "[]" {
		t.Fatal("assert failed: v2.Encode() != \"[]\"")
	}
	target := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "targetId", B: cockpitStr("win-1")}})
	if rt.Try(relayDispatch(&app, "observe", tourPut(target, "includeText", jsonx.Value{}))).Err == nil {
		t.Fatal("assert failed: rt.Try(relayDispatch(&app, \"observe\", tourPut(target, \"includeText\", jsonx.Value{}))).Err == nil")
	}
	if rt.Try(relayDispatch(&app, "observe", cockpitObject([]rt.Tuple2[string, jsonx.Value]{}))).Err == nil {
		t.Fatal("assert failed: rt.Try(relayDispatch(&app, \"observe\", cockpitObject([]rt.Tuple2[string, jsonx.Value]{}))).Err == nil")
	}
	wait := tourPut(target, "textContains", cockpitStr("Ready"))
	for _, raw := range []string{"-1", "0.5", "60001", "null", "\"100\""} {
		v3, err := jsonx.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		invalid := tourPut(wait, "timeoutMs", v3)
		if rt.Try(relayDispatch(&app, "waitFor", invalid)).Err == nil {
			t.Fatal("assert failed: rt.Try(relayDispatch(&app, \"waitFor\", invalid)).Err == nil")
		}
	}
	fill, err := jsonx.Parse(`{"targetId":"win-1","op":"fill","id":1,"revision":1}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "id", B: "0"}, rt.Tuple2[string, string]{A: "revision", B: "9007199254740992"}, rt.Tuple2[string, string]{A: "key", B: "false"}, rt.Tuple2[string, string]{A: "value", B: "null"}, rt.Tuple2[string, string]{A: "op", B: "\"type\""}} {
		v3, err := jsonx.Parse(item.B)
		if err != nil {
			t.Fatal(err)
		}
		invalid := tourPut(fill, item.A, v3)
		result := rt.Try(relayDispatch(&app, "act", invalid))
		if result.Err == nil {
			t.Fatal("assert failed: result.Err == nil")
		}
		e := result.Err.(UsageError)
		if !(true && e.Message == "Invalid relay operation or arguments: act") {
			t.Fatal("assert failed: !(true && e.Message == \"Invalid relay operation or arguments: act\")")
		}
	}
	if !(app.Revision == 1 && app.Query == "") {
		t.Fatal("assert failed: !(app.Revision == 1 && app.Query == \"\")")
	}
}

func Test_RelayDemo_RelayControlsRetainNumericValuesBoundsAndOptionalAccessibilityFields(t *testing.T) {
	item := RelayControl{
		ID:           4,
		Role:         "slider",
		Description:  new("Level"),
		Keyshortcuts: new("Right"),
		Bounds:       new([]int64{-25, 3, 100, 12}),
		Value:        RelayValueNumber{Value: 1.5},
	}
	data := relayControl(item)
	v, _ := data.Get("value")
	if !rt.Equal(v.AsFloat(), new(float64(1.5))) {
		t.Fatal("assert failed: !rt.Equal(v.AsFloat(), new(float64(1.5)))")
	}
	v2, _ := data.Get("bounds")
	if v2.Encode() != "[-25,3,100,12]" {
		t.Fatal("assert failed: v2.Encode() != \"[-25,3,100,12]\"")
	}
	if !(boardDisplay(data, "description", "") == "Level" && boardDisplay(data, "keyshortcuts", "") == "Right") {
		t.Fatal("assert failed: !(boardDisplay(data, \"description\", \"\") == \"Level\" && boardDisplay(data, \"keyshortcuts\", \"\") == \"Right\")")
	}
	if data.Lookup("name") != nil {
		t.Fatal("assert failed: data.Lookup(\"name\") != nil")
	}
}
