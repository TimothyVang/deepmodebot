package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_OutcomeCandidatesTests_LiveEvaluatorCandidateAdmissionValidatesNumericOrderAndPreparedFolders(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	scratch := "/repo/.scratch"
	runs := nativeJoin(scratch, "task-runs")
	var entries rt.Map[string, jsonx.Value]
	for _, number := range []string{"10", "2"} {
		dir := nativeJoin(runs, number)
		workspace := nativeJoin(scratch, "task-"+number)
		if err := h.Fs.MakeDirAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.MakeDirAll(workspace); err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.WriteText(nativeJoin(dir, "prompt.txt"), "\x1chello\r\nline\rend "); err != nil {
			t.Fatal(err)
		}
		entries.Insert(number, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "folder", B: cockpitStr(workspace)}, rt.Tuple2[string, jsonx.Value]{A: "skills", B: modelList([]string{"one", "two"})}}))
	}
	key := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "candidates", B: rulesObj(entries)}})
	candidates, err := evalPreparedCandidates(h, scratch, runs, "task", key)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(candidates) == 2 && candidates[0].Number == 2 && candidates[1].Number == 10) {
		t.Fatal("assert failed: !(len(candidates) == 2 && candidates[0].Number == 2 && candidates[1].Number == 10)")
	}
	if outcomeTrim(candidates[0].Prompt) != "hello\nline\nend" {
		t.Fatal("assert failed: outcomeTrim(candidates[0].Prompt) != \"hello\\nline\\nend\"")
	}
	if !rt.Equal(candidates[1].Skills, []string{"one", "two"}) {
		t.Fatal("assert failed: !rt.Equal(candidates[1].Skills, []string{\"one\", \"two\"})")
	}
	bad, err := jsonx.Parse(`{"candidates":{"02":{}}}`)
	if err != nil {
		t.Fatal(err)
	}
	result := rt.Try(evalPreparedCandidates(h, scratch, runs, "task", bad))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "invalid candidate number: 02") {
		t.Fatal("assert failed: !(ok && failure.Message == \"invalid candidate number: 02\")")
	}
	mismatch, err := jsonx.Parse(`{"candidates":{"2":{"folder":"/elsewhere"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	result2 := rt.Try(evalPreparedCandidates(h, scratch, runs, "task", mismatch))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "candidate 2 does not match its prepared workspace") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"candidate 2 does not match its prepared workspace\")")
	}
	if err := h.Fs.WriteText(nativeJoin(runs, "2/events.jsonl"), "preserve"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(evalPreparedCandidates(h, scratch, runs, "task", key)).Err == nil {
		t.Fatal("assert failed: rt.Try(evalPreparedCandidates(h, scratch, runs, \"task\", key)).Err == nil")
	}
	v, err := h.Fs.ReadText(nativeJoin(runs, "2/events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if v != "preserve" {
		t.Fatal("assert failed: v != \"preserve\"")
	}
}

func Test_OutcomeCandidatesTests_InterruptedCandidateBatchRecordsOnlyCompletedAttemptsAndTheirOriginalLimits(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	key, err := jsonx.Parse(`{"runtime":{"model":"fixture","max_time":"10m","max_cost":2.5,"omp":"v"},"candidates":{"1":{"variant":"a"},"2":{"variant":"b"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	var results rt.Map[string, EvalExit]
	results.Insert("2", EvalExit{Code: -1, Seconds: 9})
	if err := h.Fs.MakeDirAll("/run"); err != nil {
		t.Fatal(err)
	}
	if err := evalSaveCandidates(h, "/run/key.json", key, results); err != nil {
		t.Fatal(err)
	}
	v, err := evalReadJSON(h, "/run/key.json")
	if err != nil {
		t.Fatal(err)
	}
	rows, ok := v.Get("candidates")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	v2, ok2 := rows.Get("1")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v3, ok3 := key.Get("candidates")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	v4, ok4 := v3.Get("1")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2, v4) {
		t.Fatal("assert failed: !rt.Equal(v2, v4)")
	}
	row, ok5 := rows.Get("2")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if !(boardDisplay(row, "variant", "") == "b" && boardDisplay(row, "model", "") == "fixture") {
		t.Fatal("assert failed: !(boardDisplay(row, \"variant\", \"\") == \"b\" && boardDisplay(row, \"model\", \"\") == \"fixture\")")
	}
	if boardDisplay(row, "max_time", "") != "10m" {
		t.Fatal("assert failed: boardDisplay(row, \"max_time\", \"\") != \"10m\"")
	}
	v5, ok6 := row.Get("max_cost")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v5.AsFloat(), new(float64(2.5))) {
		t.Fatal("assert failed: !rt.Equal(v5.AsFloat(), new(float64(2.5)))")
	}
	v6, ok7 := row.Get("exit")
	if !ok7 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v6.AsInt64(), new(int64(-1))) {
		t.Fatal("assert failed: !rt.Equal(v6.AsInt64(), new(int64(-1)))")
	}
	v7, ok8 := row.Get("wall_seconds")
	if !ok8 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v7.AsInt(), new(9)) {
		t.Fatal("assert failed: !rt.Equal(v7.AsInt(), new(9))")
	}
	v8, v9 := row.Get("omp")
	if rt.TryOK(v8, v9, rt.NotFound{}).Err == nil {
		t.Fatal("assert failed: rt.TryOK(v8, v9, rt.NotFound{}).Err == nil")
	}
}

