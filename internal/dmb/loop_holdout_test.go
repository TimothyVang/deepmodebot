package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LoopHoldout_HoldoutResultFilteringKeepsOnlyApprovedSymptomsAndTheFirstTenFailures(t *testing.T) {
	item, err := jsonx.Parse(`{"case":" a ","symptom":"mismatch","summary":"private","message":"private"}`)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := jsonx.Parse(`{"passed":2,"failed":11,"failures":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	data := tourPut(raw, "failures", tourRows(rt.Filled[jsonx.Value](11, item)))
	passed, failed, details, err := loopParseHoldoutResult(data)
	if err != nil {
		t.Fatal(err)
	}
	if !(passed == 2 && failed == 11 && len(details) == 10) {
		t.Fatal("assert failed: !(passed == 2 && failed == 11 && len(details) == 10)")
	}
	if boardDisplay(details[0], "case", "") != "a" {
		t.Fatal("assert failed: boardDisplay(details[0], \"case\", \"\") != \"a\"")
	}
	if boardDisplay(details[0], "summary", "") != "observed output did not match the contract" {
		t.Fatal("assert failed: boardDisplay(details[0], \"summary\", \"\") != \"observed output did not match the contract\"")
	}
	if strings.Contains(jsonx.Encode(details), "private") {
		t.Fatal("assert failed: strings.Contains(jsonx.Encode(details), \"private\")")
	}
	for _, invalid := range []string{`{"passed":false,"failed":0,"failures":[]}`, `{"passed":1,"failed":0,"failures":[],"extra":1}`, `{"passed":0,"failed":1,"failures":[{"case":"a","symptom":"private"}]}`, `{"passed":1,"failed":2,"failures":[]}`} {
		bad, err := jsonx.Parse(invalid)
		if err != nil {
			t.Fatal(err)
		}
		if rt.Try3(loopParseHoldoutResult(bad)).Err == nil {
			t.Fatal("assert failed: rt.Try3(loopParseHoldoutResult(bad)).Err == nil")
		}
	}
}

func Test_LoopHoldout_HoldoutReportsRequireBothASuccessfulExitAndAPassingResult(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/.scratch/result"); err != nil {
		t.Fatal(err)
	}
	file := "/.scratch/result/result.json"
	timeout, err := loopHoldoutReport(h, "a", nil, file)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(timeout, "error", "") != "holdout suite timed out" {
		t.Fatal("assert failed: boardDisplay(timeout, \"error\", \"\") != \"holdout suite timed out\"")
	}
	v, err := loopHoldoutReport(h, "a", new(int32(0)), file)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v, "error", "") != loopHoldoutInvalid {
		t.Fatal("assert failed: boardDisplay(v, \"error\", \"\") != loopHoldoutInvalid")
	}
	if err := h.Fs.WriteText(file, "not JSON"); err != nil {
		t.Fatal(err)
	}
	v2, err := loopHoldoutReport(h, "a", new(int32(0)), file)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v2, "error", "") != "suite wrote invalid JSON" {
		t.Fatal("assert failed: boardDisplay(v2, \"error\", \"\") != \"suite wrote invalid JSON\"")
	}
	if err := h.Fs.WriteText(file, `{"passed":3,"failed":0,"failures":[]}`); err != nil {
		t.Fatal(err)
	}
	ok, err := loopHoldoutReport(h, "a", new(int32(0)), file)
	if err != nil {
		t.Fatal(err)
	}
	nonzero, err := loopHoldoutReport(h, "b", new(int32(1)), file)
	if err != nil {
		t.Fatal(err)
	}
	if !(mcpBool(ok, "ok") && !mcpBool(nonzero, "ok")) {
		t.Fatal("assert failed: !(mcpBool(ok, \"ok\") && !mcpBool(nonzero, \"ok\"))")
	}
	totals := loopHoldoutTotals([]jsonx.Value{ok, nonzero, timeout})
	if !(boardRenderScore(totals, "passed") == 6 && boardRenderScore(totals, "failed") == 2) {
		t.Fatal("assert failed: !(boardRenderScore(totals, \"passed\") == 6 && boardRenderScore(totals, \"failed\") == 2)")
	}
}

func Test_LoopHoldout_HoldoutCopiesNestedRegularFilesButRejectsLinksAndCheckoutEscapes(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/.scratch/repo/src"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/.scratch/suite/nested"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/.scratch/private"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/.scratch/suite/nested/input", "fixture"); err != nil {
		t.Fatal(err)
	}
	if err := loopHoldoutCopy(h, "/.scratch/suite", "/.scratch/private/copy"); err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.ReadText("/.scratch/private/copy/nested/input")
	if err != nil {
		t.Fatal(err)
	}
	if v != "fixture" {
		t.Fatal("assert failed: v != \"fixture\"")
	}
	if err := h.Fs.Symlink("/.scratch/private", "/.scratch/repo/link"); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(loopHoldoutRejectLinks(h, "/.scratch/repo", "/.scratch/private")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(loopHoldoutRejectLinks(h, \"/.scratch/repo\", \"/.scratch/private\")).Err == nil")
	}
	if rt.Try(loopHoldoutCwd(h, "/.scratch/repo", "link")).Err == nil {
		t.Fatal("assert failed: rt.Try(loopHoldoutCwd(h, \"/.scratch/repo\", \"link\")).Err == nil")
	}
	if rt.TryUnit(loopHoldoutCopy(h, "/.scratch/repo", "/.scratch/another")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(loopHoldoutCopy(h, \"/.scratch/repo\", \"/.scratch/another\")).Err == nil")
	}
}
