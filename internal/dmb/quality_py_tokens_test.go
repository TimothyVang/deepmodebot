package dmb

import (
	"testing"
)

func Test_QualityPyTokens_QualityPythonIndentationAndLogicalLineTracking(t *testing.T) {
	found := tokenizePython("\ufeffif café:\r\n\t# note\r\n\tx = (\n\t 1e-3)\n\treturn x")
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(pyIsIdent((*found)[1], "café") && (*found)[4].Kind == PyTokKindIndent && (*found)[4].Line == 3) {
		t.Fatal("assert failed: !(pyIsIdent((*found)[1], \"café\") && (*found)[4].Kind == PyTokKindIndent && (*found)[4].Line == 3)")
	}
	if !((*found)[8].Kind == PyTokKindNumberLit && (*found)[8].Line == 4 && (*found)[10].Kind == PyTokKindNewline) {
		t.Fatal("assert failed: !((*found)[8].Kind == PyTokKindNumberLit && (*found)[8].Line == 4 && (*found)[10].Kind == PyTokKindNewline)")
	}
	if !((*found)[len(*found)-1].Kind == PyTokKindDedent && (*found)[len(*found)-1].Line == 5) {
		t.Fatal("assert failed: !((*found)[len(*found) - 1].Kind == PyTokKindDedent && (*found)[len(*found) - 1].Line == 5)")
	}
	if tokenizePython("if x:\n  y\n z") != nil {
		t.Fatal("assert failed: tokenizePython(\"if x:\\n  y\\n z\") != nil")
	}
	if !(tokenizePython("call(") == nil && tokenizePython("'oops\n") == nil) {
		t.Fatal("assert failed: !(tokenizePython(\"call(\") == nil && tokenizePython(\"'oops\\n\") == nil)")
	}
}

func Test_QualityPyTokens_QualityPythonFormattedValuesRespectConversionsDebugSyntaxAndQuoting(t *testing.T) {
	found := tokenizePython("rf\"{{literal}} {f('}')!r:10} {x != y=} {n:{width}}\"")
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !((*found)[0].Kind == PyTokKindFString && len((*found)[0].Exprs) == 3) {
		t.Fatal("assert failed: !((*found)[0].Kind == PyTokKindFString && len((*found)[0].Exprs) == 3)")
	}
	if !(len((*found)[0].Exprs[0]) == 4 && (*found)[0].Exprs[0][2].Kind == PyTokKindStringLit) {
		t.Fatal("assert failed: !(len((*found)[0].Exprs[0]) == 4 && (*found)[0].Exprs[0][2].Kind == PyTokKindStringLit)")
	}
	if !(len((*found)[0].Exprs[1]) == 3 && pyIsOp((*found)[0].Exprs[1][1], "!=")) {
		t.Fatal("assert failed: !(len((*found)[0].Exprs[1]) == 3 && pyIsOp((*found)[0].Exprs[1][1], \"!=\"))")
	}
	if !(len((*found)[0].Exprs[2]) == 1 && pyIsIdent((*found)[0].Exprs[2][0], "n")) {
		t.Fatal("assert failed: !(len((*found)[0].Exprs[2]) == 1 && pyIsIdent((*found)[0].Exprs[2][0], \"n\"))")
	}
	found2 := tokenizePython("f'{{x}}'")
	if found2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if (*found2)[0].Kind != PyTokKindStringLit {
		t.Fatal("assert failed: (*found2)[0].Kind != PyTokKindStringLit")
	}
}

func Test_QualityPyTokens_QualityPythonExplicitContinuationsSuppressLayoutAndRetainPhysicalLines(t *testing.T) {
	found := tokenizePython("x = .5E+2 + \\\r\n    1_000\n# blank\n\ny //= 2\n")
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(len(*found) == 10 && (*found)[2].Kind == PyTokKindNumberLit && (*found)[4].Kind == PyTokKindNumberLit) {
		t.Fatal("assert failed: !(len(*found) == 10 && (*found)[2].Kind == PyTokKindNumberLit && (*found)[4].Kind == PyTokKindNumberLit)")
	}
	if !((*found)[4].Line == 2 && (*found)[5].Kind == PyTokKindNewline && (*found)[5].Line == 2) {
		t.Fatal("assert failed: !((*found)[4].Line == 2 && (*found)[5].Kind == PyTokKindNewline && (*found)[5].Line == 2)")
	}
	if !(pyIsIdent((*found)[6], "y") && (*found)[6].Line == 5 && pyIsOp((*found)[7], "//=")) {
		t.Fatal("assert failed: !(pyIsIdent((*found)[6], \"y\") && (*found)[6].Line == 5 && pyIsOp((*found)[7], \"//=\"))")
	}
}

func Test_QualityPyTokens_QualityPythonMultilineStringsAndRawPrefixesPreserveTokenBoundaries(t *testing.T) {
	found := tokenizePython("Br'''a\nb''' 'x\\\r\ny' Rf'{a[1:3]!s}' foo'x'")
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(len(*found) == 6 && (*found)[0].Kind == PyTokKindStringLit && (*found)[1].Line == 2) {
		t.Fatal("assert failed: !(len(*found) == 6 && (*found)[0].Kind == PyTokKindStringLit && (*found)[1].Line == 2)")
	}
	if !((*found)[2].Line == 3 && (*found)[2].Kind == PyTokKindFString && len((*found)[2].Exprs[0]) == 6) {
		t.Fatal("assert failed: !((*found)[2].Line == 3 && (*found)[2].Kind == PyTokKindFString && len((*found)[2].Exprs[0]) == 6)")
	}
	if !(pyIsIdent((*found)[3], "foo") && (*found)[4].Kind == PyTokKindStringLit) {
		t.Fatal("assert failed: !(pyIsIdent((*found)[3], \"foo\") && (*found)[4].Kind == PyTokKindStringLit)")
	}
	if !(tokenizePython("f'''missing") == nil && tokenizePython("r'trailing\\") == nil) {
		t.Fatal("assert failed: !(tokenizePython(\"f'''missing\") == nil && tokenizePython(\"r'trailing\\\\\") == nil)")
	}
	if len(pyFstringExprs("'{x}'", 8)) != 0 {
		t.Fatal("assert failed: len(pyFstringExprs(\"'{x}'\", 8)) != 0")
	}
}

func Test_QualityPyTokens_QualityPythonDedentsSuccessiveLevelsBeforeTheNextStatement(t *testing.T) {
	found := tokenizePython(`if a:
 if b:
  pass
x
  `)
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(len(*found) == 16 && (*found)[12].Kind == PyTokKindDedent && (*found)[13].Kind == PyTokKindDedent) {
		t.Fatal("assert failed: !(len(*found) == 16 && (*found)[12].Kind == PyTokKindDedent && (*found)[13].Kind == PyTokKindDedent)")
	}
	if !((*found)[12].Line == 4 && pyIsIdent((*found)[14], "x") && (*found)[15].Kind == PyTokKindNewline) {
		t.Fatal("assert failed: !((*found)[12].Line == 4 && pyIsIdent((*found)[14], \"x\") && (*found)[15].Kind == PyTokKindNewline)")
	}
}
