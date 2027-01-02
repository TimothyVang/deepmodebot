package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LoopImproveCheckpoint_LoopCheckpointsTolerateLegacyFieldsAndIgnoreCompletedOrUnreadableState(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/log"); err != nil {
		t.Fatal(err)
	}
	dest := "/log/improve-checkpoint.json"
	for _, raw := range []string{"", "{\"completed\":true}"} {
		if err := h.Fs.WriteText(dest, raw); err != nil {
			t.Fatal(err)
		}
		if loopLoadImproveCheckpoint(h, "/log") != nil {
			t.Fatal("assert failed: loopLoadImproveCheckpoint(h, \"/log\") != nil")
		}
	}
	if err := h.Fs.WriteText(dest, `{"idx":9,"cycle":0,"changed":["src",4],"stages_done":[null,"audit_and_build"],"cycle_start_files":{"a":"sha","b":false},"ratchet_baseline":{"pre_untracked":["z","a","a"],"pre_oversized":[]}}`); err != nil {
		t.Fatal(err)
	}
	found := loopLoadImproveCheckpoint(h, "/log")
	if found == nil {
		found = new(LoopImproveCheckpoint{Cycle: 1})
	}
	state := *found
	if !(state.Idx == 2 && state.Cycle == 1 && rt.Equal(state.Changed, []string{"src"})) {
		t.Fatal("assert failed: !(state.Idx == 2 && state.Cycle == 1 && rt.Equal(state.Changed, []string{\"src\"}))")
	}
	if !(rt.Equal(state.StagesDone, []string{"audit_and_build"}) && state.CycleStartFiles.Len() == 1) {
		t.Fatal("assert failed: !(rt.Equal(state.StagesDone, []string{\"audit_and_build\"}) && state.CycleStartFiles.Len() == 1)")
	}
	found2 := state.RatchetBaseline
	if found2 == nil {
		found2 = new(jsonx.Value{})
	}
	if !rt.Equal(visualStrings(*found2, "pre_untracked"), []string{"a", "z"}) {
		t.Fatal("assert failed: !rt.Equal(visualStrings(*found2, \"pre_untracked\"), []string{\"a\", \"z\"})")
	}
	if boardDisplay(loopCheckpointSummary(state), "stage", "") != "simplify_and_prove" {
		t.Fatal("assert failed: boardDisplay(loopCheckpointSummary(state), \"stage\", \"\") != \"simplify_and_prove\"")
	}
}

func Test_LoopImproveCheckpoint_LoopCheckpointPersistsChangedPathsFromTheCurrentSnapshotAndClosesTheCycle(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	if err := h.Fs.MakeDirAll("/project"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/project/source.txt", "new"); err != nil {
		t.Fatal(err)
	}
	state := LoopImproveCheckpoint{Idx: 1, Cycle: 4, Changed: []string{"stale"}, InitialFindings: 7}
	state.CycleStartFiles.Insert("gone", "abc")
	dir := "/project/.scratch/loop/goal"
	path, err := loopSaveImproveCheckpoint(h, dir, "/project", rt.Set[string]{}, state, false)
	if err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(v, "\n") {
		t.Fatal("assert failed: !strings.HasSuffix(v, \"\\n\")")
	}
	found := loopLoadImproveCheckpoint(h, dir)
	if found == nil {
		found = new(LoopImproveCheckpoint{Cycle: 1})
	}
	loaded := *found
	if !(loaded.Idx == 1 && loaded.Cycle == 4 && loaded.InitialFindings == 7) {
		t.Fatal("assert failed: !(loaded.Idx == 1 && loaded.Cycle == 4 && loaded.InitialFindings == 7)")
	}
	if !rt.Equal(loaded.Changed, []string{"gone", "source.txt"}) {
		t.Fatal("assert failed: !rt.Equal(loaded.Changed, []string{\"gone\", \"source.txt\"})")
	}
	if _, err := loopSaveImproveCheckpoint(h, dir, "/project", rt.Set[string]{}, state, true); err != nil {
		t.Fatal(err)
	}
	if loopLoadImproveCheckpoint(h, dir) != nil {
		t.Fatal("assert failed: loopLoadImproveCheckpoint(h, dir) != nil")
	}
}
