package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_GuardCustom_CustomGuardrailsSkipInvalidOrExcessiveExpressions(t *testing.T) {
	for _, source := range []string{"[", "a\\", "[a-", "[z-a]", "(", "a)", "a{", "a{3,2}", "a{99999999999999999999999}", "(?=test)", "(a{500}){500}", "\\u{FFFFFF}", "*", "[\\"} {
		if rt.Try(guardCompile(source)).Err == nil {
			t.Fatal("assert failed: rt.Try(guardCompile(source)).Err == nil")
		}
	}
	pattern, err := guardCompile("(?i)^(?:foo|bar)[A-Z]{1,3}\\d+\\b")
	if err != nil {
		t.Fatal(err)
	}
	if findRule(pattern, "FoOb42", 0) == nil {
		t.Fatal("assert failed: findRule(pattern, \"FoOb42\", 0) == nil")
	}
}

func Test_GuardCustom_CustomGuardrailsHonorGlobScopeAddedLinesAndWholeFileRequirements(t *testing.T) {
	raw := `---
id: CUSTOM-X
pattern: legacy_api\(
absent_pattern: ^marker$
globs: src/**/*.rs
---
Use a newer API.`
	found := guardCustomRule("custom.md", raw, rt.Set[string]{})
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	var lines rt.Set[int]
	lines.Insert(3)
	findings := guardCustom("src/lib.rs", "legacy_api()\nmarker\nlegacy_api()\nlegacy_api()", []GuardRule{rt.Clone(*found)}, new(lines))
	if !(len(findings) == 1 && findings[0].Line == 3) {
		t.Fatal("assert failed: !(len(findings) == 1 && findings[0].Line == 3)")
	}
	if len(guardCustom("src/sub/test.rs", "empty", []GuardRule{rt.Clone(*found)}, nil)) != 1 {
		t.Fatal("assert failed: len(guardCustom(\"src/sub/test.rs\", \"empty\", []GuardRule{rt.Clone(*found)}, nil)) != 1")
	}
	if len(guardCustom("not.rs", "legacy_api()", []GuardRule{rt.Clone(*found)}, nil)) != 0 {
		t.Fatal("assert failed: len(guardCustom(\"not.rs\", \"legacy_api()\", []GuardRule{rt.Clone(*found)}, nil)) != 0")
	}
	if len(guardCustom(".deepmodebot/guardrails/test.md", "bad", []GuardRule{*found}, nil)) != 0 {
		t.Fatal("assert failed: len(guardCustom(\".deepmodebot/guardrails/test.md\", \"bad\", []GuardRule{*found}, nil)) != 0")
	}
}

func Test_GuardCustom_OneMalformedCustomRuleCannotSuppressOrShadowAnotherRule(t *testing.T) {
	raw := `---
id: CUSTOM-DUP
pattern: [
---
Should be skipped.`
	found := guardCustomRule("invalid.md", raw, rt.Set[string]{})
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	valid := rt.Clone(*found)
	valid.Pattern = "\\bfixme\\b"
	valid.MustDo = "Check the exact issue"
	valid.Slug = "valid"
	results := guardCustom("sample.ts", "fixme", []GuardRule{*found, valid}, nil)
	if !(len(results) == 1 && results[0].Fix == "Check the exact issue" && results[0].Rule == "valid") {
		t.Fatal("assert failed: !(len(results) == 1 && results[0].Fix == \"Check the exact issue\" && results[0].Rule == \"valid\")")
	}
}
