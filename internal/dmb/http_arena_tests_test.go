package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HTTPArenaTests_StudioArenaRejectsEmptyExcessiveAndUnknownRunArguments(t *testing.T) {
	if rt.Try(httpArenaRequest("{}")).Err == nil {
		t.Fatal("assert failed: rt.Try(httpArenaRequest(\"{}\")).Err == nil")
	}
	if rt.Try(httpArenaRequest(`{"prompt":"x"}`)).Err == nil {
		t.Fatal("assert failed: rt.Try(httpArenaRequest(`{\"prompt\":\"x\"}`)).Err == nil")
	}
	if rt.Try(httpArenaRequest(`{"prompt":"x","candidates":[{},{},{},{},{},{},{},{},{}]}`)).Err == nil {
		t.Fatal("assert failed: rt.Try(httpArenaRequest(`{\"prompt\":\"x\",\"candidates\":[{},{},{},{},{},{},{},{},{}]}`)).Err == nil")
	}
	if rt.Try(httpArenaRequest(`{"prompt":"x","candidates":[{}],"acceptance":["test"]}`)).Err == nil {
		t.Fatal("assert failed: rt.Try(httpArenaRequest(`{\"prompt\":\"x\",\"candidates\":[{}],\"acceptance\":[\"test\"]}`)).Err == nil")
	}
	req, err := httpArenaRequest(`{"prompt":"test","candidates":[{"harness":"omp","model":"m"},{"label":"B"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	rec := httpArenaInitial(req, "id", "repo", "now")
	if rec.Candidates[0].Label != "omp / m" {
		t.Fatal("assert failed: rec.Candidates[0].Label != \"omp / m\"")
	}
	if rec.Candidates[1].Label != "B" {
		t.Fatal("assert failed: rec.Candidates[1].Label != \"B\"")
	}
	if rec.WinnerIndex != -1 {
		t.Fatal("assert failed: rec.WinnerIndex != -1")
	}
}

func Test_HTTPArenaTests_StudioArenaPicksTheQuickestAcceptedRunAndRefusesASecondMerge(t *testing.T) {
	req, err := httpArenaRequest(`{"prompt":"task","candidates":[{},{},{}]}`)
	if err != nil {
		t.Fatal(err)
	}
	rec := httpArenaInitial(req, "id", "repo", "now")
	for i := range 3 {
		rec.Candidates[i].Status = "success"
		if i == 0 {
			rec.Candidates[i].DurationMs = 1
		} else {
			rec.Candidates[i].DurationMs = 9
		}
		rec.Candidates[i].AcceptancePassed = i != 0
	}
	rec.Candidates[1].BaseCommit = "abc"
	rec.Candidates[1].Diff = "change"
	rec.Candidates[1].Worktree = "candidate"
	httpArenaFinish(&rec, "end")
	if !(rec.Status == "completed" && rec.WinnerIndex == 1) {
		t.Fatal("assert failed: !(rec.Status == \"completed\" && rec.WinnerIndex == 1)")
	}
	if rec.Candidates[0].Score != 0.0 {
		t.Fatal("assert failed: rec.Candidates[0].Score != 0.0")
	}
	v, err := httpArenaWinner(rec, 1)
	if err != nil {
		t.Fatal(err)
	}
	if v.Score != 0.1 {
		t.Fatal("assert failed: v.Score != 0.1")
	}
	if rt.Try(httpArenaWinner(rec, 2)).Err == nil {
		t.Fatal("assert failed: rt.Try(httpArenaWinner(rec, 2)).Err == nil")
	}
	rec.MergedIndex = new(1)
	if rt.Try(httpArenaWinner(rec, 1)).Err == nil {
		t.Fatal("assert failed: rt.Try(httpArenaWinner(rec, 1)).Err == nil")
	}
	rec.Candidates[1].AcceptancePassed = false
	rec.Candidates[2].Status = "error"
	httpArenaFinish(&rec, "later")
	if !(rec.WinnerIndex == -1 && rec.Status == "error") {
		t.Fatal("assert failed: !(rec.WinnerIndex == -1 && rec.Status == \"error\")")
	}
}

func Test_HTTPArenaTests_StudioArenaProtectsAcceptanceFromPublicStoreEdits(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := migrateStudioDB(db); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "CREATE TABLE studio_arena(id TEXT PRIMARY KEY,record TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	req, err := httpArenaRequest(`{"prompt":"task","candidates":[{}]}`)
	if err != nil {
		t.Fatal(err)
	}
	rec := httpArenaInitial(req, "id", "repo", "now")
	if err := httpArenaSave(h, db, rec); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "UPDATE store_items SET value_json='{}' WHERE namespace='arena_match'"); err != nil {
		t.Fatal(err)
	}
	v, err := httpArenaRead(db, "id")
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != "running" {
		t.Fatal("assert failed: v.Status != \"running\"")
	}
	v2, err := httpArenaList(db, "id")
	if err != nil {
		t.Fatal(err)
	}
	if v2.Status != 200 {
		t.Fatal("assert failed: v2.Status != 200")
	}
	v3, err := httpArenaList(db, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v3.Body, `"prompt":"task"`) {
		t.Fatal("assert failed: !strings.Contains(v3.Body, `\"prompt\":\"task\"`)")
	}
	v4, err := httpArenaList(db, "missing")
	if err != nil {
		t.Fatal(err)
	}
	if v4.Status != 404 {
		t.Fatal("assert failed: v4.Status != 404")
	}
}

func Test_HTTPArenaTests_StudioArenaRequiresAbsoluteExternalVerifierFilesAndDetectsChanges(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/check", "inside"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/check", "outside"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(httpArenaIdentity(h, "/repo", []string{})).Err == nil {
		t.Fatal("assert failed: rt.Try(httpArenaIdentity(h, \"/repo\", []string{})).Err == nil")
	}
	if rt.Try(httpArenaIdentity(h, "/repo", []string{"check"})).Err == nil {
		t.Fatal("assert failed: rt.Try(httpArenaIdentity(h, \"/repo\", []string{\"check\"})).Err == nil")
	}
	if rt.Try(httpArenaIdentity(h, "/repo", []string{"/repo/check"})).Err == nil {
		t.Fatal("assert failed: rt.Try(httpArenaIdentity(h, \"/repo\", []string{\"/repo/check\"})).Err == nil")
	}
	if sys.Target() != sys.Windows {
		before, err := httpArenaIdentity(h, "/repo", []string{"/check"})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.WriteText("/check", "changed"); err != nil {
			t.Fatal(err)
		}
		v, err := httpArenaIdentity(h, "/repo", []string{"/check"})
		if err != nil {
			t.Fatal(err)
		}
		if before == v {
			t.Fatal("assert failed: before == v")
		}
	}
}
