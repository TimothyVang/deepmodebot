package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LoopHoldoutCLI_HoldoutCLIRejectsUnknownActionsAndFlagsBeforeRegistryAccess(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.TestProcess()
	h.Clock = sys.FixedClock()
	h.Stdio = sys.NullStdio()
	h.Env.Set(loopHoldoutHome, "/.scratch/holdout")
	v, err := loopHoldoutCLI(h, []string{"run", "--cmd", "ignored"})
	if err != nil {
		t.Fatal(err)
	}
	if v != 2 {
		t.Fatal("assert failed: v != 2")
	}
	v2, err := loopHoldoutCLI(h, []string{"invalid"})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 2 {
		t.Fatal("assert failed: v2 != 2")
	}
	v3, err := loopHoldoutCLI(h, []string{"add", "--name", "invalid name", "--cmd", "ignored"})
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 1 {
		t.Fatal("assert failed: v3 != 1")
	}
	v4, err := loopHoldoutCLI(h, []string{"run", "--root", "/.scratch/repo", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 0 {
		t.Fatal("assert failed: v4 != 0")
	}
}
