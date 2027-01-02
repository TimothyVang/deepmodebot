package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_GrillSession_GrillRefreshKeepsCompletedPlanAnswersButReopensChangedSeedsAndChecks(t *testing.T) {
	old, err := jsonx.Parse(`{"questions":[{"id":"p","category":"plan","severity":"critical","trigger":"always-plan","prompt":"plan","status":"proven","answer":"yes","receipt":"src.rs:1"},{"id":"s","category":"hardcore","severity":"critical","trigger":"prompt-seed","prompt":"before","status":"failed","answer":"no","receipt":""},{"id":"d","category":"checks","severity":"critical","trigger":"proof-touched","prompt":"diff","status":"blocked","answer":"no","receipt":""}]}`)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := jsonx.Parse(`{"questions":[{"id":"p","status":"open"},{"id":"s","trigger":"prompt-seed","prompt":"after","status":"open"},{"id":"d","status":"open"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	questions := rulesRows(fresh, "questions")
	grillRestore(old, &questions)
	if boardDisplay(questions[0], "receipt", "") != "src.rs:1" {
		t.Fatal("assert failed: boardDisplay(questions[0], \"receipt\", \"\") != \"src.rs:1\"")
	}
	if boardDisplay(questions[1], "status", "") != "open" {
		t.Fatal("assert failed: boardDisplay(questions[1], \"status\", \"\") != \"open\"")
	}
	if boardDisplay(questions[2], "status", "") != "open" {
		t.Fatal("assert failed: boardDisplay(questions[2], \"status\", \"\") != \"open\"")
	}
}

func Test_GrillSession_GrillSieveRequiresAConcreteTriggerAndAReceiptInsideTheRoot(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/file.rs", "a\nb\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/outside.rs", "c"); err != nil {
		t.Fatal(err)
	}
	rows, err := jsonx.Parse(`{"items":[{"location":"file.rs:2","message":"ok"},{"file":"file.rs:3","detail":"too far"},{"receipt":"../outside.rs:1","trigger":"escape"},{"file":"file.rs"},{"file":"file.rs","trigger":"whole file"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	out, err := grillSieve(h, "/repo", rulesRows(rows, "items"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rulesRows(out, "kept")) != 2 {
		t.Fatal("assert failed: len(rulesRows(out, \"kept\")) != 2")
	}
	if len(rulesRows(out, "dropped")) != 3 {
		t.Fatal("assert failed: len(rulesRows(out, \"dropped\")) != 3")
	}
	if !grillValidReceipt(h, "cmd:cargo test -> exit 0", nil) {
		t.Fatal("assert failed: !grillValidReceipt(h, \"cmd:cargo test -> exit 0\", nil)")
	}
	if !grillValidReceipt(h, "https://example.org/test", nil) {
		t.Fatal("assert failed: !grillValidReceipt(h, \"https://example.org/test\", nil)")
	}
	if grillValidReceipt(h, "file.rs", nil) {
		t.Fatal("assert failed: grillValidReceipt(h, \"file.rs\", nil)")
	}
	if !grillValidReceipt(h, "file.rs:2", nil) {
		t.Fatal("assert failed: !grillValidReceipt(h, \"file.rs:2\", nil)")
	}
	if grillValidReceipt(h, "etc.py:1", nil) {
		t.Fatal("assert failed: grillValidReceipt(h, \"etc.py:1\", nil)")
	}
}

func Test_GrillSession_GrillAnswerPersistsProofRejectsCriticalWaiversAndVerdictRechecksReceipts(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.TestProcess()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	dir, err := grillScratch(h, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	state := `{"root":"/repo","questions":[{"severity":"critical","id":"ui-touched","status":"na"},{"id":"note"}]}`
	if err := proofWrite(h, nativeJoin(dir, "grill.json"), "/repo", state); err != nil {
		t.Fatal(err)
	}
	blocked, err := jsonx.Parse(`{"questions":[{"id":"a","status":"blocked"},{"id":"b","status":"failed"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := grillVerdict(h, blocked, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v, "verdict", "") != "BLOCKED" {
		t.Fatal("assert failed: boardDisplay(v, \"verdict\", \"\") != \"BLOCKED\"")
	}
	v2, err := jsonx.Parse(state)
	if err != nil {
		t.Fatal(err)
	}
	v3, err := grillVerdict(h, v2, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v3, "verdict", "") != "NEEDS_WORK" {
		t.Fatal("assert failed: boardDisplay(v3, \"verdict\", \"\") != \"NEEDS_WORK\"")
	}
	if rt.Try(grillAnswer(h, dir, "ui-touched", "na", rt.Tuple2[string, string]{A: "not relevant", B: ""})).Err == nil {
		t.Fatal("assert failed: rt.Try(grillAnswer(h, dir, \"ui-touched\", \"na\", rt.Tuple2[string, string]{A: \"not relevant\", B: \"\"})).Err == nil")
	}
	if rt.Try(grillAnswer(h, dir, "ui-touched", "proven", rt.Tuple2[string, string]{A: "tested", B: "proof.md:2"})).Err == nil {
		t.Fatal("assert failed: rt.Try(grillAnswer(h, dir, \"ui-touched\", \"proven\", rt.Tuple2[string, string]{A: \"tested\", B: \"proof.md:2\"})).Err == nil")
	}
	if err := h.Fs.WriteText("/repo/proof.md", "a\nb"); err != nil {
		t.Fatal(err)
	}
	if _, err := grillAnswer(h, dir, "ui-touched", "proven", rt.Tuple2[string, string]{A: "tested", B: "proof.md:2"}); err != nil {
		t.Fatal(err)
	}
	root, _, data, err := grillLoad(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	v4, err := grillVerdict(h, data, new(root), false)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v4, "verdict", "") != "PASS" {
		t.Fatal("assert failed: boardDisplay(v4, \"verdict\", \"\") != \"PASS\"")
	}
	if err := h.Fs.WriteText("/repo/proof.md", "a"); err != nil {
		t.Fatal(err)
	}
	result, err := grillVerdict(h, data, new(root), false)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(result, "verdict", "") != "NEEDS_WORK" {
		t.Fatal("assert failed: boardDisplay(result, \"verdict\", \"\") != \"NEEDS_WORK\"")
	}
	if len(rulesRows(result, "missing_receipts")) != 1 {
		t.Fatal("assert failed: len(rulesRows(result, \"missing_receipts\")) != 1")
	}
}

func Test_GrillSession_GrillChecksRejectAStaleDigestUnlessExplicitlyAllowed(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.TestProcess()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	data, err := jsonx.Parse(`{"tree_digest":"old","phase":"checks","questions":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	verdict, err := grillVerdict(h, data, new("/repo"), false)
	if err != nil {
		t.Fatal(err)
	}
	if !mcpBool(verdict, "stale_tree") {
		t.Fatal("assert failed: !mcpBool(verdict, \"stale_tree\")")
	}
	if boardDisplay(verdict, "verdict", "") != "NEEDS_WORK" {
		t.Fatal("assert failed: boardDisplay(verdict, \"verdict\", \"\") != \"NEEDS_WORK\"")
	}
	bypass, err := grillVerdict(h, data, new("/repo"), true)
	if err != nil {
		t.Fatal(err)
	}
	if mcpBool(bypass, "stale_tree") {
		t.Fatal("assert failed: mcpBool(bypass, \"stale_tree\")")
	}
	if boardDisplay(bypass, "verdict", "") != "PASS" {
		t.Fatal("assert failed: boardDisplay(bypass, \"verdict\", \"\") != \"PASS\"")
	}
}
