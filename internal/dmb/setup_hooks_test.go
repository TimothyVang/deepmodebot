package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_SetupHooks_SetupSeedsSIMOnceAndRespectsRuleApprovalWithoutWritingTheProposedFile(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.TestProcess()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	root := "/repo"
	if err := h.Fs.MakeDirAll(root); err != nil {
		t.Fatal(err)
	}
	v, err := setupSim(h, root)
	if err != nil {
		t.Fatal(err)
	}
	if !v {
		t.Fatal("assert failed: !v")
	}
	path := nativeJoin(root, simRel)
	v2, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != prettyJSON(simJSON(simEmpty(jsonx.Value{})))+"\n" {
		t.Fatal("assert failed: v2 != prettyJSON(simJSON(simEmpty(jsonx.Value{}))) + \"\\n\"")
	}
	if err := h.Fs.WriteText(path, "existing"); err != nil {
		t.Fatal(err)
	}
	v3, err := setupSim(h, root)
	if err != nil {
		t.Fatal(err)
	}
	if v3 {
		t.Fatal("assert failed: v3")
	}
	v4, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "existing" {
		t.Fatal("assert failed: v4 != \"existing\"")
	}
	v5, err := setupRuleWrite(h, root, false, "AGENTS.md", "current")
	if err != nil {
		t.Fatal(err)
	}
	if v5 != "" {
		t.Fatal("assert failed: v5 != \"\"")
	}
	note, err := setupRuleWrite(h, root, true, "AGENTS.md", "edit")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(note, "ledger.json is missing") {
		t.Fatal("assert failed: !strings.Contains(note, \"ledger.json is missing\")")
	}
	v6, err := h.Fs.ReadText(nativeJoin(root, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if v6 != "current" {
		t.Fatal("assert failed: v6 != \"current\"")
	}
}

func Test_SetupHooks_SetupLeavesCustomPreCommitHooksAndManagedHooksAloneWhenAnotherManagerExists(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.TestProcess()
	root := "/repo"
	if err := h.Fs.MakeDirAll(root); err != nil {
		t.Fatal(err)
	}
	v, err := setupInstallHooks(h, root)
	if err != nil {
		t.Fatal(err)
	}
	if v != nil {
		t.Fatal("assert failed: v != nil")
	}
	dir := nativeJoin(root, ".git/hooks")
	if err := h.Fs.MakeDirAll(dir); err != nil {
		t.Fatal(err)
	}
	path := nativeJoin(dir, "pre-commit")
	if err := h.Fs.WriteText(path, "custom"); err != nil {
		t.Fatal(err)
	}
	v2, err := setupInstallHooks(h, root)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v2, new("skipped .git/hooks/pre-commit (custom hook already exists)")) {
		t.Fatal("assert failed: !rt.Equal(v2, new(\"skipped .git/hooks/pre-commit (custom hook already exists)\"))")
	}
	v3, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "custom" {
		t.Fatal("assert failed: v3 != \"custom\"")
	}
	if err := h.Fs.MakeDirAll(nativeJoin(root, ".husky")); err != nil {
		t.Fatal(err)
	}
	v4, err := setupInstallHooks(h, root)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v4, new("skipped pre-commit hook (existing hook manager detected)")) {
		t.Fatal("assert failed: !rt.Equal(v4, new(\"skipped pre-commit hook (existing hook manager detected)\"))")
	}
	v5, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if v5 != "custom" {
		t.Fatal("assert failed: v5 != \"custom\"")
	}
	if !strings.HasSuffix(setupHookScript(), "rules_check\nui_check\nexec dmb gate slop --root . --staged\n") {
		t.Fatal("assert failed: !strings.HasSuffix(setupHookScript(), \"rules_check\\nui_check\\nexec dmb gate slop --root . --staged\\n\")")
	}
}

func Test_SetupHooks_SetupBootstrapScanDistinguishesUnconfiguredTestsFromSourceAndIgnoresBuildOutput(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := "/repo"
	for _, dir := range []string{"tests/nested", "vendor", "target", "src"} {
		if err := h.Fs.MakeDirAll(nativeJoin(root, dir)); err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range []string{"vendor/test_skip.py", "target/main.rs", "tests/nested/readme.md"} {
		if err := h.Fs.WriteText(nativeJoin(root, rel), ""); err != nil {
			t.Fatal(err)
		}
	}
	before, ignored := setupSourceCounts(h, root)
	if !(before == 0 && ignored == 0) {
		t.Fatal("assert failed: !(before == 0 && ignored == 0)")
	}
	for _, rel2 := range []string{"tests/nested/main.rs", "src/main.rs", "src/TEST_thing.PY", "src/page.Spec.tsx", "src/latest.js", "src/foo_test.go"} {
		if err := h.Fs.WriteText(nativeJoin(root, rel2), ""); err != nil {
			t.Fatal(err)
		}
	}
	source, tests := setupSourceCounts(h, root)
	if !(source == 6 && tests == 4) {
		t.Fatal("assert failed: !(source == 6 && tests == 4)")
	}
	for _, rel3 := range []string{"src/latest.blood", "src/db_test.blood", "src/db_tests.blood", "tests/nested/main.blood"} {
		if err := h.Fs.WriteText(nativeJoin(root, rel3), ""); err != nil {
			t.Fatal(err)
		}
	}
	total, testFiles := setupSourceCounts(h, root)
	if !(total == 10 && testFiles == 7) {
		t.Fatal("assert failed: !(total == 10 && testFiles == 7)")
	}
}