func Test_OutcomeCandidatesTests_JudgeEvidenceIsNeverReusedAndEachExitUpdatesItsOwnMetadata(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	runs := "/run"
	if err := h.Fs.MakeDirAll(runs); err != nil {
		t.Fatal(err)
	}
	dirs, err := evalJudgeDirs(h, runs)
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) != 2 {
		t.Fatal("assert failed: len(dirs) != 2")
	}
	if err := h.Fs.MakeDirAll(dirs[0]); err != nil {
		t.Fatal(err)
	}
	if rt.Try(evalJudgeDirs(h, runs)).Err == nil {
		t.Fatal("assert failed: rt.Try(evalJudgeDirs(h, runs)).Err == nil")
	}
	path := nativeJoin(dirs[0], "meta.json")
	if err := h.Fs.WriteText(path, `{"model":"fixture","pack":"/private/pack"}`); err != nil {
		t.Fatal(err)
	}
	if err := evalSaveJudge(h, dirs[0], EvalExit{Code: 3, Seconds: 42}); err != nil {
		t.Fatal(err)
	}
	saved, err := evalReadJSON(h, path)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(saved, "pack", "") != "/private/pack" {
		t.Fatal("assert failed: boardDisplay(saved, \"pack\", \"\") != \"/private/pack\"")
	}
	v, ok := saved.Get("exit")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsInt64(), new(int64(3))) {
		t.Fatal("assert failed: !rt.Equal(v.AsInt64(), new(int64(3)))")
	}
	v2, ok2 := saved.Get("wall_seconds")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2.AsInt(), new(42)) {
		t.Fatal("assert failed: !rt.Equal(v2.AsInt(), new(42))")
	}
	if wsIsDir(h, dirs[1]) {
		t.Fatal("assert failed: wsIsDir(h, dirs[1])")
	}
}

func Test_OutcomeCandidatesTests_EvaluatorLockRejectsARedirectedFileAndDoesNotTruncateExistingContent(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/run"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/run/guard", "unchanged"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/run/guard", "/run/alias"); err != nil {
		t.Fatal(err)
	}
	var rejected bool
	subject := rt.Try(evalRunLock(h, "/run", "alias"))
	if subject.Err == nil {
		if err := h.Fs.Close(subject.Value); err != nil {
			t.Fatal(err)
		}
		rejected = false
	} else {
		rejected = true
	}
	if !rejected {
		t.Fatal("assert failed: !rejected")
	}
	lock, err := evalRunLock(h, "/run", "guard")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Close(lock); err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.ReadText("/run/guard")
	if err != nil {
		t.Fatal(err)
	}
	if v != "unchanged" {
		t.Fatal("assert failed: v != \"unchanged\"")
	}
}
