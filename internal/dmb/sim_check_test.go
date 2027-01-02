package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_SimCheck_SIMScalarFieldsDistinguishFalsyValuesFromMissingKeys(t *testing.T) {
	data, err := jsonx.Parse(`{"n":null,"b":false,"num":0,"v":[1]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !(simGet(data, "n", "fallback") == "None" && simGet(data, "missing", "fallback") == "fallback") {
		t.Fatal("assert failed: !(simGet(data, \"n\", \"fallback\") == \"None\" && simGet(data, \"missing\", \"fallback\") == \"fallback\")")
	}
	if !(simGet(data, "b", "default") == "False" && simText(data, "b") == "") {
		t.Fatal("assert failed: !(simGet(data, \"b\", \"default\") == \"False\" && simText(data, \"b\") == \"\")")
	}
	if !(simText(data, "num") == "" && simText(data, "v") == "[1]") {
		t.Fatal("assert failed: !(simText(data, \"num\") == \"\" && simText(data, \"v\") == \"[1]\")")
	}
	if simCause("  Two   words\nHERE") != "two words here" {
		t.Fatal("assert failed: simCause(\"  Two   words\\nHERE\") != \"two words here\"")
	}
}

func Test_SimCheck_SIMPolicyRespectsPathBoundariesExclusionsAndComments(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/.deepmodebot"); err != nil {
		t.Fatal(err)
	}
	xml := `<!-- <sim required="false"/> --><similar/><sim unrelated-paths="*" required="YES" paths="./custom/*.md" exclude="custom/skip*"/>`
	if err := h.Fs.WriteText("/repo/.deepmodebot/policy.xml", xml); err != nil {
		t.Fatal(err)
	}
	cfg := simPolicy(h, "/repo")
	if !(cfg.Required && len(cfg.Include) == 1 && cfg.Include[0] == "custom/*.md") {
		t.Fatal("assert failed: !(cfg.Required && len(cfg.Include) == 1 && cfg.Include[0] == \"custom/*.md\")")
	}
	if !simHarness("./CUSTOM\\path/file.md", cfg) {
		t.Fatal("assert failed: !simHarness(\"./CUSTOM\\\\path/file.md\", cfg)")
	}
	if simHarness("custom/test_x.py", SimPolicy{Include: []string{"custom/*"}}) {
		t.Fatal("assert failed: simHarness(\"custom/test_x.py\", SimPolicy{Include: []string{\"custom/*\"}})")
	}
	if !(!simHarness("custom/skip.md", cfg) && !simHarness("custom/name.test.md", cfg)) {
		t.Fatal("assert failed: !(!simHarness(\"custom/skip.md\", cfg) && !simHarness(\"custom/name.test.md\", cfg))")
	}
	if !simHarness("sub/.agents/skills/x/SKILL.md", cfg) {
		t.Fatal("assert failed: !simHarness(\"sub/.agents/skills/x/SKILL.md\", cfg)")
	}
	if !(!simHarness(".scratch/AGENTS.md", cfg) && !simHarness("tests/CLAUDE.md", cfg)) {
		t.Fatal("assert failed: !(!simHarness(\".scratch/AGENTS.md\", cfg) && !simHarness(\"tests/CLAUDE.md\", cfg))")
	}
	if simHarness(simRel, cfg) {
		t.Fatal("assert failed: simHarness(simRel, cfg)")
	}
}

func Test_SimCheck_SIMAttemptMatchingIsCaseSensitiveAndRejectsUnrestrictedWildcards(t *testing.T) {
	attempt, err := jsonx.Parse(`{"files":["*",".agents/*/[!0-9]?.md","agents.md"]}`)
	if err != nil {
		t.Fatal(err)
	}
	found := simMissing([]string{".agents/deep/sub/é1.md", "AGENTS.md"}, []jsonx.Value{attempt})
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	missing := *found
	if !(missing.File == "AGENTS.md" && missing.Message == "Harness edit not recorded in SIM (1 file(s): AGENTS.md).") {
		t.Fatal("assert failed: !(missing.File == \"AGENTS.md\" && missing.Message == \"Harness edit not recorded in SIM (1 file(s): AGENTS.md).\")")
	}
	if !(simFnmatch("a[", "a[") && simFnmatch("^", "[^a]") && !simFnmatch("b", "[^a]")) {
		t.Fatal("assert failed: !(simFnmatch(\"a[\", \"a[\") && simFnmatch(\"^\", \"[^a]\") && !simFnmatch(\"b\", \"[^a]\"))")
	}
}
