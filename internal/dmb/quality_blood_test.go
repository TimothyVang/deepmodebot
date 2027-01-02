package dmb

import (
	"testing"
)

func Test_QualityBlood_BloodMetricsMeasureFunctionBodiesAfterEffectsAndIgnoreForeignBindings(t *testing.T) {
	source := `namespace demo
extern "C" { fn other(x:u64) -> u64 = "other" }
priv fn read<T>(x:T, mut y:Map<str,T>) -> str
    needs { std.sys.Fs } fails { Failure } {
    if ready(x) { return "${show("}")}" }
    fail Failure {}
}
pub fn main() -> str { r#"fn phantom() { }"# }
`
	if !cqAnalyzable("native/demo.blood", len(source)) {
		t.Fatal("assert failed: !cqAnalyzable(\"native/demo.blood\", len(source))")
	}
	rows := cqAnalyze("native/demo.blood", source)
	if len(rows) != 2 {
		t.Fatal("assert failed: len(rows) != 2")
	}
	if !(rows[0].Name == "read" && rows[0].Params == 2) {
		t.Fatal("assert failed: !(rows[0].Name == \"read\" && rows[0].Params == 2)")
	}
	if !(rows[0].Line == 3 && rows[0].EndLine == 7) {
		t.Fatal("assert failed: !(rows[0].Line == 3 && rows[0].EndLine == 7)")
	}
	if !(rows[0].Exits == 2 && rows[0].Cyclomatic == 2) {
		t.Fatal("assert failed: !(rows[0].Exits == 2 && rows[0].Cyclomatic == 2)")
	}
	if !(rows[1].Name == "main" && rows[1].Line == 8) {
		t.Fatal("assert failed: !(rows[1].Name == \"main\" && rows[1].Line == 8)")
	}
	if !(cqTestPath("path/parser_tests.blood") && !cqTestPath("path/parser.blood")) {
		t.Fatal("assert failed: !(cqTestPath(\"path/parser_tests.blood\") && !cqTestPath(\"path/parser.blood\"))")
	}
}
