package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_QualityTokens_QualityTokensDistinguishRustLifetimesAndMultilineRawStringsFromNestedComments(t *testing.T) {
	out := cqTokens(`/* a /*
*/ b */ fn f('a) {
 r##"} "#
 )"##; 'λ'; '\u{7b}';
}`, ".rs")
	if strings.Join(out.Tokens, " ") != "fn f ( a ) { <lit> ; <lit> ; <lit> ; }" {
		t.Fatal("assert failed: strings.Join(out.Tokens, \" \") != \"fn f ( a ) { <lit> ; <lit> ; <lit> ; }\"")
	}
	if jsonx.Encode(out.Lines) != "[2,2,2,2,2,2,3,4,4,4,4,4,5]" {
		t.Fatal("assert failed: jsonx.Encode(out.Lines) != \"[2,2,2,2,2,2,3,4,4,4,4,4,5]\"")
	}
	v, ok := out.Closes.Get(2)
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != 4 {
		t.Fatal("assert failed: v != 4")
	}
	v2, ok2 := out.Closes.Get(5)
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != 12 {
		t.Fatal("assert failed: v2 != 12")
	}
}

func Test_QualityTokens_QualityTokensRecognizeJSRegexesAfterReturnAndPreserveDivisionAndGenerators(t *testing.T) {
	out := cqTokens("function* f(){ return /[/}]\\//gi; } x / y; let $v = 0xff_ee ?? 12.3;", ".js")
	if strings.Join(out.Tokens, " ") != "function * f ( ) { return <lit> ; } x / y ; let $v = <lit> ?? <lit> ;" {
		t.Fatal("assert failed: strings.Join(out.Tokens, \" \") != \"function * f ( ) { return <lit> ; } x / y ; let $v = <lit> ?? <lit> ;\"")
	}
	v, ok := out.Closes.Get(5)
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != 9 {
		t.Fatal("assert failed: v != 9")
	}
	bad := cqTokens("return /a\\\n/; ([)] )", ".ts")
	if strings.Join(bad.Tokens, " ") != "return / a / ; ( [ ) ] )" {
		t.Fatal("assert failed: strings.Join(bad.Tokens, \" \") != \"return / a / ; ( [ ) ] )\"")
	}
	v2, ok2 := bad.Closes.Get(6)
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != 8 {
		t.Fatal("assert failed: v2 != 8")
	}
	v3, ok3 := bad.Closes.Get(5)
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v3 != 9 {
		t.Fatal("assert failed: v3 != 9")
	}
}

func Test_QualityTokens_QualityTokensHandleGoBackticksJSTemplateEscapesAndUnclosedQuotes(t *testing.T) {
	goValue := cqTokens("`a\\` f() // [\n'bad\n{ 0b1_0 }", ".go")
	if strings.Join(goValue.Tokens, " ") != "<lit> f ( ) bad { <lit> }" {
		t.Fatal("assert failed: strings.Join(goValue.Tokens, \" \") != \"<lit> f ( ) bad { <lit> }\"")
	}
	if !(goValue.Lines[4] == 2 && goValue.Lines[5] == 3) {
		t.Fatal("assert failed: !(goValue.Lines[4] == 2 && goValue.Lines[5] == 3)")
	}
	js := cqTokens("`a\\`\n}` => \"a\\\n}\"; x?.y", ".tsx")
	if strings.Join(js.Tokens, " ") != "<lit> => <lit> ; x ?. y" {
		t.Fatal("assert failed: strings.Join(js.Tokens, \" \") != \"<lit> => <lit> ; x ?. y\"")
	}
	if !(js.Lines[1] == 2 && js.Lines[3] == 3) {
		t.Fatal("assert failed: !(js.Lines[1] == 2 && js.Lines[3] == 3)")
	}
}

func Test_QualityTokens_QualityTokensPreserveLineAndPairPositionsAroundBloodLiteralsAndComments(t *testing.T) {
	out := cqTokens(`{ /* nested /* ] */
 } */ r"(
["; // }
 x[0] }`, ".blood")
	if strings.Join(out.Tokens, " ") != "{ <lit> ; x [ <lit> ] }" {
		t.Fatal("assert failed: strings.Join(out.Tokens, \" \") != \"{ <lit> ; x [ <lit> ] }\"")
	}
	if jsonx.Encode(out.Lines) != "[1,2,3,4,4,4,4,4]" {
		t.Fatal("assert failed: jsonx.Encode(out.Lines) != \"[1,2,3,4,4,4,4,4]\"")
	}
	v, ok := out.Closes.Get(0)
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != 7 {
		t.Fatal("assert failed: v != 7")
	}
	v2, ok2 := out.Closes.Get(4)
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != 6 {
		t.Fatal("assert failed: v2 != 6")
	}
	plain := cqTokens("/* nested /* ] */ x */ y", ".c")
	if strings.Join(plain.Tokens, " ") != "x / y" {
		t.Fatal("assert failed: strings.Join(plain.Tokens, \" \") != \"x / y\"")
	}
}
