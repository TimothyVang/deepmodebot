package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_SetupAudit_SetupAuditRespectsPackageScriptsTestOrderHookPathsAndPerHarnessSkills(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/.husky"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"go.mod", "Cargo.toml", "eslint.config.ts", "biome.json", "tsconfig.json"} {
		if err := h.Fs.WriteText("/repo/"+path, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Fs.WriteText("/repo/pyproject.toml", "  [tool.RUFF.lint]\n# [tool.mypy]\n[tool.pytest.ini_options]"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/package.json", `{"scripts":{"typecheck":1,"lint":"eslint .","test":"node --test"}}`); err != nil {
		t.Fatal(err)
	}
	for _, path2 := range []string{".agents/skills/verify-a", ".omp/skills/verify-b", ".claude/skills/verify-a"} {
		if err := h.Fs.MakeDirAll("/repo/" + path2); err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.WriteText("/repo/"+path2+"/SKILL.md", ""); err != nil {
			t.Fatal(err)
		}
	}
	report := setupChecks(h, "/repo", ".husky")
	if strings.Join(report.StaticChecks, "|") != "ruff check .|npm run lint|npx tsc --noEmit|cargo clippy --all-targets -- -D warnings|go vet ./..." {
		t.Fatal("assert failed: strings.Join(report.StaticChecks, \"|\") != \"ruff check .|npm run lint|npx tsc --noEmit|cargo clippy --all-targets -- -D warnings|go vet ./...\"")
	}
	if strings.Join(report.TestChecks, "|") != "npm test|pytest|cargo test|go test ./..." {
		t.Fatal("assert failed: strings.Join(report.TestChecks, \"|\") != \"npm test|pytest|cargo test|go test ./...\"")
	}
	if strings.Join(report.CommitHooks, "|") != ".husky" {
		t.Fatal("assert failed: strings.Join(report.CommitHooks, \"|\") != \".husky\"")
	}
	if strings.Join(report.RuntimeVerify, "|") != ".omp/skills/verify-b|.claude/skills/verify-a|.agents/skills/verify-a" {
		t.Fatal("assert failed: strings.Join(report.RuntimeVerify, \"|\") != \".omp/skills/verify-b|.claude/skills/verify-a|.agents/skills/verify-a\"")
	}
	if strings.Join(setupChecks(h, "/repo", "hooks").CommitHooks, "|") != ".husky|hooks" {
		t.Fatal("assert failed: strings.Join(setupChecks(h, \"/repo\", \"hooks\").CommitHooks, \"|\") != \".husky|hooks\"")
	}
}

func Test_SetupAudit_SetupDistinguishesInstructionsFromCIFrontendDiscoveryAndSkipsGeneratedTests(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/tests/build"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/tests/build/test_skip.py", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/tests/build/page.html", ""); err != nil {
		t.Fatal(err)
	}
	if !(!setupFrontend(h, "/repo") && !setupPythonTests(h, "/repo")) {
		t.Fatal("assert failed: !(!setupFrontend(h, \"/repo\") && !setupPythonTests(h, \"/repo\"))")
	}
	if err := h.Fs.WriteText("/repo/tests/screen.TSX", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/tests/api_test.py", ""); err != nil {
		t.Fatal(err)
	}
	if !(setupFrontend(h, "/repo") && !setupFrontendContext(h, "/repo").HasFrontend) {
		t.Fatal("assert failed: !(setupFrontend(h, \"/repo\") && !setupFrontendContext(h, \"/repo\").HasFrontend)")
	}
	if strings.Join(setupChecks(h, "/repo", "").TestChecks, "|") != "python -m unittest discover" {
		t.Fatal("assert failed: strings.Join(setupChecks(h, \"/repo\", \"\").TestChecks, \"|\") != \"python -m unittest discover\"")
	}
	if err := h.Fs.WriteText("/repo/DESIGN.md", ""); err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(setupFrontendContext(h, "/repo").Design, new("DESIGN.md")) {
		t.Fatal("assert failed: !rt.Equal(setupFrontendContext(h, \"/repo\").Design, new(\"DESIGN.md\"))")
	}
}

func Test_SetupAudit_SetupAndManagedInstructionsIncludeBloodVerificationForPackagesAndMixedWorkspaces(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/pkg"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/pkg/package.blood", ""); err != nil {
		t.Fatal(err)
	}
	pkg := setupChecks(h, "/pkg", "")
	if strings.Join(pkg.StaticChecks, "|") != "blood check|blood lint" {
		t.Fatal("assert failed: strings.Join(pkg.StaticChecks, \"|\") != \"blood check|blood lint\"")
	}
	if strings.Join(pkg.TestChecks, "|") != "blood test" {
		t.Fatal("assert failed: strings.Join(pkg.TestChecks, \"|\") != \"blood test\"")
	}
	if !strings.Contains(setupCi("pkg", pkg, false), "run: \"blood test\"") {
		t.Fatal("assert failed: !strings.Contains(setupCi(\"pkg\", pkg, false), \"run: \\\"blood test\\\"\")")
	}
	if err := h.Fs.MakeDirAll("/repo/native/blood"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/native/blood/package.blood", ""); err != nil {
		t.Fatal(err)
	}
	if len(setupChecks(h, "/repo", "").TestChecks) != 0 {
		t.Fatal("assert failed: len(setupChecks(h, \"/repo\", \"\").TestChecks) != 0")
	}
	if err := h.Fs.WriteText("/repo/package.json", `{"scripts":{"test:blood":"blood test","test":"node --test"}}`); err != nil {
		t.Fatal(err)
	}
	for _, audit := range []RepoAudit{setupChecks(h, "/repo", ""), agentsAuditRepo(h, "/repo")} {
		if strings.Join(audit.TestChecks, "|") != "npm run test:blood|npm test" {
			t.Fatal("assert failed: strings.Join(audit.TestChecks, \"|\") != \"npm run test:blood|npm test\"")
		}
	}
}

