package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Inspect the worktree, including newly created files. Deleted index entries
// are still listed by Git while a migration is waiting to be committed.
func Test_RuntimeInventoryTests_RepositoryShipsNoRustOrPythonSourcesBytecodeOrDependencyManifests(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Env = sys.SystemEnv()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	root, err := localRepoRoot(h, "")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := rvGitBounded(h, root, []string{"ls-files", "--cached", "--others", "--exclude-standard", "-z"}, 16777216, 30)
	if err != nil {
		t.Fatal(err)
	}
	paths := f2pGitPaths(raw)
	if !slices.Contains(paths, "cmd/dmb/main.go") {
		t.Fatal("assert failed: !slices.Contains(paths, \"cmd/dmb/main.go\")")
	}
	forbidden := compileRule(`(?i)(\.py[ciwz]?|\.ipynb|(^|/)(pyproject\.toml|requirements[^/]*\.txt|pipfile(\.lock)?|uv\.lock|poetry\.lock))$`)
	rust := compileRule(`(?i)(\.rs|(^|/)(cargo\.toml|cargo\.lock|rust-toolchain|rust-toolchain\.toml))$`)
	var found []string
	for _, path := range paths {
		if findRule(forbidden, path, 0) == nil && findRule(rust, path, 0) == nil {
			continue
		}
		exists, err := h.Fs.Lstat(nativeJoin(root, path))
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
				continue
			}
			if failure2, ok2 := err.(sys.IoError); ok2 {
				t.Fatal(UsageError{Message: "Cannot inspect " + path + ": " + gateMapError(failure2.Kind)})
			}
		}
		if exists.Kind != sys.KindDir {
			found = append(found, path)
		}
	}
	if len(found) != 0 {
		t.Fatal("assert failed: len(found) != 0")
	}
}
