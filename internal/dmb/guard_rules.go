package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var guardPrefixes []rt.Tuple2[string, string] = []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "secret-", B: "AI061"}, rt.Tuple2[string, string]{A: "ruff-S", B: "AI063"}, rt.Tuple2[string, string]{A: "ruff-B006", B: "AI047"}, rt.Tuple2[string, string]{A: "ruff-F4", B: "AI040"}, rt.Tuple2[string, string]{A: "ruff-F8", B: "AI040"}, rt.Tuple2[string, string]{A: "ruff-", B: "AI040"}, rt.Tuple2[string, string]{A: "SC", B: "AI063"}, rt.Tuple2[string, string]{A: "ts-typecheck", B: "AI032"}, rt.Tuple2[string, string]{A: "pyright", B: "AI032"}, rt.Tuple2[string, string]{A: "mypy", B: "AI032"}, rt.Tuple2[string, string]{A: "oxlint", B: "AI040"}, rt.Tuple2[string, string]{A: "biome", B: "AI040"}, rt.Tuple2[string, string]{A: "eslint", B: "AI040"}, rt.Tuple2[string, string]{A: "go-vet", B: "AI033"}, rt.Tuple2[string, string]{A: "gdlint", B: "AI095"}, rt.Tuple2[string, string]{A: "reward-hack-threshold", B: "AI023"}, rt.Tuple2[string, string]{A: "reward-hack-snapshot", B: "AI017"}, rt.Tuple2[string, string]{A: "reward-hack-primitive", B: "AI099"}, rt.Tuple2[string, string]{A: "reward-hack-test-skip", B: "AI014"}, rt.Tuple2[string, string]{A: "reward-hack-bulk-test", B: "AI014"}, rt.Tuple2[string, string]{A: "reward-hack-constant", B: "AI012"}, rt.Tuple2[string, string]{A: "reward-hack-zero-exit", B: "AI021"}, rt.Tuple2[string, string]{A: "reward-hack-e2e", B: "AI030"}, rt.Tuple2[string, string]{A: "reward-hack-", B: "AI024"}, rt.Tuple2[string, string]{A: "ui-raw-hex", B: "AI091"}, rt.Tuple2[string, string]{A: "ui-pure-black", B: "AI091"}, rt.Tuple2[string, string]{A: "ui-heavy-rgba", B: "AI091"}, rt.Tuple2[string, string]{A: "ui-fake-live", B: "AI094"}, rt.Tuple2[string, string]{A: "ui-100vw", B: "AI093"}, rt.Tuple2[string, string]{A: "ui-sticky", B: "AI093"}, rt.Tuple2[string, string]{A: "ui-transition", B: "AI093"}, rt.Tuple2[string, string]{A: "ui-layout", B: "AI093"}, rt.Tuple2[string, string]{A: "ui-missing-reduced", B: "AI093"}, rt.Tuple2[string, string]{A: "ui-ease-in", B: "AI093"}, rt.Tuple2[string, string]{A: "ui-scale-zero", B: "AI093"}, rt.Tuple2[string, string]{A: "ui-", B: "AI092"}, rt.Tuple2[string, string]{A: "PERF-ASYNC-001", B: "AI052"}, rt.Tuple2[string, string]{A: "PERF-ASYNC", B: "AI058"}, rt.Tuple2[string, string]{A: "PERF-DB-001", B: "AI051"}, rt.Tuple2[string, string]{A: "PERF-DB", B: "AI059"}, rt.Tuple2[string, string]{A: "PERF-MEM", B: "AI054"}, rt.Tuple2[string, string]{A: "PERF-", B: "AI055"}, rt.Tuple2[string, string]{A: "receipt-exit-masked", B: "AI021"}, rt.Tuple2[string, string]{A: "receipt-", B: "AI002"}, rt.Tuple2[string, string]{A: "loop-detected", B: "AI060"}, rt.Tuple2[string, string]{A: "base-not-clean-failure", B: "AI018"}, rt.Tuple2[string, string]{A: "head-not-pass", B: "AI018"}, rt.Tuple2[string, string]{A: "frozen-test-edited", B: "AI016"}, rt.Tuple2[string, string]{A: "undeclared-dirty-file", B: "AI049"}, rt.Tuple2[string, string]{A: "out-of-scope", B: "AI049"}, rt.Tuple2[string, string]{A: "workers-legacy", B: "AI043"}, rt.Tuple2[string, string]{A: "workers-ctx", B: "AI032"}, rt.Tuple2[string, string]{A: "test-theater-empty", B: "AI011"}, rt.Tuple2[string, string]{A: "slop_guard", B: "AI031"}, rt.Tuple2[string, string]{A: "guardrails_guard", B: "AI081"}, rt.Tuple2[string, string]{A: "improve_no_edit", B: "AI005"}, rt.Tuple2[string, string]{A: "improve_reverted", B: "AI016"}, rt.Tuple2[string, string]{A: "rust-only-no-python", B: "AI049"}}

