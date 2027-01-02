package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_SlopSuppression_SlopDetectsJavaScriptDirectivesInsideExpressionsButNotTemplateOrRegexLiterals(t *testing.T) {
	text := "const p = /'/;\n// eslint-disable no-alert\n/*\neslint-disable no-console\n*/\nconst t1 = `${\n// biome-ignore lint: real-comment-in-expr\n1}`;\nconst t2 = `outer ${`inner\n// biome-ignore lint: nested-literal\n`}`;\nlet n = 1; const q = n++ / 2; // eslint-disable-line no-unused-vars\n"
	if jsonx.Encode(slopSuppressions("ts", text, []SlopRange{})) != "[2,3,4,5,7,12]" {
		t.Fatal("assert failed: jsonx.Encode(slopSuppressions(\"ts\", text, []SlopRange{})) != \"[2,3,4,5,7,12]\"")
	}
	if len(slopSuppressions("js", "// no-eslint-disable _@ts-ignore", []SlopRange{})) != 0 {
		t.Fatal("assert failed: len(slopSuppressions(\"js\", \"// no-eslint-disable _@ts-ignore\", []SlopRange{})) != 0")
	}
	if len(slopSuppressions("js", "// no-eslint-disable eslint-disable", []SlopRange{})) != 1 {
		t.Fatal("assert failed: len(slopSuppressions(\"js\", \"// no-eslint-disable eslint-disable\", []SlopRange{})) != 1")
	}
}

func Test_SlopSuppression_SlopExcludesCSSURLsPythonTripleQuotesAndGoRawStrings(t *testing.T) {
	css := `a { content: "biome-ignore"; }
.b { background: url(http://example.com/biome-ignore); }
/* biome-ignore */`
	if jsonx.Encode(slopSuppressions("css", css, []SlopRange{})) != "[3]" {
		t.Fatal("assert failed: jsonx.Encode(slopSuppressions(\"css\", css, []SlopRange{})) != \"[3]\"")
	}
	py := `value = """
# noqa
"""
x = 1  # noqa
`
	if jsonx.Encode(slopSuppressions("py", py, []SlopRange{})) != "[4]" {
		t.Fatal("assert failed: jsonx.Encode(slopSuppressions(\"py\", py, []SlopRange{})) != \"[4]\"")
	}
	goValue := "s := `\n//nolint\n`\n// Avoid nolint comments.\n// nolint:unused\n/*nolint:unused\n*/"
	if jsonx.Encode(slopSuppressions("go", goValue, []SlopRange{})) != "[5,6,7]" {
		t.Fatal("assert failed: jsonx.Encode(slopSuppressions(\"go\", goValue, []SlopRange{})) != \"[5,6,7]\"")
	}
}

func Test_SlopSuppression_SlopMatchesRustAllowAttributesAcrossLinesAndExcludesTestRanges(t *testing.T) {
	text := `#[
allow(dead_code)
]
fn unused() {}

#[allow(dead_code)]
#[cfg(test)]
mod tests {
    #[allow(dead_code)]
    fn helper() {}
}
#![allow(unused)]`
	hits := slopSuppressions("rs", text, []SlopRange{SlopRange{Start: 6, End: 11}})
	if jsonx.Encode(hits) != "[1,2,3,12]" {
		t.Fatal("assert failed: jsonx.Encode(hits) != \"[1,2,3,12]\"")
	}
}
