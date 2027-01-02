package dmb

import (
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_TraceAudit_TraceReceiptsUseOnlyTheLastValidChecksArrayAndSignedNumericExitCodes(t *testing.T) {
	earlier := "```json\n{\"checks_ran\":[{\"cmd\":\"obsolete\",\"exit_code\":1}]}\n```"
	checks := `{"checks_ran":[{"cmd":"cargo test","exit_code":0},{"cmd":"bad","exit_code":true},{"cmd":"   ","exit_code":0},{"cmd":"missing"},{"cmd":"lint","exit_code":-1}]}`
	later := "  ```json \r\n" + checks + "\r\n  ```\r\n```json\nnot JSON\n```\n```json\n{}\n```"
	claims := traceReceiptChecks([]string{earlier, later})
	if len(claims) != 2 {
		t.Fatal("assert failed: len(claims) != 2")
	}
	if !(claims[0].Cmd == "cargo test" && claims[0].ExitCode == 0) {
		t.Fatal("assert failed: !(claims[0].Cmd == \"cargo test\" && claims[0].ExitCode == 0)")
	}
	if !(claims[1].Cmd == "lint" && claims[1].ExitCode == -1) {
		t.Fatal("assert failed: !(claims[1].Cmd == \"lint\" && claims[1].ExitCode == -1)")
	}
	if len(traceReceiptChecks([]string{earlier, "```json\n{\"checks_ran\":[]}\n```"})) != 0 {
		t.Fatal("assert failed: len(traceReceiptChecks([]string{earlier, \"```json\\n{\\\"checks_ran\\\":[]}\\n```\"})) != 0")
	}
	if traceReceiptCode(4294967295) != -1 {
		t.Fatal("assert failed: traceReceiptCode(4294967295) != -1")
	}
}

func Test_TraceAudit_TraceClaimsNeedADirectUnmaskedObservationOfTheClaimedExitCode(t *testing.T) {
	check := ReceiptCheck{Cmd: "pytest tests/test_a.py", ExitCode: 0}
	event := TraceEvent{Command: "cargo test", Tool: "bash", ExitCode: new(int32(0)), OutputHash: nil, Index: 0}
	if !strings.HasPrefix(rt.Or(traceClaimIssue([]TraceEvent{event}, check), ""), "receipt-check-not-run:") {
		t.Fatal("assert failed: !strings.HasPrefix(rt.Or(traceClaimIssue([]TraceEvent{event}, check), \"\"), \"receipt-check-not-run:\")")
	}
	for _, masked := range []string{"pytest tests/test_a.py || true", "pytest tests/test_a.py ; true", "pytest tests/test_a.py ; echo ok", "pytest tests/test_a.py | cat"} {
		event.Command = masked
		if traceClaimIssue([]TraceEvent{event}, check) == nil {
			t.Fatal("assert failed: traceClaimIssue([]TraceEvent{event}, check) == nil")
		}
	}
	event.Command = "pytest tests/test_a.py && cargo test"
	if !strings.HasPrefix(rt.Or(traceClaimIssue([]TraceEvent{event}, check), ""), "receipt-exit-unverified:") {
		t.Fatal("assert failed: !strings.HasPrefix(rt.Or(traceClaimIssue([]TraceEvent{event}, check), \"\"), \"receipt-exit-unverified:\")")
	}
	event.Command = check.Cmd
	event.ExitCode = nil
	if !strings.HasPrefix(rt.Or(traceClaimIssue([]TraceEvent{event}, check), ""), "receipt-exit-unknown:") {
		t.Fatal("assert failed: !strings.HasPrefix(rt.Or(traceClaimIssue([]TraceEvent{event}, check), \"\"), \"receipt-exit-unknown:\")")
	}
	event.ExitCode = new(int32(2))
	if !strings.HasSuffix(rt.Or(traceClaimIssue([]TraceEvent{event}, check), ""), "claimed 0 saw 2") {
		t.Fatal("assert failed: !strings.HasSuffix(rt.Or(traceClaimIssue([]TraceEvent{event}, check), \"\"), \"claimed 0 saw 2\")")
	}
	first := event
	event.ExitCode = new(int32(0))
	if traceClaimIssue([]TraceEvent{event, first}, check) != nil {
		t.Fatal("assert failed: traceClaimIssue([]TraceEvent{event, first}, check) != nil")
	}
}

func Test_TraceAudit_TraceLoopsSeparateOutputHashesAndResolveOnlyAfterAnUnmaskedSuccess(t *testing.T) {
	var events []TraceEvent
	for i := range 10 {
		var cmd string
		if i == 6 {
			cmd = "cargo test || true"
		} else {
			cmd = "cargo  test"
		}
		var code int32
		if i == 6 || i == 8 {
			code = 0
		} else {
			code = 1
		}
		var hash string
		if i%2 == 0 {
			hash = "even"
		} else {
			hash = "odd"
		}
		events = append(events, TraceEvent{Command: cmd, Tool: "bash", ExitCode: new(code), OutputHash: new(hash), Index: i})
	}
	pending := traceFindLoops(slices.Clone(events[0:8]), 3)
	if !(len(pending) == 2 && !pending[0].Resolved && !pending[1].Resolved) {
		t.Fatal("assert failed: !(len(pending) == 2 && !pending[0].Resolved && !pending[1].Resolved)")
	}
	loops := traceFindLoops(events, 3)
	if !(len(loops) == 2 && loops[0].Resolved && loops[1].Resolved) {
		t.Fatal("assert failed: !(len(loops) == 2 && loops[0].Resolved && loops[1].Resolved)")
	}
	if !(loops[0].FirstIndex == 0 && loops[0].LastIndex == 4 && loops[0].Failures == 3) {
		t.Fatal("assert failed: !(loops[0].FirstIndex == 0 && loops[0].LastIndex == 4 && loops[0].Failures == 3)")
	}
	if !(loops[1].FirstIndex == 1 && loops[1].LastIndex == 7 && loops[1].Failures == 4) {
		t.Fatal("assert failed: !(loops[1].FirstIndex == 1 && loops[1].LastIndex == 7 && loops[1].Failures == 4)")
	}
	report := traceSummary(ParsedTranscript{Format: "omp", Events: events, AssistantTexts: []string{}})
	if orderedJSON(report) != `{"events":10,"format":"omp","loops":2,"unmatched_claims":0,"unresolved_loops":0}` {
		t.Fatal("assert failed: orderedJSON(report) != `{\"events\":10,\"format\":\"omp\",\"loops\":2,\"unmatched_claims\":0,\"unresolved_loops\":0}`")
	}
}

func Test_TraceAudit_TraceAuditCLIDistinguishesBadArgumentsFromUnreadableOrMalformedTranscripts(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Stdio = sys.NullStdio()
	v, err := traceAuditCLI(h, []string{})
	if err != nil {
		t.Fatal(err)
	}
	if v != 2 {
		t.Fatal("assert failed: v != 2")
	}
	v2, err := traceAuditCLI(h, []string{"--help"})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 0 {
		t.Fatal("assert failed: v2 != 0")
	}
	v3, err := traceAuditCLI(h, []string{"--format"})
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 2 {
		t.Fatal("assert failed: v3 != 2")
	}
	v4, err := traceAuditCLI(h, []string{"--json"})
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 2 {
		t.Fatal("assert failed: v4 != 2")
	}
	v5, err := traceAuditCLI(h, []string{"file", "extra"})
	if err != nil {
		t.Fatal(err)
	}
	if v5 != 2 {
		t.Fatal("assert failed: v5 != 2")
	}
	v6, err := traceAuditCLI(h, []string{"/missing"})
	if err != nil {
		t.Fatal(err)
	}
	if v6 != 1 {
		t.Fatal("assert failed: v6 != 1")
	}
	if err := h.Fs.WriteText("/bad", "not JSON"); err != nil {
		t.Fatal(err)
	}
	v7, err := traceAuditCLI(h, []string{"--format", "omp", "/bad"})
	if err != nil {
		t.Fatal(err)
	}
	if v7 != 1 {
		t.Fatal("assert failed: v7 != 1")
	}
}

func Test_TraceAudit_TraceAuditJoinsASyntheticTranscriptToItsFinalReceiptWithoutRunningCommands(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Stdio = sys.NullStdio()
	rows := []string{`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"one","name":"Bash","input":{"command":"cargo test"}}]}}`, `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"one","is_error":true,"content":"Exit code 4\nfailed"}]}}`, "{\"type\":\"assistant\",\"message\":{\"content\":\"```json\\n{\\\"checks_ran\\\":[{\\\"cmd\\\":\\\"cargo test\\\",\\\"exit_code\\\":0}]}\\n```\"}}"}
	if err := h.Fs.WriteText("/example", strings.Join(rows, "\n")); err != nil {
		t.Fatal(err)
	}
	result, err := traceFindings(h, "/example", "auto")
	if err != nil {
		t.Fatal(err)
	}
	if orderedJSON(result) != `{"events":1,"format":"claude","loops":0,"unmatched_claims":1,"unresolved_loops":0}` {
		t.Fatal("assert failed: orderedJSON(result) != `{\"events\":1,\"format\":\"claude\",\"loops\":0,\"unmatched_claims\":1,\"unresolved_loops\":0}`")
	}
	v, err := traceAuditCLI(h, []string{"--format", "claude", "/example", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if v != 0 {
		t.Fatal("assert failed: v != 0")
	}
}
