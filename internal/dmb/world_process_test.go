package dmb

import (
	"testing"
)

func Test_WorldProcess_ALinuxProcessCountsOnlyWhileItRunsAndLeadsItsGroup(t *testing.T) {
	rest := "0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 777 5"
	found := worldLinuxStart("42 (a b) c) S 1 42 "+rest, 42)
	if !(found != nil && *found == "777") {
		t.Fatal("assert failed: !(found != nil && *found == \"777\")")
	}
	if worldLinuxStart("42 (app) Z 1 42 "+rest, 42) != nil {
		t.Fatal("assert failed: worldLinuxStart(\"42 (app) Z 1 42 \" + rest, 42) != nil")
	}
	if worldLinuxStart("42 (app) S 1 7 "+rest, 42) != nil {
		t.Fatal("assert failed: worldLinuxStart(\"42 (app) S 1 7 \" + rest, 42) != nil")
	}
}

func Test_WorldProcess_ProcessTimesAndExitCodesPrintLikeTheSystemDoes(t *testing.T) {
	if !(worldHex8(0) == "00000000" && worldHex8(0x01db2f0a) == "01db2f0a") {
		t.Fatal("assert failed: !(worldHex8(0) == \"00000000\" && worldHex8(0x01db2f0a) == \"01db2f0a\")")
	}
	if worldWindowsStatus(3) != "exit code: 3" {
		t.Fatal("assert failed: worldWindowsStatus(3) != \"exit code: 3\"")
	}
	if worldWindowsStatus(3221225786) != "exit code: 0xc000013a" {
		t.Fatal("assert failed: worldWindowsStatus(3221225786) != \"exit code: 0xc000013a\"")
	}
}
