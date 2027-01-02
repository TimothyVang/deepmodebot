package dmb

import (
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ProofDag_ClaimDAGReportsUnknownDependenciesCyclesAndPrematureProofClaims(t *testing.T) {
	nodes := []DagNode{DagNode{ID: "a", Statement: "A", DependsOn: []string{"b", "missing"}, Status: "proved_single"}, DagNode{ID: "b", Statement: "B", DependsOn: []string{"a"}, Status: "sorry_stub"}, DagNode{ID: "c", Statement: "C", Status: "falsified"}}
	dag, err := dagInit("demo", "Goal", nodes)
	if err != nil {
		t.Fatal(err)
	}
	result := dagSummary(dag)
	if !(!result.TheoremProved && len(result.ReadyLeaves) == 0) {
		t.Fatal("assert failed: !(!result.TheoremProved && len(result.ReadyLeaves) == 0)")
	}
	if !(slices.Contains(result.PendingDualAudit, "a") && slices.Contains(result.SorryStubs, "b") && slices.Contains(result.Falsified, "c")) {
		t.Fatal("assert failed: !(slices.Contains(result.PendingDualAudit, \"a\") && slices.Contains(result.SorryStubs, \"b\") && slices.Contains(result.Falsified, \"c\"))")
	}
	if len(result.Errors) != 4 {
		t.Fatal("assert failed: len(result.Errors) != 4")
	}
	if result.Errors[0] != "dependency cycle detected: 'b' -> 'a'" {
		t.Fatal("assert failed: result.Errors[0] != \"dependency cycle detected: 'b' -> 'a'\"")
	}
	if result.Errors[1] != "node 'a' depends on unknown node 'missing'" {
		t.Fatal("assert failed: result.Errors[1] != \"node 'a' depends on unknown node 'missing'\"")
	}
	if !(strings.Contains(result.Errors[2], "non-empty receipt") && strings.Contains(result.Errors[3], "while dependency 'b'")) {
		t.Fatal("assert failed: !(strings.Contains(result.Errors[2], \"non-empty receipt\") && strings.Contains(result.Errors[3], \"while dependency 'b'\"))")
	}
}

func Test_ProofDag_ClaimDAGTracksIndependentlyAuditedAndKernelVerifiedClaims(t *testing.T) {
	nodes := []DagNode{DagNode{ID: "b", Statement: "B", DependsOn: []string{"a"}, Status: "sorry_stub"}, DagNode{
		ID:        " a ",
		Statement: " ",
		Auditors:  []string{" Reviewer ", "REVIEWER", ""},
		Status:    "proved_single",
		Receipt:   " signed ",
	}}
	dag, err := dagInit("demo", "Goal", nodes)
	if err != nil {
		t.Fatal(err)
	}
	if len(dagSummary(dag).ReadyLeaves) != 0 {
		t.Fatal("assert failed: len(dagSummary(dag).ReadyLeaves) != 0")
	}
	opts, err := dagParse([]string{"update", "--node", "a", "--root", "/repo", "--slug", "demo", "--status", "proved_dual_verified", "--auditor", "reviewer"})
	if err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(dagUpdate(&dag, opts, "a", "proved_dual_verified")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(dagUpdate(&dag, opts, \"a\", \"proved_dual_verified\")).Err == nil")
	}
	opts.Flags.Insert("--auditor", "Second")
	if err := dagUpdate(&dag, opts, "a", "proved_dual_verified"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(dagSummary(dag).ReadyLeaves, "b") {
		t.Fatal("assert failed: !slices.Contains(dagSummary(dag).ReadyLeaves, \"b\")")
	}
	opts.Flags.Insert("--receipt", "Lean")
	if err := dagUpdate(&dag, opts, "b", "kernel_verified"); err != nil {
		t.Fatal(err)
	}
	summary := dagSummary(dag)
	if !summary.TheoremProved {
		t.Fatal("assert failed: !summary.TheoremProved")
	}
	ledger := dagRender(dag, summary)
	if !(strings.Contains(ledger, "THEOREM_PROVED") && strings.Contains(ledger, "Reviewer, Second | `signed` | a |")) {
		t.Fatal("assert failed: !(strings.Contains(ledger, \"THEOREM_PROVED\") && strings.Contains(ledger, \"Reviewer, Second | `signed` | a |\"))")
	}
	restored, err := jsonx.Decode[ClaimDag](dagEncode(dag))
	if err != nil {
		t.Fatal(err)
	}
	if !dagSummary(restored).TheoremProved {
		t.Fatal("assert failed: !dagSummary(restored).TheoremProved")
	}
}

func Test_ProofDag_ClaimDAGCLIKeepsRejectedUpdatesOutOfBothPersistedFiles(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Stdio = sys.NullStdio()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/nodes.json", `[{"id":"a","statement":"demo"}]`); err != nil {
		t.Fatal(err)
	}
	init, err := dagParse([]string{"init", "--root", "/repo", "--slug", "demo", "--goal", "Example", "--nodes-json", "/repo/nodes.json", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	summary, path, ledger, err := dagRun(h, init)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(summary.ReadyLeaves, "a") {
		t.Fatal("assert failed: !slices.Contains(summary.ReadyLeaves, \"a\")")
	}
	result, err := jsonx.Parse(dagOutput(init, summary, path, ledger))
	if err != nil {
		t.Fatal(err)
	}
	if !(boardDisplay(result, "dag_path", "") == path && boardDisplay(result, "ledger_path", "") == ledger) {
		t.Fatal("assert failed: !(boardDisplay(result, \"dag_path\", \"\") == path && boardDisplay(result, \"ledger_path\", \"\") == ledger)")
	}
	saved, err := dagRead(h, path)
	if err != nil {
		t.Fatal(err)
	}
	markdown, err := dagRead(h, ledger)
	if err != nil {
		t.Fatal(err)
	}
	strict := []string{"status", "--root", "/repo", "--slug", "demo", "--strict"}
	v, err := proofDagCLI(h, strict)
	if err != nil {
		t.Fatal(err)
	}
	if v != 2 {
		t.Fatal("assert failed: v != 2")
	}
	v2, err := proofDagCLI(h, []string{"update", "--root", "/repo", "--slug", "demo", "--node", "a", "--status", "open", "--depends-on", "a"})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 2 {
		t.Fatal("assert failed: v2 != 2")
	}
	v3, err := dagRead(h, path)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != saved {
		t.Fatal("assert failed: v3 != saved")
	}
	v4, err := dagRead(h, ledger)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != markdown {
		t.Fatal("assert failed: v4 != markdown")
	}
	v5, err := proofDagCLI(h, []string{"update", "--root", "/repo", "--slug", "demo", "--node", "a", "--status", "kernel_verified", "--receipt", "proof", "--depends-on"})
	if err != nil {
		t.Fatal(err)
	}
	if v5 != 0 {
		t.Fatal("assert failed: v5 != 0")
	}
	v6, err := proofDagCLI(h, strict)
	if err != nil {
		t.Fatal(err)
	}
	if v6 != 0 {
		t.Fatal("assert failed: v6 != 0")
	}
	v7, err := dagRead(h, ledger)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v7, "THEOREM_PROVED") {
		t.Fatal("assert failed: !strings.Contains(v7, \"THEOREM_PROVED\")")
	}
}

func Test_ProofDag_ClaimDAGCLIRejectsUnknownSwitchesAndUnsafeSlugs(t *testing.T) {
	if rt.Try(dagParse([]string{"init", "--strict"})).Err == nil {
		t.Fatal("assert failed: rt.Try(dagParse([]string{\"init\", \"--strict\"})).Err == nil")
	}
	if rt.Try(dagParse([]string{"update", "--node"})).Err == nil {
		t.Fatal("assert failed: rt.Try(dagParse([]string{\"update\", \"--node\"})).Err == nil")
	}
	if rt.Try(dagParse([]string{"status", "--root", "/repo"})).Err == nil {
		t.Fatal("assert failed: rt.Try(dagParse([]string{\"status\", \"--root\", \"/repo\"})).Err == nil")
	}
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	opts, err := dagParse([]string{"init", "--root", "/repo", "--goal", "test", "--slug", "../bad"})
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try3(dagRun(h, opts)).Err == nil {
		t.Fatal("assert failed: rt.Try3(dagRun(h, opts)).Err == nil")
	}
	v, _ := h.Fs.Exists("/repo/.scratch")
	if v {
		t.Fatal("assert failed: v")
	}
}
