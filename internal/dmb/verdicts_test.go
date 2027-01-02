package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Verdicts_FingerprintSortsProblemsAndStopReasonsTakePriority(t *testing.T) {
	results := []GateResult{GateResult{Name: "lint", ExitCode: 1, Problems: []string{"b", "a"}}}
	retry := decideGates(results, []string{}, 0, 3, 2)
	if !(retry.Action == "retry" && retry.Fingerprint == "cf9ca3d1a6325549") {
		t.Fatal("assert failed: !(retry.Action == \"retry\" && retry.Fingerprint == \"cf9ca3d1a6325549\")")
	}
	if !strings.HasSuffix(retry.Message, "- [lint] b\n- [lint] a") {
		t.Fatal("assert failed: !strings.HasSuffix(retry.Message, \"- [lint] b\\n- [lint] a\")")
	}
	stop := decideGates(results, []string{retry.Fingerprint}, 2, 3, 2)
	if !(stop.Action == "stop" && strings.Contains(stop.Message, "identical gate failure repeated")) {
		t.Fatal("assert failed: !(stop.Action == \"stop\" && strings.Contains(stop.Message, \"identical gate failure repeated\"))")
	}
	if !strings.Contains(decideGates(results, []string{}, 2, 3, 2).Message, "rejection cap 3") {
		t.Fatal("assert failed: !strings.Contains(decideGates(results, []string{}, 2, 3, 2).Message, \"rejection cap 3\")")
	}
	if decideGates([]GateResult{}, []string{}, 0, 3, 2).Action != "allow" {
		t.Fatal("assert failed: decideGates([]GateResult{}, []string{}, 0, 3, 2).Action != \"allow\"")
	}
}

func Test_Verdicts_TraceReceiptRequiresMatchingCommandTokensAndZeroExit(t *testing.T) {
	receipt := "```json\n{\"checks_ran\":[{\"cmd\":\"cargo test --all\"}]}\n```\n"
	call := StreamEvent{
		Kind:      "tool_call",
		ToolName:  "execute",
		Command:   "echo cargo test --all",
		ExitCode:  new(int32(0)),
		ToolInput: jsonx.Value{},
	}
	if checkTraceReceipt([]StreamEvent{call}, receipt).OK {
		t.Fatal("assert failed: checkTraceReceipt([]StreamEvent{call}, receipt).OK")
	}
	call.Command = "cargo test --all-features"
	if checkTraceReceipt([]StreamEvent{call}, receipt).OK {
		t.Fatal("assert failed: checkTraceReceipt([]StreamEvent{call}, receipt).OK")
	}
	call.Command = "cd repo && MODE=ci cargo test '--all' -q # test"
	if !checkTraceReceipt([]StreamEvent{call}, receipt).OK {
		t.Fatal("assert failed: !checkTraceReceipt([]StreamEvent{call}, receipt).OK")
	}
	call.ExitCode = new(int32(1))
	if checkTraceReceipt([]StreamEvent{call}, receipt).OK {
		t.Fatal("assert failed: checkTraceReceipt([]StreamEvent{call}, receipt).OK")
	}
	call.ExitCode = nil
	if checkTraceReceipt([]StreamEvent{call}, receipt).OK {
		t.Fatal("assert failed: checkTraceReceipt([]StreamEvent{call}, receipt).OK")
	}
	result := call
	result.Kind = "tool_result"
	result.ExitCode = new(int32(0))
	if !checkTraceReceipt([]StreamEvent{call, result}, receipt).OK {
		t.Fatal("assert failed: !checkTraceReceipt([]StreamEvent{call, result}, receipt).OK")
	}
	if checkTraceReceipt([]StreamEvent{call, result}, receipt+"```json\r\n{\"checks_ran\":[{\"command\":\"npm test\"}]}\r\n```").OK {
		t.Fatal("assert failed: checkTraceReceipt([]StreamEvent{call, result}, receipt + \"```json\\r\\n{\\\"checks_ran\\\":[{\\\"command\\\":\\\"npm test\\\"}]}\\r\\n```\").OK")
	}
}

func Test_Verdicts_ReceiptLexerPreservesShellEscapesAndCommentsWithoutAdoptingWorkerShellSemantics(t *testing.T) {
	parts := receiptSegments("X_2=ok A=b run a\\;b x\\#y # hidden && ignored\nECHO skip; show \"q\\\"r\" 'a|b' | tail || fallback")
	if len(parts) != 3 {
		t.Fatal("assert failed: len(parts) != 3")
	}
	if !rt.Equal(parts[0], []string{"run", "a;b", "x#y"}) {
		t.Fatal("assert failed: !rt.Equal(parts[0], []string{\"run\", \"a;b\", \"x#y\"})")
	}
	if !rt.Equal(parts[1], []string{"show", "q\"r", "a|b"}) {
		t.Fatal("assert failed: !rt.Equal(parts[1], []string{\"show\", \"q\\\"r\", \"a|b\"})")
	}
	if !rt.Equal(parts[2], []string{"tail"}) {
		t.Fatal("assert failed: !rt.Equal(parts[2], []string{\"tail\"})")
	}
	unclosed := receiptSegments("go & next; rem ignored; test 'unfinished")
	if !(len(unclosed) == 2 && rt.Equal(unclosed[0], []string{"go", "&", "next"})) {
		t.Fatal("assert failed: !(len(unclosed) == 2 && rt.Equal(unclosed[0], []string{\"go\", \"&\", \"next\"}))")
	}
	if !rt.Equal(unclosed[1], []string{"test", "unfinished"}) {
		t.Fatal("assert failed: !rt.Equal(unclosed[1], []string{\"test\", \"unfinished\"})")
	}
}

func Test_Verdicts_ShellComparisonRequiresContiguousSegmentsAndHonorsQuotes(t *testing.T) {
	claim := receiptSegments("npm test && cargo test")
	if !receiptMatches(receiptSegments("cd app; npm test -s && cargo test --workspace"), claim) {
		t.Fatal("assert failed: !receiptMatches(receiptSegments(\"cd app; npm test -s && cargo test --workspace\"), claim)")
	}
	if receiptMatches(receiptSegments("npm test; cd src; cargo test"), claim) {
		t.Fatal("assert failed: receiptMatches(receiptSegments(\"npm test; cd src; cargo test\"), claim)")
	}
	if receiptMatches(receiptSegments("npm test || cargo test"), claim) {
		t.Fatal("assert failed: receiptMatches(receiptSegments(\"npm test || cargo test\"), claim)")
	}
	if receiptMatches(receiptSegments("printf 'npm test && cargo test'"), claim) {
		t.Fatal("assert failed: receiptMatches(receiptSegments(\"printf 'npm test && cargo test'\"), claim)")
	}
	if !receiptMatches(receiptSegments("test file\\ name"), receiptSegments("test \"file name\"")) {
		t.Fatal("assert failed: !receiptMatches(receiptSegments(\"test file\\\\ name\"), receiptSegments(\"test \\\"file name\\\"\"))")
	}
	if !receiptFence("\t```json  \r", "```json") {
		t.Fatal("assert failed: !receiptFence(\"\\t```json  \\r\", \"```json\")")
	}
	if receiptFence("  ```json extra", "```json") {
		t.Fatal("assert failed: receiptFence(\"  ```json extra\", \"```json\")")
	}
}
