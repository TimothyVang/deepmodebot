package dmb

import (
	"encoding/hex"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_F2p_F2PCargoAndPytestTotalsAgreeWithTestRowsAndFilenames(t *testing.T) {
	var expected rt.Set[string]
	cargo := `running 2 tests
test alpha ... ok
test beta ... FAILED

test result: FAILED. 1 passed; 1 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.01s
`
	found := f2pExecuted("cargo", cargo, "tests/a.rs", expected)
	if found == nil {
		found = new([]rt.Tuple2[string, bool]{})
	}
	cases := *found
	if !(len(cases) == 2 && cases[0].A == "alpha" && !cases[0].B && cases[1].B) {
		t.Fatal("assert failed: !(len(cases) == 2 && cases[0].A == \"alpha\" && !cases[0].B && cases[1].B)")
	}
	if f2pExecuted("cargo", rt.Replace(cargo, "1 passed", "2 passed"), "tests/a.rs", expected) != nil {
		t.Fatal("assert failed: f2pExecuted(\"cargo\", rt.Replace(cargo, \"1 passed\", \"2 passed\"), \"tests/a.rs\", expected) != nil")
	}
	py := "tests/test_x.py::test_ok PASSED [ 50%]\ntests/test_x.py::test_bad FAILED [100%]\n=== 1 failed, 1 passed in 0.04s ===\n"
	found2 := f2pExecuted("pytest", py, "tests/test_x.py", expected)
	if found2 == nil {
		found2 = new([]rt.Tuple2[string, bool]{})
	}
	rows := *found2
	if !(len(rows) == 2 && rows[1].A == "test_bad" && rows[1].B) {
		t.Fatal("assert failed: !(len(rows) == 2 && rows[1].A == \"test_bad\" && rows[1].B)")
	}
	if f2pExecuted("pytest", py, "other.py", expected) != nil {
		t.Fatal("assert failed: f2pExecuted(\"pytest\", py, \"other.py\", expected) != nil")
	}
	if f2pExecuted("auto", py+cargo, "tests/test_x.py", expected) != nil {
		t.Fatal("assert failed: f2pExecuted(\"auto\", py + cargo, \"tests/test_x.py\", expected) != nil")
	}
}

func Test_F2p_F2PTAPRejectsSkippedTestsAndDistinguishesMissingExportsFromSyntaxErrors(t *testing.T) {
	tap := `TAP version 13
ok 1 - adds
not ok 2 - fails
  ---
  code: 'ERR_ASSERTION'
  ...
# tests 2
# pass 1
# fail 1
# cancelled 0
# skipped 0
# todo 0
`
	found := f2pNode(tap, "a.test.mjs")
	if found == nil {
		found = new([]rt.Tuple2[string, bool]{})
	}
	rows := *found
	if !(len(rows) == 2 && rows[1].A == "fails" && rows[1].B) {
		t.Fatal("assert failed: !(len(rows) == 2 && rows[1].A == \"fails\" && rows[1].B)")
	}
	if f2pNode(rt.Replace(tap, "skipped 0", "skipped 1"), "a.test.mjs") != nil {
		t.Fatal("assert failed: f2pNode(rt.Replace(tap, \"skipped 0\", \"skipped 1\"), \"a.test.mjs\") != nil")
	}
	if f2pNodeCaseMissingCount("  error: |-\n    TypeError: thing is not a function\n") != 1 {
		t.Fatal("assert failed: f2pNodeCaseMissingCount(\"  error: |-\\n    TypeError: thing is not a function\\n\") != 1")
	}
	missing := "# SyntaxError: The requested module 'lib' does not provide an export named 'x'"
	if !(!f2pSyntaxBroken(missing) && f2pMissingSymbolFailure("node", 1, missing)) {
		t.Fatal("assert failed: !(!f2pSyntaxBroken(missing) && f2pMissingSymbolFailure(\"node\", 1, missing))")
	}
	if !f2pSyntaxBroken("# SyntaxError: unexpected token") {
		t.Fatal("assert failed: !f2pSyntaxBroken(\"# SyntaxError: unexpected token\")")
	}
	if !f2pNotExecuted("FAIL x [build failed]") {
		t.Fatal("assert failed: !f2pNotExecuted(\"FAIL x [build failed]\")")
	}
}

func Test_F2p_F2PGoUsesExactTopLevelTestsAndUnittestAcceptsVerboseDescriptions(t *testing.T) {
	var expected rt.Set[string]
	expected.Insert("TestSum")
	output := "{\"Action\":\"pass\",\"Test\":\"TestSum/positive\",\"Package\":\"calc\"}\n"
	if f2pGo(output, expected) == nil {
		t.Fatal("assert failed: f2pGo(output, expected) == nil")
	}
	expected.Insert("TestDiff")
	if f2pGo(output, expected) != nil {
		t.Fatal("assert failed: f2pGo(output, expected) != nil")
	}
	if !f2pMissingSymbolFailure("go", 1, "calc.go:10:12: undefined: Sum") {
		t.Fatal("assert failed: !f2pMissingSymbolFailure(\"go\", 1, \"calc.go:10:12: undefined: Sum\")")
	}
	unit := `test_one (test_a.Math.test_one)
verifies addition ... ok
Ran 1 test in 0.003s
OK
`
	if f2pUnittest(unit, "test_a.py") == nil {
		t.Fatal("assert failed: f2pUnittest(unit, \"test_a.py\") == nil")
	}
	if f2pUnittest(unit, "test_b.py") != nil {
		t.Fatal("assert failed: f2pUnittest(unit, \"test_b.py\") != nil")
	}
	if !f2pPythonMissing("E   ModuleNotFoundError: missing") {
		t.Fatal("assert failed: !f2pPythonMissing(\"E   ModuleNotFoundError: missing\")")
	}
}

func Test_F2p_F2PFreezeReceiptsRefuseReplacementAndDetectChangedFiles(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	folder := nativeJoin("/repo", ".scratch/f2p")
	if err := h.Fs.MakeDirAll(folder); err != nil {
		t.Fatal(err)
	}
	path, err := f2pFrozenPath(h, "/repo", "w1")
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(f2pFrozenPath(h, "/repo", "../w1")).Err == nil {
		t.Fatal("assert failed: rt.Try(f2pFrozenPath(h, \"/repo\", \"../w1\")).Err == nil")
	}
	var tests rt.Map[string, string]
	tests.Insert("test_a.py", hex.EncodeToString(rt.SHA256([]byte("first"))))
	if err := f2pWriteReceipt(h, path, tests); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(f2pWriteReceipt(h, path, tests)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(f2pWriteReceipt(h, path, tests)).Err == nil")
	}
	frozen, err := f2pLoadFrozen(h, "/repo", new("w1"))
	if err != nil {
		t.Fatal(err)
	}
	var violations []string
	if err := h.Fs.WriteText(nativeJoin("/repo", "test_a.py"), "first"); err != nil {
		t.Fatal(err)
	}
	f2pEdited(h, "/repo", frozen, "edited", &violations)
	if len(violations) != 0 {
		t.Fatal("assert failed: len(violations) != 0")
	}
	if err := h.Fs.WriteText(nativeJoin("/repo", "test_a.py"), "second"); err != nil {
		t.Fatal(err)
	}
	f2pEdited(h, "/repo", frozen, "edited", &violations)
	if !(len(violations) == 1 && violations[0] == "edited: test_a.py") {
		t.Fatal("assert failed: !(len(violations) == 1 && violations[0] == \"edited: test_a.py\")")
	}
}

func Test_F2p_F2PComparesTestIdentitiesAcrossCleanFailureAndPassingRuns(t *testing.T) {
	cmd := F2pCommand{Path: "test_a.py", Runner: "pytest", Argv: []string{}, Expected: rt.Set[string]{}}
	red := F2pPhase{Ids: rt.Map[string, []string]{}, Summary: jsonx.Value{}}
	green := F2pPhase{Ids: rt.Map[string, []string]{}, Summary: jsonx.Value{}}
	cause := new("assertion")
	failText := "test_a.py::test_old FAILED\n=== 1 failed in 0.01s ==="
	passText := "test_a.py::test_other PASSED\n=== 1 passed in 0.01s ==="
	failure := f2pClassify(&red, cmd, new(int32(1)), failText, true, &cause)
	if red.Error != "" {
		t.Fatal("assert failed: red.Error != \"\"")
	}
	v, err := jsonx.Parse(failure)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v, "cause", "") != "assertion" {
		t.Fatal("assert failed: boardDisplay(v, \"cause\", \"\") != \"assertion\"")
	}
	f2pClassify(&green, cmd, new(int32(0)), passText, false, &cause)
	if !(green.Error == "" && !f2pSameIds(red, green)) {
		t.Fatal("assert failed: !(green.Error == \"\" && !f2pSameIds(red, green))")
	}
	f2pClassify(&green, cmd, new(int32(0)), rt.Replace(passText, "test_other", "test_old"), false, &cause)
	if !f2pSameIds(red, green) {
		t.Fatal("assert failed: !f2pSameIds(red, green)")
	}
	f2pClassify(&green, cmd, nil, "", false, &cause)
	if green.Error != "test_a.py timed out" {
		t.Fatal("assert failed: green.Error != \"test_a.py timed out\"")
	}
}
