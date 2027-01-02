package dmb

import (
	"testing"
)

func Test_QualityPython_PythonQualityMeasuresNestedScopesIndependentlyAndRecognizesWrappers(t *testing.T) {
	rows := cqPython("service.py", `class Service:
    @property
    def value(self, x): return lookup(x)
    async def run(self, a, /, b: tuple[int, int], *args, flag=True, **kw):
        def local(x):
            "a docstring"
            return api.fetch(value=x)
        return local(a)
def cast(x): return int(x)
`)
	if len(rows) != 4 {
		t.Fatal("assert failed: len(rows) != 4")
	}
	if !(rows[0].Name == "Service.value" && rows[0].Params == 1 && !rows[0].TrivialWrapper) {
		t.Fatal("assert failed: !(rows[0].Name == \"Service.value\" && rows[0].Params == 1 && !rows[0].TrivialWrapper)")
	}
	if !(rows[1].Name == "Service.run" && rows[1].Params == 5 && rows[1].FanOut == 1) {
		t.Fatal("assert failed: !(rows[1].Name == \"Service.run\" && rows[1].Params == 5 && rows[1].FanOut == 1)")
	}
	if !(rows[1].Line == 4 && rows[1].EndLine == 8 && rows[1].Exits == 1) {
		t.Fatal("assert failed: !(rows[1].Line == 4 && rows[1].EndLine == 8 && rows[1].Exits == 1)")
	}
	if !(rows[2].Name == "Service.run.local" && rows[2].TrivialWrapper) {
		t.Fatal("assert failed: !(rows[2].Name == \"Service.run.local\" && rows[2].TrivialWrapper)")
	}
	if rows[3].TrivialWrapper {
		t.Fatal("assert failed: rows[3].TrivialWrapper")
	}
}

func Test_QualityPython_PythonQualityBranchChainsMultiplyIndependentPathsAndCountImplicitExits(t *testing.T) {
	rows := cqPython("flags.py", `def flags(a,b,c):
    if a: mark(a)
    if b: mark(b)
    if c: mark(c)
def branch(a,b):
    if a: return a
    elif b: return b
    else: raise ValueError()
`)
	if len(rows) != 2 {
		t.Fatal("assert failed: len(rows) != 2")
	}
	if !(rows[0].Npath == 8 && rows[0].Cyclomatic == 4 && rows[0].Exits == 1) {
		t.Fatal("assert failed: !(rows[0].Npath == 8 && rows[0].Cyclomatic == 4 && rows[0].Exits == 1)")
	}
	if !(rows[0].FanOut == 1 && rows[0].Cognitive == 3 && rows[0].Nesting == 1) {
		t.Fatal("assert failed: !(rows[0].FanOut == 1 && rows[0].Cognitive == 3 && rows[0].Nesting == 1)")
	}
	if !(rows[1].Npath == 3 && rows[1].Nesting == 1 && rows[1].Exits == 4) {
		t.Fatal("assert failed: !(rows[1].Npath == 3 && rows[1].Nesting == 1 && rows[1].Exits == 4)")
	}
}

func Test_QualityPython_PythonQualityMatchesHandlersLoopsGuardsAndWildcardCases(t *testing.T) {
	rows := cqPython("service.py", `def run(items, flag):
    try:
        for item in items:
            match item:
                case 1 if flag: return 1
                case _: return 2
    except ValueError:
        return -1
    finally:
        cleanup()
    return 0
`)
	if len(rows) != 1 {
		t.Fatal("assert failed: len(rows) != 1")
	}
	if !(rows[0].Cognitive == 4 && rows[0].Cyclomatic == 5) {
		t.Fatal("assert failed: !(rows[0].Cognitive == 4 && rows[0].Cyclomatic == 5)")
	}
	if !(rows[0].Nesting == 2 && rows[0].Exits == 4 && rows[0].Npath == 4) {
		t.Fatal("assert failed: !(rows[0].Nesting == 2 && rows[0].Exits == 4 && rows[0].Npath == 4)")
	}
}

func Test_QualityPython_PythonQualityMalformedCaseIndentationTerminates(t *testing.T) {
	rows := cqPython("broken.py", `def broken(x):
    match x:
        case 1
            y = 2
        case _:
            return x
`)
	if !(len(rows) == 1 && rows[0].Name == "broken") {
		t.Fatal("assert failed: !(len(rows) == 1 && rows[0].Name == \"broken\")")
	}
}
