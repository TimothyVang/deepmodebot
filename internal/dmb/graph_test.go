package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Graph_WorkspaceGraphResolvesCrateAliasesSymbolsAndNestedModules(t *testing.T) {
	var files rt.Map[string, string]
	files.Insert("engine-core/src/lib.rs", "// entry\npub mod engine;")
	files.Insert("engine-core/src/engine.rs", "mod config;")
	files.Insert("engine-core/src/engine/config/mod.rs", "")
	files.Insert("app/tests/run.rs", "use engine_core::engine::calculate;")
	graph := intelGraph(files)
	found := graph.Lookup("engine-core/src/lib.rs")
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	v, ok := found.Get("engine-core/src/engine.rs")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "module engine" {
		t.Fatal("assert failed: v != \"module engine\"")
	}
	found2 := graph.Lookup("engine-core/src/engine.rs")
	if found2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	v2, ok2 := found2.Get("engine-core/src/engine/config/mod.rs")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != "module config" {
		t.Fatal("assert failed: v2 != \"module config\"")
	}
	found3 := graph.Lookup("app/tests/run.rs")
	if found3 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	v3, ok3 := found3.Get("engine-core/src/engine.rs")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v3 != "import engine_core::engine::calculate" {
		t.Fatal("assert failed: v3 != \"import engine_core::engine::calculate\"")
	}
}

func Test_Graph_WorkspaceGraphTracksPythonAndJSImportsAndSkipsMarkdown(t *testing.T) {
	var files rt.Map[string, string]
	files.Insert("app/module.py", "")
	files.Insert("tests/test_module.py", "from app import module as action")
	files.Insert("src/feature/ui.tsx", "import x from '../shared'; require('./data')")
	files.Insert("src/shared/index.ts", "")
	files.Insert("src/feature/data.js", "")
	files.Insert("README.md", "import app.module")
	graph := intelGraph(files)
	found := graph.Lookup("tests/test_module.py")
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	v, ok := found.Get("app/module.py")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "import app.module" {
		t.Fatal("assert failed: v != \"import app.module\"")
	}
	found2 := graph.Lookup("src/feature/ui.tsx")
	if found2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	v2, ok2 := found2.Get("src/shared/index.ts")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != "import ../shared" {
		t.Fatal("assert failed: v2 != \"import ../shared\"")
	}
	v3, ok3 := found2.Get("src/feature/data.js")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v3 != "import ./data" {
		t.Fatal("assert failed: v3 != \"import ./data\"")
	}
	found3 := graph.Lookup("README.md")
	if found3 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if found3.Len() != 0 {
		t.Fatal("assert failed: found3.Len() != 0")
	}
}
