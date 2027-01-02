package dmb

import (
	"strings"
	"testing"
)

func Test_QualityFunctions_QualityBraceDeclarationsQualifyGoReceiversAndScopedGenericMethods(t *testing.T) {
	goValue := cqBrace("store.go", "func (s *Store) Check(a bool, b bool, c bool) string { return s.run(a,b,c) }", ".go")
	if !(len(goValue) == 1 && goValue[0].Name == "Store.Check" && goValue[0].Params == 3) {
		t.Fatal("assert failed: !(len(goValue) == 1 && goValue[0].Name == \"Store.Check\" && goValue[0].Params == 3)")
	}
	cpp := cqBrace("x.cpp", "namespace api { class Store<T> {\n int read(void) const { return 1; }\n}; }", ".cpp")
	if !(len(cpp) == 1 && cpp[0].Name == "api.Store.read" && cpp[0].Params == 0) {
		t.Fatal("assert failed: !(len(cpp) == 1 && cpp[0].Name == \"api.Store.read\" && cpp[0].Params == 0)")
	}
	if !(cpp[0].Line == 2 && cpp[0].EndLine == 2) {
		t.Fatal("assert failed: !(cpp[0].Line == 2 && cpp[0].EndLine == 2)")
	}
	ts := cqBrace("a.ts", "export const map = async <T>(a: Map<K,V>, b = init(1,2),): Result<T> => { return a; };", ".ts")
	if !(len(ts) == 1 && ts[0].Name == "map" && ts[0].Params == 2) {
		t.Fatal("assert failed: !(len(ts) == 1 && ts[0].Name == \"map\" && ts[0].Params == 2)")
	}
}

func Test_QualityFunctions_QualityBraceNamedGeneratorsRetainTheirParentFunctionScopes(t *testing.T) {
	source := `function mount(g = function* start() {}) {
 function* branch() { function* leaf() { if (ready) yield 1; } }
 function helper() { return obj.function * function* inline() {}; }
}
obj.function * ordinary() { hit(); }
async function* frames() {}`
	found := cqBrace("preview.js", source, ".js")
	if len(found) != 6 {
		t.Fatal("assert failed: len(found) != 6")
	}
	if !(found[0].Name == "mount" && found[1].Name == "frames") {
		t.Fatal("assert failed: !(found[0].Name == \"mount\" && found[1].Name == \"frames\")")
	}
	if !(found[2].Name == "mount.start" && found[3].Name == "mount.branch") {
		t.Fatal("assert failed: !(found[2].Name == \"mount.start\" && found[3].Name == \"mount.branch\")")
	}
	if !(found[4].Name == "mount.branch.leaf" && found[5].Name == "mount.helper.inline") {
		t.Fatal("assert failed: !(found[4].Name == \"mount.branch.leaf\" && found[5].Name == \"mount.helper.inline\")")
	}
	if !(found[3].Cyclomatic == 1 && found[4].Cyclomatic == 2) {
		t.Fatal("assert failed: !(found[3].Cyclomatic == 1 && found[4].Cyclomatic == 2)")
	}
}

func Test_QualityFunctions_QualityBraceExcludesRustFromConversionsFromTrivialWrappers(t *testing.T) {
	source := "impl<T> From<Vec<Vec<T>>> for Error {\n fn from(value: X) -> Self { Self::Io(value) }\n}\nfn load(path: P) -> R { read(path) }"
	found := cqBrace("e.rs", source, ".rs")
	if !(len(found) == 2 && found[0].Name == "Error.from" && !found[0].TrivialWrapper) {
		t.Fatal("assert failed: !(len(found) == 2 && found[0].Name == \"Error.from\" && !found[0].TrivialWrapper)")
	}
	if !(found[1].Name == "load" && found[1].TrivialWrapper) {
		t.Fatal("assert failed: !(found[1].Name == \"load\" && found[1].TrivialWrapper)")
	}
	tValue := cqTokens("fn apply(&self, mut left: Map<K,V>, right: (T,U),) {}", ".rs")
	count, names := cqParams(tValue, 2)
	if !(count == 2 && strings.Join(names, ",") == "left,right") {
		t.Fatal("assert failed: !(count == 2 && strings.Join(names, \",\") == \"left,right\")")
	}
}
