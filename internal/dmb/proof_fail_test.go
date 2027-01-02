package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ProofFail_AbleToFailAcceptsRepeatedCoveredListsAndRequiresBothRootAndSlug(t *testing.T) {
	opts, err := proofFailArgs([]string{"--root", ".", "--slug", "proof-1", "--script", "check.sh", "--covered", "a", "b", "--json", "--covered", "c", "--mutate-arg", "--flag"})
	if err != nil {
		t.Fatal(err)
	}
	if !(rt.Equal(opts.Covered, []string{"a", "b", "c"}) && rt.Equal(opts.Arg, new("--flag")) && opts.JSON) {
		t.Fatal("assert failed: !(rt.Equal(opts.Covered, []string{\"a\", \"b\", \"c\"}) && rt.Equal(opts.Arg, new(\"--flag\")) && opts.JSON)")
	}
	if rt.Try(proofFailArgs([]string{"--slug"})).Err == nil {
		t.Fatal("assert failed: rt.Try(proofFailArgs([]string{\"--slug\"})).Err == nil")
	}
	if rt.Try(proofFailArgs([]string{"--root", "."})).Err == nil {
		t.Fatal("assert failed: rt.Try(proofFailArgs([]string{\"--root\", \".\"})).Err == nil")
	}
	if rt.Try(proofFailArgs([]string{"--invalid"})).Err == nil {
		t.Fatal("assert failed: rt.Try(proofFailArgs([]string{\"--invalid\"})).Err == nil")
	}
}

func Test_ProofFail_AbleToFailRejectsUsageErrorsVacuousMutationsAndBrokenCleanRuns(t *testing.T) {
	opts := ProofFailArgs{Root: ".", Slug: "case", Script: new("verify.sh")}
	clean := ProofRun{Code: 0, Text: "ok\n"}
	errorValue := ProofRun{Code: 2, Text: "help\nUsage: verify --test"}
	result := proofReceipt(opts, clean, errorValue, "head", "time")
	if !(!result.AbleToFailProven && strings.HasPrefix(result.Errors[0], "CLI_USAGE_ERROR")) {
		t.Fatal("assert failed: !(!result.AbleToFailProven && strings.HasPrefix(result.Errors[0], \"CLI_USAGE_ERROR\"))")
	}
	if !(rt.Equal(result.CoveredFiles, []string{"verify.sh"}) && result.CleanOutputExcerpt == "ok\n") {
		t.Fatal("assert failed: !(rt.Equal(result.CoveredFiles, []string{\"verify.sh\"}) && result.CleanOutputExcerpt == \"ok\\n\")")
	}
	if !proofUsageError("error: UNRECOGNIZED ARGUMENTS: --mutate") {
		t.Fatal("assert failed: !proofUsageError(\"error: UNRECOGNIZED ARGUMENTS: --mutate\")")
	}
	if !(proofUsageError("expected one argument") && !proofUsageError("invalid choices")) {
		t.Fatal("assert failed: !(proofUsageError(\"expected one argument\") && !proofUsageError(\"invalid choices\"))")
	}
	invalid := proofReceipt(opts, errorValue, clean, "head", "time")
	if !(len(invalid.Errors) == 2 && strings.HasPrefix(invalid.Errors[1], "VACUOUS_CHECK")) {
		t.Fatal("assert failed: !(len(invalid.Errors) == 2 && strings.HasPrefix(invalid.Errors[1], \"VACUOUS_CHECK\"))")
	}
	passed := proofReceipt(opts, clean, ProofRun{Code: 2, Text: "assertion failed"}, "head", "time")
	if !passed.AbleToFailProven {
		t.Fatal("assert failed: !passed.AbleToFailProven")
	}
	if proofFailOutput(passed, "receipt", false) != "able-to-fail: proven=true clean=0 mutate=2 receipt=\"receipt\"" {
		t.Fatal("assert failed: proofFailOutput(passed, \"receipt\", false) != \"able-to-fail: proven=true clean=0 mutate=2 receipt=\\\"receipt\\\"\"")
	}
	doc, err := jsonx.Parse(proofFailOutput(passed, "receipt", true))
	if err != nil {
		t.Fatal(err)
	}
	if !(boardDisplay(doc, "receipt_path", "") == "receipt" && mcpBool(doc, "able_to_fail_proven")) {
		t.Fatal("assert failed: !(boardDisplay(doc, \"receipt_path\", \"\") == \"receipt\" && mcpBool(doc, \"able_to_fail_proven\"))")
	}
	v, err := jsonx.Parse(jsonx.Encode(passed))
	if err != nil {
		t.Fatal(err)
	}
	if v.Lookup("receipt_path") != nil {
		t.Fatal("assert failed: v.Lookup(\"receipt_path\") != nil")
	}
}

func Test_ProofFail_AbleToFailCombinedStreamPreservesSinglePipeOutputAndTrimsBothWhenJoined(t *testing.T) {
	if proofCombined("out\r\n", "") != "out\r\n" {
		t.Fatal("assert failed: proofCombined(\"out\\r\\n\", \"\") != \"out\\r\\n\"")
	}
	if proofCombined("", "err\n") != "err\n" {
		t.Fatal("assert failed: proofCombined(\"\", \"err\\n\") != \"err\\n\"")
	}
	if proofCombined("out\r\n", "err\n") != "out\nerr" {
		t.Fatal("assert failed: proofCombined(\"out\\r\\n\", \"err\\n\") != \"out\\nerr\"")
	}
}

func Test_ProofFail_AbleToFailNonGitDigestUsesSortedSourceFilesAndExcludesScratchReceipts(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.TestProcess()
	root := "/repo"
	if err := h.Fs.MakeDirAll(nativeJoin(root, ".scratch")); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(root, "b.rs"), "two"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(root, "a.md"), "one"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(root, ".scratch/report.json"), "{}"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(root, "ignored.txt"), "skip"); err != nil {
		t.Fatal(err)
	}
	if proofSyncSha(h, root) != "f685b47245534c8543921251" {
		t.Fatal("assert failed: proofSyncSha(h, root) != \"f685b47245534c8543921251\"")
	}
}
