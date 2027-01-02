package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HookContract_HookEntryPagesRequireDesignBeforeCreationAndAtTheRewriteBoundary(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/src"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/docs"); err != nil {
		t.Fatal(err)
	}
	for _, base := range []string{"index.htm", "index.HTML", "index.astro", "page.tsx", "App.jsx", "+page.svelte"} {
		reason := rt.Or(hookDesignContractDenyReason(h, "/repo", "/repo/src/"+base, base, 1), "")
		if !strings.Contains(reason, "creating frontend entry page") {
			t.Fatal("assert failed: !strings.Contains(reason, \"creating frontend entry page\")")
		}
	}
	if hookDesignContractDenyReason(h, "/repo", "/repo/tests/index.html", "test", 90) != nil {
		t.Fatal("assert failed: hookDesignContractDenyReason(h, \"/repo\", \"/repo/tests/index.html\", \"test\", 90) != nil")
	}
	if hookDesignContractDenyReason(h, "/repo", "/outside/App.jsx", "app", 30) != nil {
		t.Fatal("assert failed: hookDesignContractDenyReason(h, \"/repo\", \"/outside/App.jsx\", \"app\", 30) != nil")
	}
	page := "/repo/src/App.jsx"
	if err := h.Fs.WriteText(page, "x"); err != nil {
		t.Fatal(err)
	}
	if hookDesignContractDenyReason(h, "/repo", page, "App.jsx", 29) != nil {
		t.Fatal("assert failed: hookDesignContractDenyReason(h, \"/repo\", page, \"App.jsx\", 29) != nil")
	}
	reason := rt.Or(hookUIOrMotionContractDenyReason(h, "/repo", page, "App.jsx", 30, "useCurrentFrame("), "")
	if !strings.Contains(reason, "rewriting frontend entry page") {
		t.Fatal("assert failed: !strings.Contains(reason, \"rewriting frontend entry page\")")
	}
	if err := h.Fs.WriteText("/repo/docs/DESIGN.md", "design"); err != nil {
		t.Fatal(err)
	}
	if hookDesignContractDenyReason(h, "/repo", page, "App.jsx", 30) != nil {
		t.Fatal("assert failed: hookDesignContractDenyReason(h, \"/repo\", page, \"App.jsx\", 30) != nil")
	}
	if hookUIOrMotionContractDenyReason(h, "/repo", page, "App.jsx", 30, "useCurrentFrame(") == nil {
		t.Fatal("assert failed: hookUIOrMotionContractDenyReason(h, \"/repo\", page, \"App.jsx\", 30, \"useCurrentFrame(\") == nil")
	}
}

func Test_HookContract_HookMotionChecksNestedProjectMarkersAndSmallEditsWithImports(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/pkg/src/scenes"); err != nil {
		t.Fatal(err)
	}
	scene := "/repo/pkg/src/scenes/Scene.tsx"
	if hookMotionContractDenyReason(h, "/repo", scene, "Scene", 1, "") != nil {
		t.Fatal("assert failed: hookMotionContractDenyReason(h, \"/repo\", scene, \"Scene\", 1, \"\") != nil")
	}
	if err := h.Fs.WriteText("/repo/pkg/package.json", `{"dependencies":{"@remotion/core":"1"}}`); err != nil {
		t.Fatal(err)
	}
	if hookMotionContractDenyReason(h, "/repo", scene, "Scene", 1, "") == nil {
		t.Fatal("assert failed: hookMotionContractDenyReason(h, \"/repo\", scene, \"Scene\", 1, \"\") == nil")
	}
	if err := h.Fs.WriteText(scene, "x"); err != nil {
		t.Fatal(err)
	}
	if hookMotionContractDenyReason(h, "/repo", scene, "Scene", 19, "") != nil {
		t.Fatal("assert failed: hookMotionContractDenyReason(h, \"/repo\", scene, \"Scene\", 19, \"\") != nil")
	}
	if hookMotionContractDenyReason(h, "/repo", scene, "Scene", 20, "") == nil {
		t.Fatal("assert failed: hookMotionContractDenyReason(h, \"/repo\", scene, \"Scene\", 20, \"\") == nil")
	}
	if hookMotionContractDenyReason(h, "/repo", scene, "Scene", 1, "from 'remotion'") == nil {
		t.Fatal("assert failed: hookMotionContractDenyReason(h, \"/repo\", scene, \"Scene\", 1, \"from 'remotion'\") == nil")
	}
	if hookMotionContractDenyReason(h, "/repo", "/repo/info.md", "info", 40, "hyperframes") != nil {
		t.Fatal("assert failed: hookMotionContractDenyReason(h, \"/repo\", \"/repo/info.md\", \"info\", 40, \"hyperframes\") != nil")
	}
	if err := h.Fs.WriteText("/repo/STORYBOARD.md", "story"); err != nil {
		t.Fatal(err)
	}
	if hookMotionContractDenyReason(h, "/repo", scene, "Scene", 1, "p5.brush") != nil {
		t.Fatal("assert failed: hookMotionContractDenyReason(h, \"/repo\", scene, \"Scene\", 1, \"p5.brush\") != nil")
	}
}

func Test_HookContract_HookRuntimePolicyAppliesOnlyToPythonSourcesOutsideExemptProjectPaths(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/.deepmodebot"); err != nil {
		t.Fatal(err)
	}
	policy := "/repo/.deepmodebot/policy.xml"
	if err := h.Fs.WriteText(policy, "<runtime no-python='false'/>"); err != nil {
		t.Fatal(err)
	}
	if hookPolicyRequiresNoPython(h, "/repo") {
		t.Fatal("assert failed: hookPolicyRequiresNoPython(h, \"/repo\")")
	}
	if err := h.Fs.WriteText(policy, "<RUNTIME name='rust'\n no-python = 'YES'/>"); err != nil {
		t.Fatal(err)
	}
	if !hookPolicyRequiresNoPython(h, "/repo") {
		t.Fatal("assert failed: !hookPolicyRequiresNoPython(h, \"/repo\")")
	}
	for _, rel := range []string{"src/code.py", "lib/script.PYW", "test.pyi"} {
		if hookRustOnlyNoPythonDenyReason(h, "/repo", "/repo/"+rel, rel) == nil {
			t.Fatal("assert failed: hookRustOnlyNoPythonDenyReason(h, \"/repo\", \"/repo/\" + rel, rel) == nil")
		}
	}
	for _, rel2 := range []string{"src/code.py.txt", "docs/evidence/x.py", "test_fixtures/a.py", "tests/fixtures/a.py", ".scratch/test.py"} {
		if hookRustOnlyNoPythonDenyReason(h, "/repo", "/repo/"+rel2, rel2) != nil {
			t.Fatal("assert failed: hookRustOnlyNoPythonDenyReason(h, \"/repo\", \"/repo/\" + rel2, rel2) != nil")
		}
	}
	if !hookIsRustOnlyPythonExempt("././Fixtures\\data.py") {
		t.Fatal("assert failed: !hookIsRustOnlyPythonExempt(\"././Fixtures\\\\data.py\")")
	}
	if hookIsRustOnlyPythonExempt("package/fixtures/main.py") {
		t.Fatal("assert failed: hookIsRustOnlyPythonExempt(\"package/fixtures/main.py\")")
	}
}
