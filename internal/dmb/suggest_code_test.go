package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_SuggestCode_SuggestCodeDeduplicatesModuleImportsAndRetainsPythonPackageNames(t *testing.T) {
	rules := suggestCodeRules()
	text := `from lib.engine import run
import tools.alpha
let x = require('./client.ts');
import {y} from './client.ts';
`
	stems := suggestImports(rules, text)
	if !(stems.Len() == 4 && stems.Has("engine") && stems.Has("lib") && stems.Has("alpha") && stems.Has("client")) {
		t.Fatal("assert failed: !(stems.Len() == 4 && stems.Has(\"engine\") && stems.Has(\"lib\") && stems.Has(\"alpha\") && stems.Has(\"client\"))")
	}
}

func Test_SuggestCode_SuggestCodeRanksCoreFilesDetectsCapabilitiesAndAssociatesSeparateTestsWithModules(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := "/repo"
	for _, dir := range []string{"src/domain", "src/ui", "src/api", "tests", "examples"} {
		if err := h.Fs.MakeDirAll(nativeJoin(root, dir)); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Fs.WriteText(nativeJoin(root, "src/domain/engine.py"), "# TODO: remove temporary parser\nclass Engine: pass\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(root, "src/ui/App.tsx"), "import { Engine } from '../domain/engine';\nuseEffect(render);\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(root, "src/api/route.ts"), "createServer(openai);\nretry(request as any);\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(root, "tests/test_engine.py"), "from domain.engine import Engine\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(root, "examples/demo.tsx"), "openai()\nuseEffect(render);\ncreateServer()\n"); err != nil {
		t.Fatal(err)
	}
	info := suggestCode(h, root, []string{"src/domain/engine.py", "src/ui/App.tsx", "src/api/route.ts", "tests/test_engine.py", "examples/demo.tsx", "evals/config.json", "playwright.config.json"})
	if !(info.CodeFileCount == 5 && len(info.CoreModules) == 4) {
		t.Fatal("assert failed: !(info.CodeFileCount == 5 && len(info.CoreModules) == 4)")
	}
	pair := info.CoreModules[0]
	first, lines := pair.A, pair.B
	if !(first == "src/domain/engine.py" && lines == 2) {
		t.Fatal("assert failed: !(first == \"src/domain/engine.py\" && lines == 2)")
	}
	v, ok := info.SubsystemFanIn.Get("src/domain")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	if !rt.Equal(info.UntestedDirs, []string{"src/api", "src/ui"}) {
		t.Fatal("assert failed: !rt.Equal(info.UntestedDirs, []string{\"src/api\", \"src/ui\"})")
	}
	if !(len(info.Debt) == 1 && boardDisplay(info.Debt[0], "marker", "") == "TODO") {
		t.Fatal("assert failed: !(len(info.Debt) == 1 && boardDisplay(info.Debt[0], \"marker\", \"\") == \"TODO\")")
	}
	if !(len(info.RepoSmells) == 2 && boardDisplay(info.RepoSmells[1], "kind", "") == "unsafe-type-escape") {
		t.Fatal("assert failed: !(len(info.RepoSmells) == 2 && boardDisplay(info.RepoSmells[1], \"kind\", \"\") == \"unsafe-type-escape\")")
	}
	if !rt.Equal(info.UIComponentFiles, []string{"src/ui/App.tsx"}) {
		t.Fatal("assert failed: !rt.Equal(info.UIComponentFiles, []string{\"src/ui/App.tsx\"})")
	}
	if !(rt.Equal(info.AgentSdkFiles, []string{"src/api/route.ts"}) && rt.Equal(info.HTTPRouteFiles, []string{"src/api/route.ts"})) {
		t.Fatal("assert failed: !(rt.Equal(info.AgentSdkFiles, []string{\"src/api/route.ts\"}) && rt.Equal(info.HTTPRouteFiles, []string{\"src/api/route.ts\"}))")
	}
	if !(info.HasResilienceGuard && info.HasEvalSuite && info.HasBrowserE2e) {
		t.Fatal("assert failed: !(info.HasResilienceGuard && info.HasEvalSuite && info.HasBrowserE2e)")
	}
}

func Test_SuggestCode_SuggestCodeCapsIssueListsAndRestrictsTimersToUISurfaces(t *testing.T) {
	info := SuggestCode{}
	rules := suggestCodeRules()
	suggestCodeLines(&info, rules, "service.ts", "ts", "setTimeout(next)\nrun() as any\nignored as any // ")
	if len(info.RepoSmells) != 1 {
		t.Fatal("assert failed: len(info.RepoSmells) != 1")
	}
	var source strings.Builder
	for range 82 {
		source.WriteString("// FIXME: test fixture\nsetTimeout(next)\n")
	}
	suggestCodeLines(&info, rules, "ui/screen.ts", "ts", source.String())
	if !(len(info.RepoSmells) == 80 && len(info.Debt) == 80) {
		t.Fatal("assert failed: !(len(info.RepoSmells) == 80 && len(info.Debt) == 80)")
	}
}
