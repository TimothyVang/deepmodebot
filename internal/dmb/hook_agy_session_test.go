package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HookAgySession_AGYActivationDistinguishesReadOnlySlashCommandsFromUnrelatedPrompts(t *testing.T) {
	v, v2 := agyActivation(" /deepmodebot:review-pr 3")
	if (rt.Tuple2[bool, bool]{A: v, B: v2}) != (rt.Tuple2[bool, bool]{A: true, B: true}) {
		t.Fatal("assert failed: (rt.Tuple2[bool, bool]{A: v, B: v2}) != (rt.Tuple2[bool, bool]{A: true, B: true})")
	}
	v3, v4 := agyActivation("/suggest")
	if (rt.Tuple2[bool, bool]{A: v3, B: v4}) != (rt.Tuple2[bool, bool]{A: true, B: false}) {
		t.Fatal("assert failed: (rt.Tuple2[bool, bool]{A: v3, B: v4}) != (rt.Tuple2[bool, bool]{A: true, B: false})")
	}
	v5, v6 := agyActivation("/deepmodebot:unknown")
	if (rt.Tuple2[bool, bool]{A: v5, B: v6}) != (rt.Tuple2[bool, bool]{A: true, B: false}) {
		t.Fatal("assert failed: (rt.Tuple2[bool, bool]{A: v5, B: v6}) != (rt.Tuple2[bool, bool]{A: true, B: false})")
	}
	v7, v8 := agyActivation("/deeper")
	if (rt.Tuple2[bool, bool]{A: v7, B: v8}) != (rt.Tuple2[bool, bool]{A: false, B: false}) {
		t.Fatal("assert failed: (rt.Tuple2[bool, bool]{A: v7, B: v8}) != (rt.Tuple2[bool, bool]{A: false, B: false})")
	}
	v9, v10 := agyActivation("/PR-THREAD")
	if (rt.Tuple2[bool, bool]{A: v9, B: v10}) != (rt.Tuple2[bool, bool]{A: false, B: false}) {
		t.Fatal("assert failed: (rt.Tuple2[bool, bool]{A: v9, B: v10}) != (rt.Tuple2[bool, bool]{A: false, B: false})")
	}
}

func Test_HookAgySession_AGYLegacyMarkerDefaultsAndPerFieldFallback(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	path := "/marker"
	if agyReadMark(h, path) != nil {
		t.Fatal("assert failed: agyReadMark(h, path) != nil")
	}
	for _, text := range []string{"", "invalid", "{\"thrash\":0}"} {
		if err := h.Fs.WriteText(path, text); err != nil {
			t.Fatal(err)
		}
		found := agyReadMark(h, path)
		if found == nil {
			found = new(AgyMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}})
		}
		if !found.Active {
			t.Fatal("assert failed: !found.Active")
		}
	}
	if err := h.Fs.WriteText(path, `{"active":false,"specEnforced":true,"thrash":false,"editedRepo":true}`); err != nil {
		t.Fatal(err)
	}
	found := agyReadMark(h, path)
	if found == nil {
		found = new(AgyMark{Thrash: HookThrashState{}, Gates: HookTargetGates{}})
	}
	mark := *found
	if !(!mark.Active && mark.SpecEnforced && mark.EditedRepo) {
		t.Fatal("assert failed: !(!mark.Active && mark.SpecEnforced && mark.EditedRepo)")
	}
	v, err := jsonx.Parse(jsonx.Encode(mark))
	if err != nil {
		t.Fatal(err)
	}
	if !mcpBool(v, "specEnforced") {
		t.Fatal("assert failed: !mcpBool(v, \"specEnforced\")")
	}
}
