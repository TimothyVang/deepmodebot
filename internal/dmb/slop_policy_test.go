package dmb

import (
	"strings"
	"testing"
)

func Test_SlopPolicy_PolicyCommentsAndSuppressionReasons(t *testing.T) {
	xml := slopStripComments(`<!--
<runtime no-python='true'/>
-->
<allow-suppression path='b' reason='generated'/>
<allow-suppression path='a' reason=' '/>`)
	if !strings.HasPrefix(xml, "\n\n\n") {
		t.Fatal("assert failed: !strings.HasPrefix(xml, \"\\n\\n\\n\")")
	}
	if slopNoPython(xml) {
		t.Fatal("assert failed: slopNoPython(xml)")
	}
	if !policyGo("<runtime language='go' no-python='true'/>") {
		t.Fatal("assert failed: !policyGo(\"<runtime language='go' no-python='true'/>\")")
	}
	if policyGo("<!-- <runtime language='go'/> -->") {
		t.Fatal("assert failed: policyGo(\"<!-- <runtime language='go'/> -->\")")
	}
	if !slopNoPython("<runtime\n no-python=\"Yes\"/>") {
		t.Fatal("assert failed: !slopNoPython(\"<runtime\\n no-python=\\\"Yes\\\"/>\")")
	}
	if strings.Join(slopSuppressionPaths(xml), ",") != "b" {
		t.Fatal("assert failed: strings.Join(slopSuppressionPaths(xml), \",\") != \"b\"")
	}
	if !slopPythonExempt("./tests\\fixtures\\script.py") {
		t.Fatal("assert failed: !slopPythonExempt(\"./tests\\\\fixtures\\\\script.py\")")
	}
	if slopPythonExempt("src/fixtures/script.py") {
		t.Fatal("assert failed: slopPythonExempt(\"src/fixtures/script.py\")")
	}
	script := ""
	script += string(rune(uint32(0xfeff)))
	script += "#!/usr/bin/env python3\n"
	if !slopPythonShebang(script) {
		t.Fatal("assert failed: !slopPythonShebang(script)")
	}
	if slopPythonShebang("echo python") {
		t.Fatal("assert failed: slopPythonShebang(\"echo python\")")
	}
}

func Test_SlopPolicy_PolicyImportsCoverJSReexportsAndPythonAliases(t *testing.T) {
	if !slopGlob("src/**/*.?s", "src\\one.ts") {
		t.Fatal("assert failed: !slopGlob(\"src/**/*.?s\", \"src\\\\one.ts\")")
	}
	if !slopGlob("src/**/*.?s", "src/a/b/one.ts") {
		t.Fatal("assert failed: !slopGlob(\"src/**/*.?s\", \"src/a/b/one.ts\")")
	}
	if slopGlob("src/*.ts", "src/a/one.ts") {
		t.Fatal("assert failed: slopGlob(\"src/*.ts\", \"src/a/one.ts\")")
	}
	if slopImports("export {value}from'./internal/db'")[0] != "internal/db" {
		t.Fatal("assert failed: slopImports(\"export {value}from'./internal/db'\")[0] != \"internal/db\"")
	}
	if slopImports("import './internal/db'")[0] != "internal/db" {
		t.Fatal("assert failed: slopImports(\"import './internal/db'\")[0] != \"internal/db\"")
	}
	if strings.Join(slopImports("import a.b as b, c.d # ignore"), ",") != "a/b,c/d" {
		t.Fatal("assert failed: strings.Join(slopImports(\"import a.b as b, c.d # ignore\"), \",\") != \"a/b,c/d\"")
	}
	var out []SlopFinding
	slopCheckImports(&out, "app.py", "# comment\nfrom a.b import c\n", []SlopBoundary{SlopBoundary{From: "*.py", To: "a/**", Reason: "internal"}})
	if !(len(out) == 1 && out[0].Line == 2) {
		t.Fatal("assert failed: !(len(out) == 1 && out[0].Line == 2)")
	}
}

func Test_SlopPolicy_FileBudgetsUseUTF8BytesAndLogicalLines(t *testing.T) {
	var out []SlopFinding
	slopBudget(&out, "x", "<file max-bytes='2' max-lines='1'/>", "é\n")
	if !(len(out) == 1 && out[0].Rule == "budget-max-bytes") {
		t.Fatal("assert failed: !(len(out) == 1 && out[0].Rule == \"budget-max-bytes\")")
	}
	slopBudget(&out, "x", "<file max-lines='1'/>", "a\r\nb\r\n")
	if !(len(out) == 2 && out[1].Message == "x is 2 L > budget 1 L.") {
		t.Fatal("assert failed: !(len(out) == 2 && out[1].Message == \"x is 2 L > budget 1 L.\")")
	}
}
