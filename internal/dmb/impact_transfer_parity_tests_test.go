package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var trTestLessons []string = []string{"boundary-validation", "resource-lifecycle", "state-invariants", "regression-oracle", "deterministic-replay"}

func trTestRoot(h *Host) (string, error) {
	v, err := localRepoRoot(h, "")
	if err != nil {
		return "", err
	}
	scratch := nativeJoin(v, ".scratch/tmp")
	if err := h.Fs.MakeDirAll(scratch); err != nil {
		return "", err
	}
	root, err := rvReproTemp(h, scratch, "transfer")
	if err != nil {
		return "", err
	}
	if err := h.Fs.CreateDir(nativeJoin(root, "private-source")); err != nil {
		return "", err
	}
	if err := h.Fs.CreateDir(nativeJoin(root, "target")); err != nil {
		return "", err
	}
	return root, nil
}

// In a Blood test self_path points to the test runner. Invoke the same verifier
// entry point in process, and require its verdict to agree with the receipt.
func trTestReceipt(row RegressionRecord, raw string, expected int32) (string, error) {
	checks, err := regressionAssertions(row.Oracle)
	if err != nil {
		return "", err
	}
	receipt, err := regressionReceipt(row, checks, raw)
	if err != nil {
		return "", err
	}
	var code int32
	var out string
	{
		{
			h := &Host{}
			h.Stdio = sys.CaptureStdio()
			h.Stdio.Feed("[" + row.Oracle + "," + raw + "]")
			code, out, _ = regressionCLI(h, []string{})
		}
	}
	result, err := regressionParse(out)
	if err != nil {
		return "", err
	}
	ok := code != expected
	if !ok {
		v, err := outcomeJudgeStrings(result, "errors")
		if err != nil {
			return "", err
		}
		ok = !(len(v) == 0)
	}
	if ok {
		return "", UsageError{Message: "unexpected fixture verifier verdict"}
	}
	for _, key := range []string{"failed", "tests"} {
		v2, _ := receipt.Get(key)
		v3, _ := result.Get(key)
		if !evalJSONEqual(v2, v3) {
			return "", UsageError{Message: "fixture verifier disagrees with receipt"}
		}
	}
	return regressionJSON(receipt), nil
}

func trTestEvidence(h *Host, root, id string, baseline jsonx.Value, candidate, oracle jsonx.Value) (string, error) {
	db := nativeJoin(root, "failures.db")
	event := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "source", B: cockpitStr("verification")}, rt.Tuple2[string, jsonx.Value]{A: "source_id", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "message", B: cockpitStr("private customer source")}, rt.Tuple2[string, jsonx.Value]{A: "artifact", B: baseline}})
	if err := h.Fs.WriteText(nativeJoin(root, "event.json"), event.Encode()); err != nil {
		return "", err
	}
	if err := h.Fs.WriteText(nativeJoin(root, "candidate.json"), candidate.Encode()); err != nil {
		return "", err
	}
	if err := h.Fs.WriteText(nativeJoin(root, "oracle.json"), oracle.Encode()); err != nil {
		return "", err
	}
	ingest, err := failureFlags("ingest", []string{"--authorize", "--project", "private-source", "--event", "event.json"})
	if err != nil {
		return "", err
	}
	var task string
	{
		{
			h := h.Clone()
			h.Env = sys.NewEnv()
			v, err := localRepoRoot(h, "")
			if err != nil {
				return "", err
			}
			h.Env.Set("DMB_PACKAGE_ROOT", v)
			v2, err := failureExecute(h, root, db, "ingest", ingest)
			if err != nil {
				return "", err
			}
			task = boardDisplay(v2, "task", "")
		}
	}
	conn, err := openDB(db, false)
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteClose(conn)
	}()
	row, fingerprint, err := failureLoad(conn, task)
	if err != nil {
		return "", err
	}
	v, err := transferFile(h, nativeJoin(root, "oracle.json"), 1048576)
	if err != nil {
		return "", err
	}
	row.Oracle = regressionJSON(v)
	red, err := trTestReceipt(row, row.Original, 1)
	if err != nil {
		return "", err
	}
	v2, err := transferFile(h, nativeJoin(root, "candidate.json"), 1048576)
	if err != nil {
		return "", err
	}
	green, err := trTestReceipt(row, regressionJSON(v2), 0)
	if err != nil {
		return "", err
	}
	if err := executeBound(conn, "UPDATE tasks SET oracle=?,verifier_sha=?,baseline=?,red=?,green=? WHERE id=?", []Param{ParamText{row.Oracle}, ParamText{regressionV1}, ParamText{row.Original}, ParamText{red}, ParamText{green}, ParamText{task}}); err != nil {
		return "", err
	}
	if err := executeBound(conn, "INSERT INTO counterexamples VALUES (?,?,?,?)", []Param{ParamText{task}, ParamText{fingerprint}, ParamText{regressionHash(row.Original)}, ParamText{regressionHash(row.Oracle)}}); err != nil {
		return "", err
	}
	return task, nil
}

