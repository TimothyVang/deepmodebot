package dmb

import (
	"testing"
)

func Test_LoadCPU_LoadReadsLinuxProcessorCounters(t *testing.T) {
	found := loadLinuxTicks("cpu  10 0 10 70 10 0 0 0 99 99\ncpu0 1 1 1 1")
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	a := *found
	if !(a.Idle == 80 && a.Total == 100) {
		t.Fatal("assert failed: !(a.Idle == 80 && a.Total == 100)")
	}
	if loadBusyBetween(a, LoadTicks{Idle: 130, Total: 200}) != 0.5 {
		t.Fatal("assert failed: loadBusyBetween(a, LoadTicks{Idle: 130, Total: 200}) != 0.5")
	}
	if loadBusyBetween(a, a) != 1.0 {
		t.Fatal("assert failed: loadBusyBetween(a, a) != 1.0")
	}
	if loadLinuxTicks("intr 5") != nil {
		t.Fatal("assert failed: loadLinuxTicks(\"intr 5\") != nil")
	}
}
