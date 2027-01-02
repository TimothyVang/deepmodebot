package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LoopWorkspace_LoopGuardrailHashesSelectToolSectionsAndPackageChecksRatherThanUnrelatedMetadata(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/node_modules"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/node_modules/ruff.toml", "ignored"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/pyproject.toml", `[tool.ruff.lint]
# ignored
select=['F']
[project]
name='old'`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/package.json", `{"version":"0","scripts":{"test":"check"}}`); err != nil {
		t.Fatal(err)
	}
	var skip rt.Set[string]
	before := loopGuardrailState(h, "/repo", skip)
	if before.Len() != 2 {
		t.Fatal("assert failed: before.Len() != 2")
	}
	if err := h.Fs.WriteText("/repo/pyproject.toml", "[tool.ruff.lint]\nselect=['F']\n[project]\nname='new'"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/package.json", `{"version":"1","scripts":{"test":"check"}}`); err != nil {
		t.Fatal(err)
	}
	if len(loopChangedKeys(before, loopGuardrailState(h, "/repo", skip))) != 0 {
		t.Fatal("assert failed: len(loopChangedKeys(before, loopGuardrailState(h, \"/repo\", skip))) != 0")
	}
	if err := h.Fs.WriteText("/repo/ruff.toml", "check"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/package.json", `{"scripts":{"test":"different"}}`); err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(loopChangedKeys(before, loopGuardrailState(h, "/repo", skip)), []string{"package.json#package-json", "ruff.toml"}) {
		t.Fatal("assert failed: !rt.Equal(loopChangedKeys(before, loopGuardrailState(h, \"/repo\", skip)), []string{\"package.json#package-json\", \"ruff.toml\"})")
	}
}

func Test_LoopWorkspace_LoopCacheClearingIsLimitedToProtectedAreasAndSkipsLinkedPaths(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	for _, dir := range []string{"/repo/src/sub/.pytest_cache", "/repo/src/.ruff_cache", "/repo/other/.mypy_cache", "/outside/__pycache__"} {
		if err := h.Fs.MakeDirAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.WriteText(dir+"/data", "cached"); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Fs.Symlink("/outside", "/repo/src/link"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/outside/__pycache__", "/repo/src/__pycache__"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/outside", "/repo/src/.ruff_cache/alias"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/src/keep", "source"); err != nil {
		t.Fatal(err)
	}
	before := loopWorkspaceState(h, "/repo", rt.Set[string]{})
	loopClearCaches(h, "/repo", []string{"src", "../outside", "src/link", "src/link/nested"})
	if fileExists(h, "/repo/src/sub/.pytest_cache/data") {
		t.Fatal("assert failed: fileExists(h, \"/repo/src/sub/.pytest_cache/data\")")
	}
	if !(fileExists(h, "/repo/src/.ruff_cache/data") && fileExists(h, "/repo/other/.mypy_cache/data")) {
		t.Fatal("assert failed: !(fileExists(h, \"/repo/src/.ruff_cache/data\") && fileExists(h, \"/repo/other/.mypy_cache/data\"))")
	}
	if !(fileExists(h, "/outside/__pycache__/data") && fileExists(h, "/repo/src/keep")) {
		t.Fatal("assert failed: !(fileExists(h, \"/outside/__pycache__/data\") && fileExists(h, \"/repo/src/keep\"))")
	}
	if !cqSymlink(h, "/repo/src/__pycache__") {
		t.Fatal("assert failed: !cqSymlink(h, \"/repo/src/__pycache__\")")
	}
	if before != loopWorkspaceState(h, "/repo", rt.Set[string]{}) {
		t.Fatal("assert failed: before != loopWorkspaceState(h, \"/repo\", rt.Set[string]{})")
	}
}

func Test_LoopWorkspace_LoopProtectedPathsIncludeAbsentFilesRewardReferencesAndOptInConfigs(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/pytest.ini", "[pytest]"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/a.txt", "a"); err != nil {
		t.Fatal(err)
	}
	var fields rt.Map[string, string]
	fields.Insert("protect", "a.txt absent:new")
	fields.Insert("reward_references", "a.txt")
	paths, err := loopProtectedPaths(h, fields, "/repo", "goal")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(paths, []string{"a.txt", "new", "pytest.ini"}) {
		t.Fatal("assert failed: !rt.Equal(paths, []string{\"a.txt\", \"new\", \"pytest.ini\"})")
	}
	before := loopProtectDigest(h, "/repo", paths)
	v, ok := before.Get("new")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "missing" {
		t.Fatal("assert failed: v != \"missing\"")
	}
	if err := h.Fs.WriteText("/repo/new", "created"); err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(loopChangedKeys(before, loopProtectDigest(h, "/repo", paths)), []string{"new"}) {
		t.Fatal("assert failed: !rt.Equal(loopChangedKeys(before, loopProtectDigest(h, \"/repo\", paths)), []string{\"new\"})")
	}
	if rt.Try(loopProtectedPaths(h, fields, "/repo", "goal")).Err == nil {
		t.Fatal("assert failed: rt.Try(loopProtectedPaths(h, fields, \"/repo\", \"goal\")).Err == nil")
	}
	fields.Insert("protect", "none")
	v2, err := loopProtectedPaths(h, fields, "/repo", "goal")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v2, []string{"a.txt"}) {
		t.Fatal("assert failed: !rt.Equal(v2, []string{\"a.txt\"})")
	}
}
