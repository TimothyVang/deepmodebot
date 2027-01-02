package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_McpTools_StudioMCPOnlyResumesARepositoryOrTheMatchingNamedWorktree(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/trees/th-12345678"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/trees/th-99999999"); err != nil {
		t.Fatal(err)
	}
	cfg := StudioConfig{
		RepoRoot:         "/repo",
		WorktreesDir:     "/trees",
		BindAddr:         "127.0.0.1:8765",
		UseSubscription:  true,
		DefaultHarness:   "auto",
		AllowedHarnesses: []string{"agy", "claude", "codex", "omp", "direct"},
		HarnessPriority:  []string{"agy", "claude", "codex", "omp", "direct"},
		DefaultSandbox:   "worktree",
		MaxIterations:    8,
		MaxRejections:    12,
		StallLimit:       3,
	}
	tValue := LiveThread{
		ID:        "12345678",
		Repo:      "/repo",
		Dir:       "/repo",
		Harness:   "omp",
		Model:     "",
		Base:      "",
		Assistant: "deepmode-worker",
		Values:    "{\"messages\":[]}",
	}
	v, err := mcpWorkspace(h, cfg, tValue, "")
	if err != nil {
		t.Fatal(err)
	}
	if v != "/repo" {
		t.Fatal("assert failed: v != \"/repo\"")
	}
	tValue.Dir = "/trees/th-12345678"
	v2, err := mcpWorkspace(h, cfg, tValue, "")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != tValue.Dir {
		t.Fatal("assert failed: v2 != tValue.Dir")
	}
	tValue.Dir = "/trees/th-99999999"
	if rt.Try(mcpWorkspace(h, cfg, tValue, "")).Err == nil {
		t.Fatal("assert failed: rt.Try(mcpWorkspace(h, cfg, tValue, \"\")).Err == nil")
	}
	tValue.Dir = "/trees"
	if rt.Try(mcpWorkspace(h, cfg, tValue, "")).Err == nil {
		t.Fatal("assert failed: rt.Try(mcpWorkspace(h, cfg, tValue, \"\")).Err == nil")
	}
}
