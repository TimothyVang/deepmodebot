package dmb

import (
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_WorkerGate_WorkerGateNormalizesOwnershipGlobsAndProtectsScratchControls(t *testing.T) {
	globs, err := workerGlobs([]string{"src/**/a?.rs", " docs\\ "})
	if err != nil {
		t.Fatal(err)
	}
	if !workerOwns("src/a1.rs", globs) {
		t.Fatal("assert failed: !workerOwns(\"src/a1.rs\", globs)")
	}
	if !workerOwns("src/sub/a2.rs", globs) {
		t.Fatal("assert failed: !workerOwns(\"src/sub/a2.rs\", globs)")
	}
	if !workerOwns("docs/readme.md", globs) {
		t.Fatal("assert failed: !workerOwns(\"docs/readme.md\", globs)")
	}
	if workerOwns("docs-other/readme.md", globs) {
		t.Fatal("assert failed: workerOwns(\"docs-other/readme.md\", globs)")
	}
	if workerOwns("src/sub/aa1.rs", globs) {
		t.Fatal("assert failed: workerOwns(\"src/sub/aa1.rs\", globs)")
	}
	if rt.Try(workerGlobs([]string{"../other"})).Err == nil {
		t.Fatal("assert failed: rt.Try(workerGlobs([]string{\"../other\"})).Err == nil")
	}
	if rt.Try(workerSlicePath("/repo", "../bad")).Err == nil {
		t.Fatal("assert failed: rt.Try(workerSlicePath(\"/repo\", \"../bad\")).Err == nil")
	}
	for _, path := range []string{".scratch/slices/w1.json", "./.scratch/slices/", ".scratch/dmb-ci-cache.kv", ".scratch/ui-gate/check.json", ".scratch/spec-rubric/spec.db", ".scratch/code-quality/receipt.json", ".scratch/f2p/run.json", ".scratch/reward-guard/demo.db", ".scratch/sim/state.json", ".scratch/deepmode-memory.db", ".scratch/deepmode-memory.db-wal", ".scratch/deepmode-memory.db-shm"} {
		if !workerProtected(path) {
			t.Fatal("assert failed: !workerProtected(path)")
		}
	}
	if !(workerScratch(".scratch/notes.txt") && !workerProtected(".scratch/notes.txt")) {
		t.Fatal("assert failed: !(workerScratch(\".scratch/notes.txt\") && !workerProtected(\".scratch/notes.txt\"))")
	}
}

func Test_WorkerGate_WorkerGateChecksShellMaskingTerminalPositionsDryRunsAndStalePasses(t *testing.T) {
	ok := WorkerEvent{Command: "pytest", Exit: new(int64(0))}
	for _, cmd := range []string{"pytest || true", "pytest ; true", "pytest | cat", "pytest & true", "pytest &"} {
		if !strings.HasPrefix(rt.Or(workerClaim([]WorkerEvent{WorkerEvent{Command: cmd, Exit: new(int64(0))}}, "pytest", 0), ""), "receipt-exit-masked") {
			t.Fatal("assert failed: !strings.HasPrefix(rt.Or(workerClaim([]WorkerEvent{WorkerEvent{Command: cmd, Exit: new(int64(0))}}, \"pytest\", 0), \"\"), \"receipt-exit-masked\")")
		}
	}
	for _, cmd2 := range []string{"pytest 2>&1", "pytest &> out.log", "set -o pipefail && pytest | cat", "env FOO=x pytest # comment"} {
		if workerClaim([]WorkerEvent{WorkerEvent{Command: cmd2, Exit: new(int64(0))}}, "pytest", 0) != nil {
			t.Fatal("assert failed: workerClaim([]WorkerEvent{WorkerEvent{Command: cmd2, Exit: new(int64(0))}}, \"pytest\", 0) != nil")
		}
	}
	for _, cmd3 := range []string{"pytest --co", "pytest -V", "pytest --no-run"} {
		if !strings.HasPrefix(rt.Or(workerClaim([]WorkerEvent{WorkerEvent{Command: cmd3, Exit: new(int64(0))}}, "pytest", 0), ""), "receipt-check-not-run") {
			t.Fatal("assert failed: !strings.HasPrefix(rt.Or(workerClaim([]WorkerEvent{WorkerEvent{Command: cmd3, Exit: new(int64(0))}}, \"pytest\", 0), \"\"), \"receipt-check-not-run\")")
		}
	}
	if !strings.HasPrefix(rt.Or(workerClaim([]WorkerEvent{WorkerEvent{Command: "pytest && echo ok", Exit: new(int64(0))}}, "pytest", 0), ""), "receipt-check-non-terminal") {
		t.Fatal("assert failed: !strings.HasPrefix(rt.Or(workerClaim([]WorkerEvent{WorkerEvent{Command: \"pytest && echo ok\", Exit: new(int64(0))}}, \"pytest\", 0), \"\"), \"receipt-check-non-terminal\")")
	}
	if !strings.HasPrefix(rt.Or(workerClaim([]WorkerEvent{WorkerEvent{Command: "pytest"}}, "pytest", 0), ""), "receipt-exit-unknown") {
		t.Fatal("assert failed: !strings.HasPrefix(rt.Or(workerClaim([]WorkerEvent{WorkerEvent{Command: \"pytest\"}}, \"pytest\", 0), \"\"), \"receipt-exit-unknown\")")
	}
	if !strings.HasPrefix(rt.Or(workerClaim([]WorkerEvent{ok, WorkerEvent{Command: "pytest", Exit: new(int64(1))}}, "pytest", 0), ""), "receipt-exit-mismatch") {
		t.Fatal("assert failed: !strings.HasPrefix(rt.Or(workerClaim([]WorkerEvent{ok, WorkerEvent{Command: \"pytest\", Exit: new(int64(1))}}, \"pytest\", 0), \"\"), \"receipt-exit-mismatch\")")
	}
	if workerClaim([]WorkerEvent{WorkerEvent{Command: "py -3.12 -B -m pytest ./src", Exit: new(int64(0))}}, "python -m pytest src", 0) != nil {
		t.Fatal("assert failed: workerClaim([]WorkerEvent{WorkerEvent{Command: \"py -3.12 -B -m pytest ./src\", Exit: new(int64(0))}}, \"python -m pytest src\", 0) != nil")
	}
}

func Test_WorkerGate_WorkerGateCorrelatesOMPClaudeAndAntigravityResultsWithoutAssumingSuccess(t *testing.T) {
	omp := "{\"type\":\"message\",\"message\":{\"role\":\"assistant\",\"content\":[{\"type\":\"toolCall\",\"name\":\"bash\",\"id\":\"c1\",\"arguments\":{\"command\":\"cargo test\"}}]}}\n"
	result := `{"type":"message","message":{"role":"toolResult","toolCallId":"c1","isError":false,"details":{"exitCode":0},"content":"ok"}}`
	trace, err := workerTranscript(omp+result, "auto")
	if err != nil {
		t.Fatal(err)
	}
	if !(len(trace) == 1 && rt.Equal(trace[0].Exit, new(int64(0)))) {
		t.Fatal("assert failed: !(len(trace) == 1 && rt.Equal(trace[0].Exit, new(int64(0))))")
	}
	claude := "{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"tool_use\",\"name\":\"Bash\",\"id\":\"c1\",\"input\":{\"command\":\"pytest\",\"run_in_background\":true}}]}}\n"
	reply := `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"c1","is_error":false}]}}`
	bg, err := workerTranscript(claude+reply, "auto")
	if err != nil {
		t.Fatal(err)
	}
	if !(len(bg) == 1 && bg[0].Exit == nil) {
		t.Fatal("assert failed: !(len(bg) == 1 && bg[0].Exit == nil)")
	}
	ag := "{\"tool_calls\":[{\"name\":\"run_command\",\"args\":{\"CommandLine\":\"pytest\"}}]}\n{\"content\":\"Command exited with code 1.\\nCommand output:\\nfailed\"}"
	failed, err := workerTranscript(ag, "auto")
	if err != nil {
		t.Fatal(err)
	}
	if !(len(failed) == 1 && rt.Equal(failed[0].Exit, new(int64(1))) && failed[0].Digest == workerDigest("failed")) {
		t.Fatal("assert failed: !(len(failed) == 1 && rt.Equal(failed[0].Exit, new(int64(1))) && failed[0].Digest == workerDigest(\"failed\"))")
	}
	if rt.Try(workerTranscript(`{"type":"session","step_index":0}`, "auto")).Err == nil {
		t.Fatal("assert failed: rt.Try(workerTranscript(`{\"type\":\"session\",\"step_index\":0}`, \"auto\")).Err == nil")
	}
}

func Test_WorkerGate_WorkerGateRejectsAmbiguousReceiptsVerifiesDeferralsAndReportsUnresolvedLoops(t *testing.T) {
	fence := "```json\n{\"status\":\"DONE\",\"files_touched\":[\"src/lib.rs\"],\"checks_ran\":[],\"deferred_to_build_owner\":true}\n```"
	if rt.Try(workerExtract(fence+"\n"+fence)).Err == nil {
		t.Fatal("assert failed: rt.Try(workerExtract(fence + \"\\n\" + fence)).Err == nil")
	}
	doc, err := workerExtract("notes\n" + fence)
	if err != nil {
		t.Fatal(err)
	}
	manifest := WorkerSlice{WorkerID: "w", OwnedGlobs: []string{"src"}, BuildOwner: false, SchemaVersion: 1}
	ok := workerVerify(doc, new(rt.Clone(manifest)), []string{"src/lib.rs"}, nil, true)
	v, _ := ok.Get("ok")
	if !rt.Equal(v.AsBool(), new(true)) {
		t.Fatal("assert failed: !rt.Equal(v.AsBool(), new(true))")
	}
	bad := workerVerify(doc, nil, []string{"src/lib.rs"}, nil, true)
	v2, _ := bad.Get("ok")
	if !rt.Equal(v2.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v2.AsBool(), new(false))")
	}
	failed := WorkerEvent{Command: "pytest", Exit: new(int64(1)), Digest: workerDigest("failed in 20ms")}
	if failed.Digest != workerDigest("failed in 25ms") {
		t.Fatal("assert failed: failed.Digest != workerDigest(\"failed in 25ms\")")
	}
	events := []WorkerEvent{failed, failed, failed}
	issues := workerVerify(doc, new(rt.Clone(manifest)), []string{"other"}, new(slices.Clone(events)), true)
	if len(rulesRows(issues, "violations")) != 4 {
		t.Fatal("assert failed: len(rulesRows(issues, \"violations\")) != 4")
	}
	events = append(events, WorkerEvent{Command: "pytest", Exit: new(int64(0))})
	resolved := workerVerify(doc, new(rt.Clone(manifest)), []string{"src/lib.rs"}, new(events), true)
	if !(len(rulesRows(resolved, "violations")) == 0 && len(rulesRows(resolved, "warnings")) == 1) {
		t.Fatal("assert failed: !(len(rulesRows(resolved, \"violations\")) == 0 && len(rulesRows(resolved, \"warnings\")) == 1)")
	}
}