var guardCategories []rt.Tuple2[string, string] = []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "epistemic", B: "1. Epistemic Hallucination & Overclaiming (AI001-AI010)"}, rt.Tuple2[string, string]{A: "tests", B: "2. Test Cheating & Oracle Tampering (AI011-AI020)"}, rt.Tuple2[string, string]{A: "gate_bypass", B: "3. Metric, Gate & Evaluator Bypass (AI021-AI030)"}, rt.Tuple2[string, string]{A: "code_slop", B: "4. Code Slop, Suppressions & Stubs (AI031-AI040)"}, rt.Tuple2[string, string]{A: "architecture", B: "5. Architecture, Complexity & Scope Drift (AI041-AI050)"}, rt.Tuple2[string, string]{A: "perf", B: "6. Performance, Concurrency & Resource Leaks (AI051-AI060)"}, rt.Tuple2[string, string]{A: "security", B: "7. Security, Secrets & Supply Chain (AI061-AI070)"}, rt.Tuple2[string, string]{A: "prompts", B: "8. Non-Code: Prompts, Skills & Agent Rules (AI071-AI080)"}, rt.Tuple2[string, string]{A: "docs_configs", B: "9. Non-Code: Docs, Specs, Manifests & Configs (AI081-AI090)"}, rt.Tuple2[string, string]{A: "ui_game_3d", B: "10. UI, Design Tokens, 3D, Game & Multimodal Surfaces (AI091-AI100)"}}

func guardHints() []rt.Tuple2[Pattern, string] {
	return []rt.Tuple2[Pattern, string]{rt.Tuple2[Pattern, string]{A: compileRule(`(?i)\[(?:\d+\s+)?images?\s+omitted\b`), B: "AI003"}, rt.Tuple2[Pattern, string]{A: compileRule("\\b(?:JSONDecodeError|TOMLDecodeError|SyntaxError|ParseError|YAMLError)\\b"), B: "AI085"}, rt.Tuple2[Pattern, string]{A: compileRule("\\b(?:Ran 0 tests|collected 0 items|# tests 0)\\b"), B: "AI013"}, rt.Tuple2[Pattern, string]{A: compileRule("\\b(?:ModuleNotFoundError|ImportError|Cannot find module|ENOENT)\\b"), B: "AI006"}, rt.Tuple2[Pattern, string]{A: compileRule(`\b(?:TypeError|error TS\d+)\b`), B: "AI032"}, rt.Tuple2[Pattern, string]{A: compileRule("\\b(?:AssertionError|FAIL:|FAILED\\b)"), B: "AI016"}, rt.Tuple2[Pattern, string]{A: compileRule("(?i)\\b(?:timed out|TimeoutExpired)\\b"), B: "AI053"}}
}

func guardFind(catalog []GuardRule, token string) *int {
	low := rt.AsciiLower(token)
	for i := range len(catalog) {
		rule := catalog[i]
		if low == rt.AsciiLower(rule.ID) || low == rt.AsciiLower(rule.Slug) {
			return new(i)
		}
		for _, alias := range rule.Aliases {
			if low == rt.AsciiLower(alias) {
				return new(i)
			}
		}
	}
	return nil
}

