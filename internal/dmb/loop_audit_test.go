package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LoopAudit_LoopAuditOrdersChecksAndPrefersScriptedGatesWithoutDuplicatingTools(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/.agents/skills/verify-app"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/.husky"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tsconfig.json", "biome.jsonc", "eslint.config.mjs", "Cargo.toml", "go.mod", ".agents/skills/verify-app/SKILL.md"} {
		if err := h.Fs.WriteText(nativeJoin("/repo", name), ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Fs.WriteText("/repo/package.json", `{"scripts":{"typecheck":"tsc","lint":"eslint .","test":"vitest","check":"node check.js"}}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/pyproject.toml", "[tool.ruff]\n[tool.pytest.ini_options]\n[tool.mypy]\n"); err != nil {
		t.Fatal(err)
	}
	report := loopAuditCollect(h, "/repo", ".husky\n")
	if !(mcpBool(report, "ready") && len(rulesRows(report, "gaps")) == 0) {
		t.Fatal("assert failed: !(mcpBool(report, \"ready\") && len(rulesRows(report, \"gaps\")) == 0)")
	}
	rec, ok := report.Get("recommended")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(rec, "fast_check", "") != "ruff check . && mypy . && npm run typecheck && npm run lint && npm run check && cargo clippy --all-targets -- -D warnings && go vet ./..." {
		t.Fatal("assert failed: boardDisplay(rec, \"fast_check\", \"\") != \"ruff check . && mypy . && npm run typecheck && npm run lint && npm run check && cargo clippy --all-targets -- -D warnings && go vet ./...\"")
	}
	if boardDisplay(rec, "check", "") != "npm test && pytest && cargo test && go test ./..." {
		t.Fatal("assert failed: boardDisplay(rec, \"check\", \"\") != \"npm test && pytest && cargo test && go test ./...\"")
	}
	v, ok2 := report.Get("layers")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if len(rulesRows(v, "commit_hooks")) != 1 {
		t.Fatal("assert failed: len(rulesRows(v, \"commit_hooks\")) != 1")
	}
	if loopAuditOutput(report, false) != "repo audit (/repo): ready=true" {
		t.Fatal("assert failed: loopAuditOutput(report, false) != \"repo audit (/repo): ready=true\"")
	}
}

func Test_LoopAudit_LoopAuditPromotesTheStaticFallbackAndDiscoversNestedPythonTests(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	empty := loopAuditCollect(h, "/repo", "")
	if len(rulesRows(empty, "gaps")) != 4 {
		t.Fatal("assert failed: len(rulesRows(empty, \"gaps\")) != 4")
	}
	v, ok := empty.Get("recommended")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v, "check", "") != "false" {
		t.Fatal("assert failed: boardDisplay(v, \"check\", \"\") != \"false\"")
	}
	if err := h.Fs.WriteText("/repo/package.json", `{"scripts":{"test":"echo No Test Specified"}}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/tsconfig.json", "{}"); err != nil {
		t.Fatal(err)
	}
	fallback := loopAuditCollect(h, "/repo", "hooks")
	if mcpBool(fallback, "ready") {
		t.Fatal("assert failed: mcpBool(fallback, \"ready\")")
	}
	v2, ok2 := fallback.Get("recommended")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v2, "check", "") != "npx tsc --noEmit" {
		t.Fatal("assert failed: boardDisplay(v2, \"check\", \"\") != \"npx tsc --noEmit\"")
	}
	v3, ok3 := fallback.Get("recommended")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v3, "fast_check", "") != "" {
		t.Fatal("assert failed: boardDisplay(v3, \"fast_check\", \"\") != \"\"")
	}
	if err := h.Fs.MakeDirAll("/repo/tests/sub"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/tests/sub/foo_test.py", ""); err != nil {
		t.Fatal(err)
	}
	detected := loopAuditCollect(h, "/repo", "")
	v4, ok4 := detected.Get("recommended")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v4, "check", "") != "python -m unittest discover" {
		t.Fatal("assert failed: boardDisplay(v4, \"check\", \"\") != \"python -m unittest discover\"")
	}
}