func Test_SetupAudit_SetupCIPreservesFallbackQuotesCommandsIncludesUIOnlyWhenNeededAndEscapesPolicyNames(t *testing.T) {
	empty := setupCi("repo", RepoAudit{}, false)
	if !strings.Contains(empty, "    needs: [verify-tests, anti-slop]\n") {
		t.Fatal("assert failed: !strings.Contains(empty, \"    needs: [verify-tests, anti-slop]\\n\")")
	}
	if !strings.Contains(empty, "dmb project-setup --verify-bootstrap-tests") {
		t.Fatal("assert failed: !strings.Contains(empty, \"dmb project-setup --verify-bootstrap-tests\")")
	}
	if strings.Contains(empty, "ui-gate") {
		t.Fatal("assert failed: strings.Contains(empty, \"ui-gate\")")
	}
	report := RepoAudit{StaticChecks: []string{"echo \"verify\""}, TestChecks: []string{"cargo test", "npm test"}}
	ci := setupCi("repo", report, true)
	if !strings.Contains(ci, "name: repo-local-ci\n") {
		t.Fatal("assert failed: !strings.Contains(ci, \"name: repo-local-ci\\n\")")
	}
	if !strings.Contains(ci, "        run: \"echo \\\"verify\\\"\"\n") {
		t.Fatal("assert failed: !strings.Contains(ci, \"        run: \\\"echo \\\\\\\"verify\\\\\\\"\\\"\\n\")")
	}
	if !strings.Contains(ci, "      - name: test-suite-2\n        run: \"npm test\"") {
		t.Fatal("assert failed: !strings.Contains(ci, \"      - name: test-suite-2\\n        run: \\\"npm test\\\"\")")
	}
	if !strings.Contains(ci, "    needs: [checks, tests, anti-slop, ui-gate]\n") {
		t.Fatal("assert failed: !strings.Contains(ci, \"    needs: [checks, tests, anti-slop, ui-gate]\\n\")")
	}
	if !strings.HasSuffix(ci, "        run: \"dmb init --check --root .\"\n") {
		t.Fatal("assert failed: !strings.HasSuffix(ci, \"        run: \\\"dmb init --check --root .\\\"\\n\")")
	}
	if !strings.Contains(setupPolicy("a&\"<>"), "repo=\"a&amp;&quot;&lt;&gt;\"") {
		t.Fatal("assert failed: !strings.Contains(setupPolicy(\"a&\\\"<>\"), \"repo=\\\"a&amp;&quot;&lt;&gt;\\\"\")")
	}
}

func Test_SetupAudit_SetupDependabotDiscoversEcosystemsAndDefaultsToActions(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(setupDependabot(h, "/repo"), "github-actions-minor-and-patch:") {
		t.Fatal("assert failed: !strings.Contains(setupDependabot(h, \"/repo\"), \"github-actions-minor-and-patch:\")")
	}
	for _, path := range []string{"requirements.txt", "pyproject.toml", "Cargo.toml", "go.mod", "package.json"} {
		if err := h.Fs.WriteText("/repo/"+path, ""); err != nil {
			t.Fatal(err)
		}
	}
	config := setupDependabot(h, "/repo")
	if len(rt.Split(config, "package-ecosystem:")) != 5 {
		t.Fatal("assert failed: len(rt.Split(config, \"package-ecosystem:\")) != 5")
	}
	if strings.Contains(config, "github-actions") {
		t.Fatal("assert failed: strings.Contains(config, \"github-actions\")")
	}
	if !strings.HasPrefix(config, `version: 2
updates:
  - package-ecosystem: "npm"
`) {
		t.Fatal("assert failed: !strings.HasPrefix(config, `version: 2\nupdates:\n  - package-ecosystem: \"npm\"\n`)")
	}
	if err := h.Fs.MakeDirAll("/repo/.github/workflows"); err != nil {
		t.Fatal(err)
	}
	if len(rt.Split(setupDependabot(h, "/repo"), "package-ecosystem:")) != 6 {
		t.Fatal("assert failed: len(rt.Split(setupDependabot(h, \"/repo\"), \"package-ecosystem:\")) != 6")
	}
}
