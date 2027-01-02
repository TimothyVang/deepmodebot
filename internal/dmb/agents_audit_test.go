package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_AgentsAudit_AgentsAuditPrefersPackageScriptsAndSortsVerificationSkillsWithinEachHarness(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/scripts"); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"scripts/check.py", "Cargo.toml", "go.mod", "tsconfig.json", "biome.jsonc", "eslint.config.ts"} {
		if err := h.Fs.WriteText("/repo/"+file, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Fs.WriteText("/repo/pyproject.toml", "[tool.ruff.lint]\n[tool.mypy]\n[tool.pytest.ini_options]"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/package.json", `{"scripts":{"lint":"eslint .","typecheck":"tsc","test":"node --test"}}`); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{".omp/skills/verify-z", ".omp/skills/verify-b", ".agents/skills/verify-z", ".claude/skills/verify-a", ".claude/skills/other"} {
		if err := h.Fs.MakeDirAll("/repo/" + path); err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.WriteText("/repo/"+path+"/SKILL.md", ""); err != nil {
			t.Fatal(err)
		}
	}
	audit := agentsAuditRepo(h, "/repo")
	if agentsCodeList(audit.StaticChecks) != "`python scripts/check.py`, `ruff check .`, `mypy .`, `npm run typecheck`, `npm run lint`, `cargo clippy --all-targets -- -D warnings`, `go vet ./...`" {
		t.Fatal("assert failed: agentsCodeList(audit.StaticChecks) != \"`python scripts/check.py`, `ruff check .`, `mypy .`, `npm run typecheck`, `npm run lint`, `cargo clippy --all-targets -- -D warnings`, `go vet ./...`\"")
	}
	if agentsCodeList(audit.TestChecks) != "`cargo test`, `go test ./...`, `npm test`, `pytest`" {
		t.Fatal("assert failed: agentsCodeList(audit.TestChecks) != \"`cargo test`, `go test ./...`, `npm test`, `pytest`\"")
	}
	if agentsCodeList(audit.RuntimeVerify) != "`verify-b`, `verify-z`, `verify-a`" {
		t.Fatal("assert failed: agentsCodeList(audit.RuntimeVerify) != \"`verify-b`, `verify-z`, `verify-a`\"")
	}
}

func Test_AgentsAudit_AgentsAuditIgnoresEmptyTestsAndDiscoversFallbackToolingAndNestedUnittestFiles(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/test/deep"); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"test/deep/api_test.py", "tsconfig.json", "biome.json", "eslint.config.mjs"} {
		if err := h.Fs.WriteText("/repo/"+file, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Fs.WriteText("/repo/package.json", `{"scripts":{"test":"echo No test specified"}}`); err != nil {
		t.Fatal(err)
	}
	audit := agentsAuditRepo(h, "/repo")
	if agentsCodeList(audit.StaticChecks) != "`npx tsc --noEmit`, `npx biome check .`, `npx eslint .`" {
		t.Fatal("assert failed: agentsCodeList(audit.StaticChecks) != \"`npx tsc --noEmit`, `npx biome check .`, `npx eslint .`\"")
	}
	if agentsCodeList(audit.TestChecks) != "`python -m unittest discover`" {
		t.Fatal("assert failed: agentsCodeList(audit.TestChecks) != \"`python -m unittest discover`\"")
	}
}

func Test_AgentsAudit_AgentsFrontendIgnoresFixturesAndHiddenDirectoriesAndPrefersRootTasteFiles(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	for _, dir := range []string{"tests", ".hidden", "plugins", "vendor"} {
		if err := h.Fs.MakeDirAll("/repo/" + dir); err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.WriteText("/repo/"+dir+"/index.html", ""); err != nil {
			t.Fatal(err)
		}
	}
	if agentsDetectFrontendContext(h, "/repo").HasFrontend {
		t.Fatal("assert failed: agentsDetectFrontendContext(h, \"/repo\").HasFrontend")
	}
	if err := h.Fs.MakeDirAll("/repo/src"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/src/App.TSX", ""); err != nil {
		t.Fatal(err)
	}
	if !agentsDetectFrontendContext(h, "/repo").HasFrontend {
		t.Fatal("assert failed: !agentsDetectFrontendContext(h, \"/repo\").HasFrontend")
	}
	if err := h.Fs.MakeDirAll("/docs-only/docs"); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"docs/TASTE.md", "TASTE.md", "docs/DESIGN.md", "UX_RULES.md"} {
		if err := h.Fs.WriteText("/docs-only/"+file, ""); err != nil {
			t.Fatal(err)
		}
	}
	ctx := agentsDetectFrontendContext(h, "/docs-only")
	if !(ctx.HasFrontend && rt.Equal(ctx.Taste, new("TASTE.md")) && rt.Equal(ctx.Design, new("docs/DESIGN.md"))) {
		t.Fatal("assert failed: !(ctx.HasFrontend && rt.Equal(ctx.Taste, new(\"TASTE.md\")) && rt.Equal(ctx.Design, new(\"docs/DESIGN.md\")))")
	}
	if !rt.Equal(ctx.UxRules, new("UX_RULES.md")) {
		t.Fatal("assert failed: !rt.Equal(ctx.UxRules, new(\"UX_RULES.md\"))")
	}
}
