package dmb

import (
	"testing"
)

func Test_SlopLines_SlopJSChecksSeparateCodeFromCommentsLiteralsAndIdentifierSuffixes(t *testing.T) {
	if !slopBrowser(slopJs("new Client({dangerouslyAllowBrowser: /* opt */ true})")) {
		t.Fatal("assert failed: !slopBrowser(slopJs(\"new Client({dangerouslyAllowBrowser: /* opt */ true})\"))")
	}
	if slopBrowser(slopJs("const s = 'dangerouslyAllowBrowser: true'")) {
		t.Fatal("assert failed: slopBrowser(slopJs(\"const s = 'dangerouslyAllowBrowser: true'\"))")
	}
	if slopBrowser(slopJs("dangerouslyAllowBrowser: trueValue")) {
		t.Fatal("assert failed: slopBrowser(slopJs(\"dangerouslyAllowBrowser: trueValue\"))")
	}
	if !slopWorkersCtx(slopJs("const {waitUntil: wait} = ctx")) {
		t.Fatal("assert failed: !slopWorkersCtx(slopJs(\"const {waitUntil: wait} = ctx\"))")
	}
	if slopWorkersCtx("let {waitUntil} = ctx2") {
		t.Fatal("assert failed: slopWorkersCtx(\"let {waitUntil} = ctx2\")")
	}
	if !slopWorkersClass("class Demo implements DurableObject {}") {
		t.Fatal("assert failed: !slopWorkersClass(\"class Demo implements DurableObject {}\")")
	}
	if slopWorkersClass("class Demo extends DurableObject {}") {
		t.Fatal("assert failed: slopWorkersClass(\"class Demo extends DurableObject {}\")")
	}
	if !slopClientVar("env.VITE_DATABASE_URL") {
		t.Fatal("assert failed: !slopClientVar(\"env.VITE_DATABASE_URL\")")
	}
	if slopClientVar("env.PRIVATE_VITE_DATABASE_URL") {
		t.Fatal("assert failed: slopClientVar(\"env.PRIVATE_VITE_DATABASE_URL\")")
	}
	if slopUnquoted("const note = '.unwrap()'", ".unwrap()") {
		t.Fatal("assert failed: slopUnquoted(\"const note = '.unwrap()'\", \".unwrap()\")")
	}
}

func Test_SlopLines_SlopReportsNewPlaceholdersAfterRemovingBaselineOccurrences(t *testing.T) {
	rows := slopStubs("a.rs", "todo!()", "// todo!()\ntodo!()\nunimplemented! ();")
	if !(len(rows) == 1 && rows[0].Line == 3) {
		t.Fatal("assert failed: !(len(rows) == 1 && rows[0].Line == 3)")
	}
}
