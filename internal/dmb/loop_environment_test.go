package dmb

import (
	"strings"
	"testing"
)

func Test_LoopEnvironment_LoopEnvironmentNotesCoverSetupFailuresAndIgnoreOrdinaryTestFailures(t *testing.T) {
	if !strings.Contains(loopEnvironmentNote("78", ""), "exited 78") {
		t.Fatal("assert failed: !strings.Contains(loopEnvironmentNote(\"78\", \"\"), \"exited 78\")")
	}
	if !strings.Contains(loopEnvironmentNote("127", "sh: tool: not found"), "command was not found") {
		t.Fatal("assert failed: !strings.Contains(loopEnvironmentNote(\"127\", \"sh: tool: not found\"), \"command was not found\")")
	}
	for _, text := range []string{"Error: listen EPERM: operation not permitted 127.0.0.1", "PermissionError: [WinError 10013] denied", "ENVIRONMENT ERROR: loopback bind denied"} {
		if !strings.Contains(loopEnvironmentNote("1", text), "local port") {
			t.Fatal("assert failed: !strings.Contains(loopEnvironmentNote(\"1\", text), \"local port\")")
		}
	}
	if loopEnvironmentNote("1", "FAILED tests/test_app.py::test_total") != "" {
		t.Fatal("assert failed: loopEnvironmentNote(\"1\", \"FAILED tests/test_app.py::test_total\") != \"\"")
	}
	if loopEnvironmentNote("timeout", "PermissionError: [Errno 13] data.txt") != "" {
		t.Fatal("assert failed: loopEnvironmentNote(\"timeout\", \"PermissionError: [Errno 13] data.txt\") != \"\"")
	}
}