func trTestCheck(pointer string, value jsonx.Value) jsonx.Value {
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "pointer", B: cockpitStr(pointer)}, rt.Tuple2[string, jsonx.Value]{A: "op", B: cockpitStr("equals")}, rt.Tuple2[string, jsonx.Value]{A: "expected", B: value}})
}

func trTestReady(h *Host, root string, lesson, lane string, unrelated bool) (TransferConfig, error) {
	metric, expected, _, err := transferTaxonomy(lesson)
	if err != nil {
		return TransferConfig{}, err
	}
	engineering := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "lane", B: cockpitStr(lane)}, rt.Tuple2[string, jsonx.Value]{A: metric, B: cockpitNum(expected)}})
	candidate := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "engineering", B: engineering}, rt.Tuple2[string, jsonx.Value]{A: "private", B: cockpitStr("secret source and command")}})
	baseline := tourPut(candidate, "engineering", tourPut(engineering, metric, cockpitNum(1-expected)))
	checks := []jsonx.Value{trTestCheck("/engineering/lane", cockpitStr(lane)), trTestCheck("/engineering/"+metric, cockpitNum(expected))}
	if unrelated {
		baseline = tourPut(candidate, "accepted", jsonx.Bool(false))
		candidate = tourPut(candidate, "accepted", jsonx.Bool(true))
		checks = append(checks, trTestCheck("/accepted", jsonx.Bool(true)))
	}
	task, err := trTestEvidence(h, root, lesson+":"+lane, baseline, candidate, tourRows(checks))
	if err != nil {
		return TransferConfig{}, err
	}
	v, err := trTestConfig(root, task, rt.Tuple2[string, string]{A: lesson, B: lane})
	if err != nil {
		return TransferConfig{}, err
	}
	return v, nil
}

func trTestConfig(root, task string, claim rt.Tuple2[string, string]) (TransferConfig, error) {
	lesson, lane := claim.A, claim.B
	v, err := transferConfig(root, "issuer.db", "intake", []string{"--authorize", "--project", "private-source", "--task", task, "--lesson", lesson, "--lane", lane, "--failure-store", "failures.db", "--candidate", "candidate.json"})
	if err != nil {
		return TransferConfig{}, err
	}
	return v, nil
}

func trTestImport(h *Host, root string, bundle jsonx.Value) (TransferConfig, error) {
	if err := h.Fs.WriteText(nativeJoin(root, "bundle.json"), impactCanonical(bundle, false, false)); err != nil {
		return TransferConfig{}, err
	}
	v, err := transferConfig(root, "receiver.db", "import", []string{"--authorize", "--authorize-source", "--project", "target", "--source-store", "issuer.db", "--source-project", "private-source", "--failure-store", "failures.db", "--candidate", "candidate.json", "--bundle", "bundle.json"})
	if err != nil {
		return TransferConfig{}, err
	}
	return v, nil
}

func trTestUpdate(path, sql string) error {
	db, err := openDB(path, false)
	if err != nil {
		return err
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, sql); err != nil {
		return err
	}
	return nil
}

func Test_ImpactTransferParityTests_ImpactTransferLifecycleLimitsGeneralLessonAdviceToValidLanes(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := trTestRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	cfg, err := trTestReady(h, root, "regression-oracle", "general", false)
	if err != nil {
		t.Fatal(err)
	}
	v, err := transferExecute(h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	dest, err := trTestImport(h, root, v)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transferExecute(h, dest); err != nil {
		t.Fatal(err)
	}
	advice, err := transferRecommend(h, dest.Store, dest.Project, "security")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(advice, []string{"regression-oracle: Preserve a failing counterexample and run its independent regression oracle."}) {
		t.Fatal("assert failed: !rt.Equal(advice, []string{\"regression-oracle: Preserve a failing counterexample and run its independent regression oracle.\"})")
	}
	result := rt.Try(transferRecommend(h, dest.Store, dest.Project, "run command"))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "ValueError") {
		t.Fatal("assert failed: !(ok && failure.Message == \"ValueError\")")
	}
}
