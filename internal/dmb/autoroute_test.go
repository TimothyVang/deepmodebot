package dmb

import (
	"slices"
	"testing"
)

func Test_Autoroute_SpecializedTaskSignalsPreserveExclusionsAndOrderedMatches(t *testing.T) {
	if !slices.Contains(specializedSignals("are you sure?"), "self-grill") {
		t.Fatal("assert failed: !slices.Contains(specializedSignals(\"are you sure?\"), \"self-grill\")")
	}
	if slices.Contains(specializedSignals("suggest overclaims"), "self-grill") {
		t.Fatal("assert failed: slices.Contains(specializedSignals(\"suggest overclaims\"), \"self-grill\")")
	}
	if !slices.Contains(specializedSignals("check for overclaims"), "self-grill") {
		t.Fatal("assert failed: !slices.Contains(specializedSignals(\"check for overclaims\"), \"self-grill\")")
	}
}
