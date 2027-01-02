package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LiveGates_LiveSlopUsesStandaloneDispatchWithoutInheritingStudioOrChangingTheParent(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Env.Set("DMB_INVOKED_AS", "dmb-studio")
	h.Env.Set("DMB_PACKAGE_ROOT", "/pkg")
	found := gateChildEnv(h, true)
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !slices.Contains(*found, "DMB_INVOKED_AS=dmb-gate") {
		t.Fatal("assert failed: !slices.Contains(*found, \"DMB_INVOKED_AS=dmb-gate\")")
	}
	if !slices.Contains(*found, "DMB_PACKAGE_ROOT=/pkg") {
		t.Fatal("assert failed: !slices.Contains(*found, \"DMB_PACKAGE_ROOT=/pkg\")")
	}
	if slices.Contains(*found, "DMB_INVOKED_AS=dmb-studio") {
		t.Fatal("assert failed: slices.Contains(*found, \"DMB_INVOKED_AS=dmb-studio\")")
	}
	found2 := gateChildEnv(h, false)
	if found2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(!slices.Contains(*found2, "DMB_INVOKED_AS=dmb-gate") && !slices.Contains(*found2, "DMB_INVOKED_AS=dmb-studio")) {
		t.Fatal("assert failed: !(!slices.Contains(*found2, \"DMB_INVOKED_AS=dmb-gate\") && !slices.Contains(*found2, \"DMB_INVOKED_AS=dmb-studio\"))")
	}
	if invokedStem(h) != "dmb-studio" {
		t.Fatal("assert failed: invokedStem(h) != \"dmb-studio\"")
	}
}