func Test_LoopAudit_LoopAuditScaffoldsOneValidManifestWithoutOverwritingOrEscaping(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/docs/specs"); err != nil {
		t.Fatal(err)
	}
	manifest := `{"product":"app","slices":[{"id":"s1","title":"Build","check":"make check"}]}`
	if err := h.Fs.WriteText("/repo/docs/specs/a-manifest.json", manifest); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/docs/specs/b-manifest.json", "{}"); err != nil {
		t.Fatal(err)
	}
	report := loopAuditCollect(h, "/repo", "")
	rel, err := loopWriteGoalScaffold(h, report, ".scratch/goals/starter.md")
	if err != nil {
		t.Fatal(err)
	}
	if rel != ".scratch/goals/starter.md" {
		t.Fatal("assert failed: rel != \".scratch/goals/starter.md\"")
	}
	text, err := h.Fs.ReadText(nativeJoin("/repo", rel))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "manifest: docs/specs/a-manifest.json\ncheck: false\n") {
		t.Fatal("assert failed: !strings.Contains(text, \"manifest: docs/specs/a-manifest.json\\ncheck: false\\n\")")
	}
	if !strings.HasSuffix(text, "prove behavior.\n") {
		t.Fatal("assert failed: !strings.HasSuffix(text, \"prove behavior.\\n\")")
	}
	if rt.Try(loopWriteGoalScaffold(h, report, rel)).Err == nil {
		t.Fatal("assert failed: rt.Try(loopWriteGoalScaffold(h, report, rel)).Err == nil")
	}
	if rt.Try(loopWriteGoalScaffold(h, report, "../elsewhere.md")).Err == nil {
		t.Fatal("assert failed: rt.Try(loopWriteGoalScaffold(h, report, \"../elsewhere.md\")).Err == nil")
	}
	if err := h.Fs.WriteText("/repo/docs/specs/b-manifest.json", manifest); err != nil {
		t.Fatal(err)
	}
	ambiguous := loopAuditCollect(h, "/repo", "")
	v, ok := ambiguous.Get("recommended")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v.Lookup("manifest") != nil {
		t.Fatal("assert failed: v.Lookup(\"manifest\") != nil")
	}
	v2, err := h.Fs.ReadText(nativeJoin("/repo", rel))
	if err != nil {
		t.Fatal(err)
	}
	if v2 != text {
		t.Fatal("assert failed: v2 != text")
	}
}

func Test_LoopAudit_LoopAuditProtectsBloodManifestsAndIncludesNativeChecksAlongsideNpm(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/app/native/blood"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/app/native/blood/package.blood", ""); err != nil {
		t.Fatal(err)
	}
	standalone := loopAuditCollect(h, "/app/native/blood", "")
	if !mcpBool(standalone, "ready") {
		t.Fatal("assert failed: !mcpBool(standalone, \"ready\")")
	}
	rec, ok := standalone.Get("recommended")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(rec, "fast_check", "") != "blood check && blood lint" {
		t.Fatal("assert failed: boardDisplay(rec, \"fast_check\", \"\") != \"blood check && blood lint\"")
	}
	if boardDisplay(rec, "check", "") != "blood test" {
		t.Fatal("assert failed: boardDisplay(rec, \"check\", \"\") != \"blood test\"")
	}
	if boardDisplay(rec, "protect", "") != "package.blood" {
		t.Fatal("assert failed: boardDisplay(rec, \"protect\", \"\") != \"package.blood\"")
	}
	if err := h.Fs.WriteText("/app/package.json", `{"scripts":{"test":"node --test"}}`); err != nil {
		t.Fatal(err)
	}
	mixed, ok2 := loopAuditCollect(h, "/app", "").Get("recommended")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(mixed, "fast_check", "") != "cd native/blood && blood check && blood lint && cd ../.." {
		t.Fatal("assert failed: boardDisplay(mixed, \"fast_check\", \"\") != \"cd native/blood && blood check && blood lint && cd ../..\"")
	}
	if boardDisplay(mixed, "check", "") != "cd native/blood && blood test && cd ../.. && npm test" {
		t.Fatal("assert failed: boardDisplay(mixed, \"check\", \"\") != \"cd native/blood && blood test && cd ../.. && npm test\"")
	}
	if !strings.Contains(boardDisplay(mixed, "protect", ""), "native/blood/package.blood") {
		t.Fatal("assert failed: !strings.Contains(boardDisplay(mixed, \"protect\", \"\"), \"native/blood/package.blood\")")
	}
	if err := h.Fs.WriteText("/app/package.blood", ""); err != nil {
		t.Fatal(err)
	}
	both, ok3 := loopAuditCollect(h, "/app", "").Get("recommended")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(both, "check", "") != "blood test && cd native/blood && blood test && cd ../.. && npm test" {
		t.Fatal("assert failed: boardDisplay(both, \"check\", \"\") != \"blood test && cd native/blood && blood test && cd ../.. && npm test\"")
	}
}
