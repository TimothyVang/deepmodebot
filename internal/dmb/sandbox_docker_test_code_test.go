package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_SandboxDockerTest_OnlyLiveSandboxCreationCanRegisterADockerContainerForThreadCommands(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	h.Process = sys.TestProcess()
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	server := StudioMcp{
		DB: db,
		Cfg: StudioConfig{
			DefaultSandbox:   "docker",
			BindAddr:         "127.0.0.1:8765",
			UseSubscription:  true,
			DefaultHarness:   "auto",
			AllowedHarnesses: []string{"agy", "claude", "codex", "omp", "direct"},
			HarnessPriority:  []string{"agy", "claude", "codex", "omp", "direct"},
			MaxIterations:    8,
			MaxRejections:    12,
			StallLimit:       3,
		},
		Logins:        PvLogins{},
		WebhookReplay: HttpWebhookReplay{},
	}
	request := HttpRequest{Method: "POST", Path: "/threads", Body: "{}", Raw: []byte(nil)}
	reply := httpJSON(200, `{"thread_id":"ab123456-7890","repo_root":"/repo","worktree_path":"/stale","container_id":"untrusted"}`)
	if err := httpWorkspace(h, &server, request, reply); err != nil {
		t.Fatal(err)
	}
	if server.Workspaces.Len() != 0 {
		t.Fatal("assert failed: server.Workspaces.Len() != 0")
	}
	id := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	reply.Sandbox = new(LiveSandbox{RootPath: "/workspace", BaseCommit: "", ContainerID: id})
	if err := httpWorkspace(h, &server, request, reply); err != nil {
		t.Fatal(err)
	}
	ws, ok := server.Workspaces.Get("th-ab123456")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !(ws.Tier == "docker" && ws.Dir == "/workspace" && ws.ContainerID == id) {
		t.Fatal("assert failed: !(ws.Tier == \"docker\" && ws.Dir == \"/workspace\" && ws.ContainerID == id)")
	}
	v, err := jsonx.Parse(boxJSON(ws))
	if err != nil {
		t.Fatal(err)
	}
	if streamString(v, []string{"container_id"}) != id {
		t.Fatal("assert failed: streamString(v, []string{\"container_id\"}) != id")
	}
	studioForget(h, &server, "ab123456-different")
	if server.Workspaces.Len() != 1 {
		t.Fatal("assert failed: server.Workspaces.Len() != 1")
	}
	studioForget(h, &server, "ab123456-7890")
	if server.Workspaces.Len() != 0 {
		t.Fatal("assert failed: server.Workspaces.Len() != 0")
	}
}

func Test_SandboxDockerTest_DockerWorkspacesNeverFallBackToTheLocalShell(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	ws := StudioWorkspace{ID: "1", Name: "demo", Tier: "docker", Thread: "", Repo: "/repo", Dir: "/repo", Base: "", Created: ""}
	if rt.Try(boxCommand(h, ws, "echo hello")).Err == nil {
		t.Fatal("assert failed: rt.Try(boxCommand(h, ws, \"echo hello\")).Err == nil")
	}
	ws.ContainerID = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	if rt.Try(boxCommand(h, ws, "echo hello")).Err == nil {
		t.Fatal("assert failed: rt.Try(boxCommand(h, ws, \"echo hello\")).Err == nil")
	}
	ws.Tier = "local"
	if rt.Try(boxCommand(h, ws, "echo hello")).Err == nil {
		t.Fatal("assert failed: rt.Try(boxCommand(h, ws, \"echo hello\")).Err == nil")
	}
	ws.ContainerID = ""
	v, err := boxCommand(h, ws, "echo hello")
	if err != nil {
		t.Fatal(err)
	}
	if v.Cwd != "/repo" {
		t.Fatal("assert failed: v.Cwd != \"/repo\"")
	}
}
