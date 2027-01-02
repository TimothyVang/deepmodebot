package dmb

import (
	"testing"
)

func Test_ReviewContextImports_ReviewContextLimitsSourcePathsToRegularSupportedNames(t *testing.T) {
	for _, path := range []string{"a/b.cs", "file+extras.TS", "keyboard.cpp", "src/foo_test.py"} {
		if !rvContextSafe(path) {
			t.Fatal("assert failed: !rvContextSafe(path)")
		}
	}
	for _, path2 := range []string{".hidden.ts", "src/../lib.py", "src//lib.py", "folder name/a.py", "src/AGENTS.md", "auth.go", "dev.SETTINGS.py", "docs/file.txt"} {
		if rvContextSafe(path2) {
			t.Fatal("assert failed: rvContextSafe(path2)")
		}
	}
}

func Test_ReviewContextImports_ReviewContextResolvesLocalImportsInCandidateOrder(t *testing.T) {
	py, partial := rvContextImports("pkg/views/main.py", "from ..utils import (value as v, other)\nimport math\n")
	if !(partial && len(py) == 4) {
		t.Fatal("assert failed: !(partial && len(py) == 4)")
	}
	if !(py[0] == "pkg/utils.py" && py[1] == "pkg/utils/__init__.py") {
		t.Fatal("assert failed: !(py[0] == \"pkg/utils.py\" && py[1] == \"pkg/utils/__init__.py\")")
	}
	if !(py[2] == "pkg/utils/value.py" && py[3] == "pkg/utils/other.py") {
		t.Fatal("assert failed: !(py[2] == \"pkg/utils/value.py\" && py[3] == \"pkg/utils/other.py\")")
	}
	js, unsupported := rvContextImports("src/pages/view.ts", "import {x} from '../lib'; require('./foo')")
	if !(unsupported && len(js) == 22) {
		t.Fatal("assert failed: !(unsupported && len(js) == 22)")
	}
	if !(js[0] == "src/lib" && js[8] == "src/lib/index.ts" && js[11] == "src/pages/foo") {
		t.Fatal("assert failed: !(js[0] == \"src/lib\" && js[8] == \"src/lib/index.ts\" && js[11] == \"src/pages/foo\")")
	}
}
