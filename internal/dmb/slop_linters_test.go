package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_SlopLinters_LinterDiagnosticsMatchChangedFilesAndSuppressUnrelatedErrors(t *testing.T) {
	job := LintJob{Name: "tsc", Rule: "ts-typecheck", Files: []string{"src/a.ts"}, Tool: "", Args: []string{}, WithFiles: true}
	tsc := lintFailure("/root", job, "src/a.ts(8,4): error TS23: bad type\nother.ts(5,2): error TS23: unrelated", "")
	if !(len(tsc) == 1 && tsc[0].Line == 8 && tsc[0].Message == "bad type") {
		t.Fatal("assert failed: !(len(tsc) == 1 && tsc[0].Line == 8 && tsc[0].Message == \"bad type\")")
	}
	if len(lintFailure("/root", job, "other.ts(5,2): error TS23: unrelated", "")) != 0 {
		t.Fatal("assert failed: len(lintFailure(\"/root\", job, \"other.ts(5,2): error TS23: unrelated\", \"\")) != 0")
	}
	job.Name = "eslint"
	job.Rule = "eslint"
	eslint := lintFailure("/root", job, `note [{"filePath":"src/a.ts","messages":[{"severity":0},{"message":"test","ruleId":"x","line":6}]}] end`, "")
	if !(len(eslint) == 1 && eslint[0].Line == 6 && eslint[0].Message == "test [x]") {
		t.Fatal("assert failed: !(len(eslint) == 1 && eslint[0].Line == 6 && eslint[0].Message == \"test [x]\")")
	}
	if lintFailure("/root", job, "", "launch failure")[0].Message != "launch failure" {
		t.Fatal("assert failed: lintFailure(\"/root\", job, \"\", \"launch failure\")[0].Message != \"launch failure\"")
	}
}

func Test_SlopLinters_UntrustedLintersRefuseLocalESLintAndMissingJSToolsAreReported(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Env.Set("DMB_TRUST_REPO_LINTERS", "0")
	h.Env.Set("PATH", "")
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin("/repo", "eslint.config.js"), ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin("/repo", "source.js"), ""); err != nil {
		t.Fatal(err)
	}
	plan := lintPlan(h, "/repo")
	lintJobs(h, &plan, []string{"source.js"})
	if !(len(plan.Jobs) == 0 && !plan.Trusted) {
		t.Fatal("assert failed: !(len(plan.Jobs) == 0 && !plan.Trusted)")
	}
	if !(len(plan.Missing) == 2 && strings.Contains(plan.Missing[1].Fix, "Trust this repo")) {
		t.Fatal("assert failed: !(len(plan.Missing) == 2 && strings.Contains(plan.Missing[1].Fix, \"Trust this repo\"))")
	}
}

func Test_SlopLinters_RuffConfigHeadersIgnoreCommentsQuotedExamplesAndUnrelatedSections(t *testing.T) {
	if lintRuffHeader(`# [tool.ruff]
description = '''
[tool.ruff]
'''
[tool.ruffian]
x = 1
`) {
		t.Fatal("assert failed: lintRuffHeader(`# [tool.ruff]\ndescription = '''\n[tool.ruff]\n'''\n[tool.ruffian]\nx = 1\n`)")
	}
	if !lintRuffHeader(`[tool."ruff".lint]
select = ["ALL"]
`) {
		t.Fatal("assert failed: !lintRuffHeader(`[tool.\"ruff\".lint]\nselect = [\"ALL\"]\n`)")
	}
	if !lintRuffHeader("[tool]\nruff = {}") {
		t.Fatal("assert failed: !lintRuffHeader(\"[tool]\\nruff = {}\")")
	}
}

func Test_SlopLinters_LinterTrustCannotBeGrantedByARepositoryLocalHome(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Fs = sys.NewMemFs()
	h.Env.Set("HOME", "/repo/home")
	if err := h.Fs.MakeDirAll("/repo/home/.deepmodebot"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/home/.deepmodebot/trusted-repos.json", "[\"/repo\"]"); err != nil {
		t.Fatal(err)
	}
	if lintTrusted(h, "/repo") {
		t.Fatal("assert failed: lintTrusted(h, \"/repo\")")
	}
	h.Env.Set("DMB_TRUST_REPO_LINTERS", "1")
	if !lintTrusted(h, "/repo") {
		t.Fatal("assert failed: !lintTrusted(h, \"/repo\")")
	}
	h.Env.Set("DMB_TRUST_REPO_LINTERS", "0")
	if lintTrusted(h, "/repo") {
		t.Fatal("assert failed: lintTrusted(h, \"/repo\")")
	}
}
