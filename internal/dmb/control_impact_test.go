package dmb

import (
	"strings"
	"testing"
)

func Test_ControlImpact_ImpactGroupHelpAndErrorsAreNativeEvenWithoutACheckout(t *testing.T) {
	for _, group := range []string{"skills", "strategy", "scheduler", "failures"} {
		ok, out, _, _ := controlImpact(".", "example", []string{group, "--help"})
		if !(ok == 0 && strings.Contains(out, group)) {
			t.Fatal("assert failed: !(ok == 0 && strings.Contains(out, group))")
		}
		code, _, errValue, _ := controlImpact(".", "example", []string{group, "unknown", "--help"})
		if !(code == 2 && strings.Contains(errValue, group)) {
			t.Fatal("assert failed: !(code == 2 && strings.Contains(errValue, group))")
		}
	}
}
