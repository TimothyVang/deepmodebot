package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_InstallDoctor_InstallDoctorDistinguishesAProcessExitFromAnExpiredProbe(t *testing.T) {
	if installDoctorError(sys.TimedOut).Message != "timed out after 8s" {
		t.Fatal("assert failed: installDoctorError(sys.TimedOut).Message != \"timed out after 8s\"")
	}
	if installDoctorParse(124, "[]").Error != "plugin list exited with code 124" {
		t.Fatal("assert failed: installDoctorParse(124, \"[]\").Error != \"plugin list exited with code 124\"")
	}
	if installDoctorParse(0, "[").Error != "invalid plugin inventory JSON" {
		t.Fatal("assert failed: installDoctorParse(0, \"[\").Error != \"invalid plugin inventory JSON\"")
	}
	if installDoctorParse(0, "[]").Value.Encode() != "[]" {
		t.Fatal("assert failed: installDoctorParse(0, \"[]\").Value.Encode() != \"[]\"")
	}
	nested := "\"[[[\""
	for range 256 {
		nested = "[" + nested + "]"
	}
	if !(installDoctorDepth(nested) && !installDoctorDepth("["+nested+"]")) {
		t.Fatal("assert failed: !(installDoctorDepth(nested) && !installDoctorDepth(\"[\" + nested + \"]\"))")
	}
}

func Test_InstallDoctor_InstallDoctorFingerprintsMustMatchSetupEvenWhenItsHashIsMissing(t *testing.T) {
	h := &Host{}
	h.Stdio = sys.CaptureStdio()
	if !installDoctorHash(h, "runtime", "abc", new("abc")) {
		t.Fatal("assert failed: !installDoctorHash(h, \"runtime\", \"abc\", new(\"abc\"))")
	}
	if installDoctorHash(h, "executable", "def", nil) {
		t.Fatal("assert failed: installDoctorHash(h, \"executable\", \"def\", nil)")
	}
	v, err := h.Stdio.StdoutText()
	if err != nil {
		t.Fatal(err)
	}
	if v != "runtime SHA-256: abc\nexecutable SHA-256: def\n" {
		t.Fatal("assert failed: v != \"runtime SHA-256: abc\\nexecutable SHA-256: def\\n\"")
	}
	v2, err := h.Stdio.StderrText()
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "  FAIL executable differs from setup fingerprint (or fingerprint is missing)\n" {
		t.Fatal("assert failed: v2 != \"  FAIL executable differs from setup fingerprint (or fingerprint is missing)\\n\"")
	}
}

func Test_InstallDoctor_InstallDoctorReportsUnmanagedClientsWithoutFailingAndChecksEveryInstalledVersion(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Stdio = sys.CaptureStdio()
	client := ClientMeta{ID: "agy", Bin: "agy", Label: "Google Antigravity"}
	absent := InstallInventory{Error: "not on PATH", Value: jsonx.Value{}}
	if !installDoctorClient(h, client, false, absent, "/repo", "2", "/home") {
		t.Fatal("assert failed: !installDoctorClient(h, client, false, absent, \"/repo\", \"2\", \"/home\")")
	}
	if installDoctorClient(h, client, true, absent, "/repo", "2", "/home") {
		t.Fatal("assert failed: installDoctorClient(h, client, true, absent, \"/repo\", \"2\", \"/home\")")
	}
	items := installDoctorParse(0, `[{"name":"deepmodebot","version":"2"},{"name":"deepmodebot"},{"name":"deepmodebot","version":"1"}]`)
	if !installDoctorClient(h, client, false, items, "/repo", "2", "/home") {
		t.Fatal("assert failed: !installDoctorClient(h, client, false, items, \"/repo\", \"2\", \"/home\")")
	}
	report, err := h.Stdio.StdoutText()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(report, "  FAIL Google Antigravity: not on PATH\n") {
		t.Fatal("assert failed: !strings.Contains(report, \"  FAIL Google Antigravity: not on PATH\\n\")")
	}
	if !strings.Contains(report, "  ok   Google Antigravity: 2 (not managed by setup)\n") {
		t.Fatal("assert failed: !strings.Contains(report, \"  ok   Google Antigravity: 2 (not managed by setup)\\n\")")
	}
	if !strings.Contains(report, "  -    Google Antigravity: version unavailable (not managed by setup)\n") {
		t.Fatal("assert failed: !strings.Contains(report, \"  -    Google Antigravity: version unavailable (not managed by setup)\\n\")")
	}
	if !strings.HasSuffix(report, "  -    Google Antigravity: 1 (not managed by setup)\n") {
		t.Fatal("assert failed: !strings.HasSuffix(report, \"  -    Google Antigravity: 1 (not managed by setup)\\n\")")
	}
}

func Test_InstallDoctor_InstallDoctorDistinguishesAbsentEntriesMalformedInventoriesAndManagedRuntimeDrift(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Stdio = sys.CaptureStdio()
	client := ClientMeta{ID: "codex", Bin: "codex", Label: "Codex"}
	empty := installDoctorParse(0, "{\"installed\":[]}")
	if installDoctorClient(h, client, true, empty, "/pkg", "1", "/home") {
		t.Fatal("assert failed: installDoctorClient(h, client, true, empty, \"/pkg\", \"1\", \"/home\")")
	}
	malformed := installDoctorParse(0, "{}")
	if installDoctorClient(h, client, true, malformed, "/pkg", "1", "/home") {
		t.Fatal("assert failed: installDoctorClient(h, client, true, malformed, \"/pkg\", \"1\", \"/home\")")
	}
	registered := installDoctorParse(0, `{"installed":[{"pluginId":"deepmodebot@deepmodebot","version":"1"}]}`)
	if installDoctorClient(h, client, true, registered, "/pkg", "1", "/home") {
		t.Fatal("assert failed: installDoctorClient(h, client, true, registered, \"/pkg\", \"1\", \"/home\")")
	}
	text, err := h.Stdio.StdoutText()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "  FAIL Codex: not installed\n") {
		t.Fatal("assert failed: !strings.Contains(text, \"  FAIL Codex: not installed\\n\")")
	}
	if !strings.Contains(text, "  FAIL Codex: unexpected plugin inventory format\n") {
		t.Fatal("assert failed: !strings.Contains(text, \"  FAIL Codex: unexpected plugin inventory format\\n\")")
	}
	v, err := h.Stdio.StderrText()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v, "  FAIL Codex runtime mismatch:") {
		t.Fatal("assert failed: !strings.Contains(v, \"  FAIL Codex runtime mismatch:\")")
	}
}

func Test_InstallDoctor_InstallDoctorReportsAllProbesInClientOrderAfterAManagedProbeFails(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.TestProcess()
	h.Clock = sys.FixedClock()
	h.Stdio = sys.CaptureStdio()
	h.Tasks = rt.Tasks(1)
	h.Env.Set("PATH", "/empty")
	state := InstallState{Clients: []string{"omp"}}
	if installDoctorClients(h, state, "/pkg", "1") {
		t.Fatal("assert failed: installDoctorClients(h, state, \"/pkg\", \"1\")")
	}
	v, err := h.Stdio.StdoutText()
	if err != nil {
		t.Fatal(err)
	}
	if v != `  -    Claude Code: not on PATH
  FAIL omp: not on PATH
  -    Codex: not on PATH
  -    Google Antigravity: not on PATH
` {
		t.Fatal("assert failed: v != `  -    Claude Code: not on PATH\n  FAIL omp: not on PATH\n  -    Codex: not on PATH\n  -    Google Antigravity: not on PATH\n`")
	}
}
