package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_BoardHook_BoardWritesProtectRubricFilesAndExemptScratchWorkBeforeRequiringABoard(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/project/.scratch/spec-rubric"); err != nil {
		t.Fatal(err)
	}
	blocked := boardHookWrite(h, "/project", nil, "", ".scratch\\Spec-Rubric\\latest.json", false)
	if !(blocked.Block && strings.Contains(blocked.Reason, "anti-tamper")) {
		t.Fatal("assert failed: !(blocked.Block && strings.Contains(blocked.Reason, \"anti-tamper\"))")
	}
	if !boardHookWrite(h, "/project", nil, "", "src/file.ts", true).Block {
		t.Fatal("assert failed: !boardHookWrite(h, \"/project\", nil, \"\", \"src/file.ts\", true).Block")
	}
	if boardHookWrite(h, "/project", nil, "", ".scratch/notes.txt", true).Block {
		t.Fatal("assert failed: boardHookWrite(h, \"/project\", nil, \"\", \".scratch/notes.txt\", true).Block")
	}
	hint := boardHookWrite(h, "/project", nil, "session123456789", "README.md", true)
	if !strings.Contains(hint.Reason, "--slug s-session12345 --session session123456789") {
		t.Fatal("assert failed: !strings.Contains(hint.Reason, \"--slug s-session12345 --session session123456789\")")
	}
	if err := h.Fs.WriteText("/project/.scratch/spec-rubric/board.db", ""); err != nil {
		t.Fatal(err)
	}
	allowed := boardHookWrite(h, "/project", new("board"), "", "src/a", true)
	if jsonx.Encode(allowed) != `{"block":false,"reason":"","status":"","slug":"board"}` {
		t.Fatal("assert failed: jsonx.Encode(allowed) != `{\"block\":false,\"reason\":\"\",\"status\":\"\",\"slug\":\"board\"}`")
	}
}

func Test_BoardHook_BoardHooksDistinguishDirtyCompletionShippingAndUnknownEvents(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.SystemProcess()
	if err := h.Fs.MakeDirAll("/project"); err != nil {
		t.Fatal(err)
	}
	clean, err := boardHook(h, []string{"hook-check", "--root", "/project", "--event", "stop", "--require-board"})
	if err != nil {
		t.Fatal(err)
	}
	if clean != `{"block":false,"reason":"","status":""}` {
		t.Fatal("assert failed: clean != `{\"block\":false,\"reason\":\"\",\"status\":\"\"}`")
	}
	ship, err := boardHook(h, []string{"hook-check", "--root", "/project", "--event", "pre-ship", "--dirty", "--require-board"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ship, "blocked commit/PR") {
		t.Fatal("assert failed: !strings.Contains(ship, \"blocked commit/PR\")")
	}
	stop, err := boardHook(h, []string{"hook-check", "--root", "/project", "--event", "stop", "--dirty", "--require-board", "--session", "a.b"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stop, "--slug task --session ab") {
		t.Fatal("assert failed: !strings.Contains(stop, \"--slug task --session ab\")")
	}
	v, err := boardHook(h, []string{"hook-check", "--root", "/project", "--event", "other"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v, "unknown hook event") {
		t.Fatal("assert failed: !strings.Contains(v, \"unknown hook event\")")
	}
	if rt.Try(boardHook(h, []string{"hook-check"})).Err == nil {
		t.Fatal("assert failed: rt.Try(boardHook(h, []string{\"hook-check\"})).Err == nil")
	}
}

func Test_BoardHook_VerificationFenceRejectsARedirectedLockAndStillAllowsScratchDescendants(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := "/project"
	if err := h.Fs.MakeDirAll("/project/.scratch/spec-rubric"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/project/other.lock", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/project/other.lock", "/project/.scratch/spec-rubric/verification.lock"); err != nil {
		t.Fatal(err)
	}
	result := boardHookWrite(h, root, nil, "", "src/main.ts", false)
	if !(result.Block && result.Status == "verifying" && result.Reason == boardFenceReason) {
		t.Fatal("assert failed: !(result.Block && result.Status == \"verifying\" && result.Reason == boardFenceReason)")
	}
	if !boardHookWrite(h, root, nil, "", ".scratch", false).Block {
		t.Fatal("assert failed: !boardHookWrite(h, root, nil, \"\", \".scratch\", false).Block")
	}
	if boardHookWrite(h, root, nil, "", ".scratch/report.txt", false).Block {
		t.Fatal("assert failed: boardHookWrite(h, root, nil, \"\", \".scratch/report.txt\", false).Block")
	}
	if !strings.Contains(boardHookWrite(h, root, nil, "", ".scratch/spec-rubric/verification.lock", false).Reason, "anti-tamper") {
		t.Fatal("assert failed: !strings.Contains(boardHookWrite(h, root, nil, \"\", \".scratch/spec-rubric/verification.lock\", false).Reason, \"anti-tamper\")")
	}
}