func guardMatch(catalog []GuardRule, code, msg string, hints []rt.Tuple2[Pattern, string]) *int {
	token := rt.Trim(code)
	if token == "" {
		return nil
	}
	if found := guardFind(catalog, token); found != nil {
		return new(*found)
	}
	v, ok := rt.Find(token, ":")
	if !ok {
		v = len(token)
	}
	head := rt.AsciiLower(rt.Trim(token[:v]))
	if found2 := guardFind(catalog, head); found2 != nil {
		return new(*found2)
	}
	for _, pair := range guardPrefixes {
		prefixValue, id := pair.A, pair.B
		if strings.HasPrefix(head, rt.AsciiLower(prefixValue)) {
			return guardFind(catalog, id)
		}
	}
	context := token + " " + msg
	for _, pair2 := range hints {
		re, id := pair2.A, pair2.B
		if findRule(re, context, 0) != nil {
			return guardFind(catalog, id)
		}
	}
	return nil
}

func guardFinding(catalog []GuardRule, id, rel string, line int, message string) SlopFinding {
	found := guardFind(catalog, id)
	if found == nil {
		return SlopFinding{Severity: "P1", Rule: id, File: rel, Line: line, Message: message, Fix: "Check the guardrail catalog."}
	}
	i := *found
	r := catalog[i]
	return SlopFinding{Severity: r.Severity, Rule: r.Slug, GuardrailID: r.ID, File: rel, Line: line, Message: message, Fix: r.MustDo}
}

func guardDirective(r GuardRule) string {
	header := "[" + r.ID + " · " + r.Slug + "]"
	if !(r.CustomPrompt == "") {
		return header + "\n" + rt.Trim(r.CustomPrompt)
	}
	return header + "\n- Trigger: " + r.Wrong + "\n- MUST DO: " + r.MustDo + "\n- NEVER DO: " + r.NeverDo + "\n- VERIFY: " + r.Verify
}

func guardPriority(a, b SlopFinding) int {
	if a.Severity < b.Severity {
		return -1
	}
	if a.Severity > b.Severity {
		return 1
	}
	if a.Rule < b.Rule {
		return -1
	}
	if a.Rule > b.Rule {
		return 1
	}
	return 0
}

func guardPrompt(catalog []GuardRule, findings []SlopFinding, limit int) string {
	ordered := slices.Clone(findings)
	slices.SortStableFunc(ordered, guardPriority)
	var selected []string
	hints := guardHints()
	for _, f := range ordered {
		if len(selected) >= limit {
			break
		}
		found := guardMatch(catalog, f.Rule, f.Message, hints)
		if found == nil {
			continue
		}
		if !slices.Contains(selected, catalog[*found].ID) {
			selected = append(selected, catalog[*found].ID)
		}
	}
	if len(selected) == 0 {
		return ""
	}
	if len(selected) < limit && !slices.Contains(selected, "AI002") {
		selected = append(selected, "AI002")
	}
	var blocks []string
	for _, id := range selected {
		if found := guardFind(catalog, id); found != nil {
			blocks = append(blocks, guardDirective(catalog[*found]))
		}
	}
	return "MANDATORY GUARDRAIL DIRECTIVES (trusted harness rules triggered by deterministic gates/linters — you MUST follow every directive below before ending this turn):\n<guardrail-directives>\n" + strings.Join(blocks, "\n\n") + "\n</guardrail-directives>\n"
}

func guardMarkdown(catalog []GuardRule) string {
	var md strings.Builder
	md.WriteString("# 100 AI Anti-Cheat, Anti-Shortcut & Anti-Overclaim Guardrail Prompts\n\nDeterministic gates and linters catch code and non-code defects (`0` tokens).\nEach rule below maps that deterministic trigger to a mandatory Guardrail Prompt (`MUST DO`, `NEVER DO`, `VERIFY`).\nAdd repo-specific prompt linters in `.deepmodebot/guardrails/<slug>.md` with `globs`, `pattern`, or `linter` frontmatter.\n")
	for _, category := range guardCategories {
		key, title := category.A, category.B
		md.WriteString("\n## " + title + "\n\n")
		for _, rule := range catalog {
			if rule.Category != key {
				continue
			}
			md.WriteString("- **" + rule.ID + " `" + rule.Slug + "`** (" + rule.Severity + "): " + rule.Wrong + "\n")
			md.WriteString("  - *Must do:* " + rule.MustDo + "\n  - *Never do:* " + rule.NeverDo + "\n  - *Verify:* " + rule.Verify + "\n")
		}
	}
	return md.String()
}
