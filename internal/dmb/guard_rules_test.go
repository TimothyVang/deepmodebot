package dmb

import (
	"testing"
)

func Test_GuardRules_GuardrailHintsRecognizeTypeFailuresAndMissingImports(t *testing.T) {
	hints := guardHints()
	if len(hints) != 7 {
		t.Fatal("assert failed: len(hints) != 7")
	}
	pair := hints[4]
	typed, code := pair.A, pair.B
	if !(code == "AI032" && findRule(typed, "error TS1234", 0) != nil) {
		t.Fatal("assert failed: !(code == \"AI032\" && findRule(typed, \"error TS1234\", 0) != nil)")
	}
	pair2 := hints[3]
	missing, _ := pair2.A, pair2.B
	if findRule(missing, "ModuleNotFoundError", 0) == nil {
		t.Fatal("assert failed: findRule(missing, \"ModuleNotFoundError\", 0) == nil")
	}
}
